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
	id     int64
	userID int64 // 0 = everyone
	data   []byte
}

type sub struct {
	userID int64
	ch     chan stored
}

const ringSize = 500

func NewHub(version string) *Hub {
	return &Hub{subs: map[*sub]struct{}{}, version: version}
}

// Publish sends an event to every subscriber. userID > 0 limits it to that user's streams
// (progress.updated).
func (h *Hub) Publish(userID int64, ev model.Event) {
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
	s := stored{id: h.seq, userID: userID, data: data}
	h.ring = append(h.ring, s)
	if len(h.ring) > ringSize {
		h.ring = h.ring[len(h.ring)-ringSize:]
	}
	for sb := range h.subs {
		if userID != 0 && sb.userID != userID {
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
func (h *Hub) ServeSSE(w http.ResponseWriter, r *http.Request, userID int64) {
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

	sb := &sub{userID: userID, ch: make(chan stored, 256)}
	h.mu.Lock()
	var replay []stored
	resync := false
	if last != "" {
		if id, err := strconv.ParseInt(last, 10, 64); err == nil {
			if len(h.ring) > 0 && id < h.ring[0].id-1 {
				resync = true
			}
			for _, s := range h.ring {
				if s.id > id && (s.userID == 0 || s.userID == userID) {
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
