package tasks

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"bookhub/internal/model"
)

// Hub fans events out to SSE subscribers and keeps a ring of recent events for Last-Event-ID replay
// (docs/API.md §9). Every package that changes something a client shows publishes here.
type Hub struct {
	mu      sync.Mutex
	seq     int64
	ring    []stored
	subs    map[*sub]struct{}
	version string
}

type stored struct {
	id   int64
	aud  Audience
	data []byte
}

type sub struct {
	userID int64
	admin  bool
	ch     chan stored
}

// Audience says who receives an event (docs/MULTIUSER.md §1 Privacy: events naming books go only to users who have
// them). The zero value is everyone.
type Audience struct {
	Users  []int64 // these users ...
	Admins bool    // ... and every admin
	only   bool    // set by the constructors: an empty Users then means nobody but (maybe) the admins
}

// Everyone is the audience of events that name nothing private (library.scan, source.status).
func Everyone() Audience { return Audience{} }

// To is the audience of users (and, with admins, every admin).
func To(admins bool, users ...int64) Audience {
	return Audience{Users: users, Admins: admins, only: true}
}

func (a Audience) includes(userID int64, admin bool) bool {
	if !a.only {
		return true
	}
	if a.Admins && admin {
		return true
	}
	for _, u := range a.Users {
		if u == userID {
			return true
		}
	}
	return false
}

const ringSize = 500

func NewHub(version string) *Hub {
	return &Hub{subs: map[*sub]struct{}{}, version: version}
}

// Publish sends an event to every subscriber. userID > 0 limits it to that user's streams
// (progress.updated).
func (h *Hub) Publish(userID int64, ev model.Event) {
	if userID > 0 {
		h.PublishTo(To(false, userID), ev)
		return
	}
	h.PublishTo(Everyone(), ev)
}

// PublishTo sends an event to the subscribers in aud.
func (h *Hub) PublishTo(aud Audience, ev model.Event) {
	obj := map[string]any{"type": ev.Type}
	for k, v := range ev.Data {
		obj[k] = v
	}
	data, err := json.Marshal(obj)
	if err != nil {
		log.Error("event marshal failed", "type", ev.Type, "err", err)
		return
	}
	h.mu.Lock()
	h.seq++
	s := stored{id: h.seq, aud: aud, data: data}
	h.ring = append(h.ring, s)
	if len(h.ring) > ringSize {
		h.ring = h.ring[len(h.ring)-ringSize:]
	}
	for sb := range h.subs {
		if !aud.includes(sb.userID, sb.admin) {
			continue
		}
		select {
		case sb.ch <- s:
		default:
			// A client that cannot keep up gets disconnected and resyncs on reconnect.
			close(sb.ch)
			delete(h.subs, sb)
			log.Warn("sse subscriber too slow, dropped", "user", sb.userID)
		}
	}
	h.mu.Unlock()
}

// ServeSSE is GET /api/events for an authenticated user.
func (h *Hub) ServeSSE(w http.ResponseWriter, r *http.Request, userID int64, admin bool) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no") // nginx: do not buffer
	w.WriteHeader(http.StatusOK)

	last := r.Header.Get("Last-Event-ID")
	if last == "" {
		last = r.URL.Query().Get("lastEventId")
	}

	sb := &sub{userID: userID, admin: admin, ch: make(chan stored, 256)}
	h.mu.Lock()
	var replay []stored
	resync := false
	if last != "" {
		if id, err := strconv.ParseInt(last, 10, 64); err == nil {
			if len(h.ring) > 0 && id < h.ring[0].id-1 {
				resync = true
			}
			for _, s := range h.ring {
				if s.id > id && s.aud.includes(userID, admin) {
					replay = append(replay, s)
				}
			}
		}
	}
	h.subs[sb] = struct{}{}
	seq := h.seq
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		if _, ok := h.subs[sb]; ok {
			delete(h.subs, sb)
			close(sb.ch)
		}
		h.mu.Unlock()
	}()

	hello, _ := json.Marshal(map[string]any{"type": "hello", "serverTime": time.Now().UTC(), "version": h.version})
	fmt.Fprintf(w, "id: %d\ndata: %s\n\n", seq, hello)
	if resync {
		fmt.Fprintf(w, "id: %d\ndata: {\"type\":\"resync\"}\n\n", seq)
	}
	for _, s := range replay {
		fmt.Fprintf(w, "id: %d\ndata: %s\n\n", s.id, s.data)
	}
	fl.Flush()

	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		case s, ok := <-sb.ch:
			if !ok {
				return
			}
			fmt.Fprintf(w, "id: %d\ndata: %s\n\n", s.id, s.data)
			fl.Flush()
		}
	}
}
