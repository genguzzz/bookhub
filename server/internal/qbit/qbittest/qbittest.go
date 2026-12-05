// Package qbittest is a fake qBittorrent WebUI for tests: login, add, info, files, filePrio and delete. Torrents
// the test announces with Seed "download" in two polls after their metadata arrives and then write their selected
// files into Dir(savePath).
package qbittest

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

const (
	User     = "admin"
	Password = "secret"
)

type File struct {
	Name string // path inside the save path
	Data []byte
}

type torrent struct {
	hash, save, category string
	files                []File
	prio                 []int
	polls                int
	progress             float64
}

type Server struct {
	// V5 answers login like qBittorrent 5.x: 204 and cookie QBT_SID_<port> instead of 200 "Ok." and SID
	V5 bool
	*httptest.Server
	// Dir maps a save path to the local folder finished files are written to.
	Dir func(savePath string) string
	// MetaPolls is how many info calls a torrent stays in metaDL (magnet metadata), default 1.
	MetaPolls int
	// Stall keeps progress at 0 (tests of the stall timeout).
	Stall bool

	mu       sync.Mutex
	known    map[string][]File // hash → content, announced by the test
	torrents map[string]*torrent
	Added    []url.Values // form values of each add (without the file)
	Deleted  []string
	Logins   int
	expired  bool
}

// New starts a fake. Seed announces the content of a torrent before the code under test adds it.
func New() *Server {
	s := &Server{MetaPolls: 1, known: map[string][]File{}, torrents: map[string]*torrent{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.handle))
	return s
}

func (s *Server) Seed(hash string, files ...File) {
	s.mu.Lock()
	s.known[strings.ToLower(hash)] = files
	s.mu.Unlock()
}

// Expire drops the session so the next call gets 403 (the client must log in again).
func (s *Server) Expire() {
	s.mu.Lock()
	s.expired = true
	s.mu.Unlock()
}

// Has reports whether the fake still holds the torrent.
func (s *Server) Has(hash string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.torrents[strings.ToLower(hash)]
	return ok
}

// Priorities returns the file priorities of a torrent.
func (s *Server) Priorities(hash string) []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := s.torrents[strings.ToLower(hash)]; t != nil {
		return append([]int(nil), t.prio...)
	}
	return nil
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.URL.Path == "/api/v2/auth/login" {
		r.ParseForm()
		if r.Form.Get("username") != User || r.Form.Get("password") != Password {
			io.WriteString(w, "Fails.")
			return
		}
		s.Logins++
		s.expired = false
		http.SetCookie(w, &http.Cookie{Name: s.cookie(), Value: "sid" + strconv.Itoa(s.Logins)})
		if s.V5 {
			w.WriteHeader(http.StatusNoContent) // 5.x: no body
			return
		}
		io.WriteString(w, "Ok.")
		return
	}
	if ck, err := r.Cookie(s.cookie()); err != nil || ck.Value != "sid"+strconv.Itoa(s.Logins) || s.expired {
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, "Forbidden")
		return
	}
	switch r.URL.Path {
	case "/api/v2/app/version":
		io.WriteString(w, "v4.6.7")
	case "/api/v2/torrents/add":
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		hash := ""
		if u := r.FormValue("urls"); u != "" {
			if i := strings.Index(strings.ToLower(u), "btih:"); i >= 0 {
				hash = strings.ToLower(u[i+5 : i+45])
			}
		}
		if f, _, err := r.FormFile("torrents"); err == nil {
			b, _ := io.ReadAll(f)
			hash = strings.ToLower(strings.TrimSpace(string(b))) // tests send the hash as the "file"
		}
		files, ok := s.known[hash]
		if !ok {
			io.WriteString(w, "Fails.")
			return
		}
		v := url.Values{}
		for k, vs := range r.MultipartForm.Value {
			v[k] = vs
		}
		s.Added = append(s.Added, v)
		if _, dup := s.torrents[hash]; !dup {
			prio := make([]int, len(files))
			for i := range prio {
				prio[i] = 1
			}
			s.torrents[hash] = &torrent{hash: hash, save: strings.TrimRight(r.FormValue("savepath"), "/"), category: r.FormValue("category"), files: files, prio: prio}
		}
		io.WriteString(w, "Ok.")
	case "/api/v2/torrents/info":
		out := []map[string]any{}
		if t := s.torrents[strings.ToLower(r.URL.Query().Get("hashes"))]; t != nil {
			out = append(out, s.info(t))
		}
		json.NewEncoder(w).Encode(out)
	case "/api/v2/torrents/files":
		t := s.torrents[strings.ToLower(r.URL.Query().Get("hash"))]
		if t == nil {
			http.Error(w, "Not Found", 404)
			return
		}
		out := []map[string]any{}
		if t.polls > s.MetaPolls {
			for i, f := range t.files {
				p := 0.0
				if t.prio[i] > 0 {
					p = t.progress
				}
				out = append(out, map[string]any{"index": i, "name": f.Name, "size": len(f.Data), "progress": p, "priority": t.prio[i]})
			}
		}
		json.NewEncoder(w).Encode(out)
	case "/api/v2/torrents/filePrio":
		r.ParseForm()
		t := s.torrents[strings.ToLower(r.Form.Get("hash"))]
		if t == nil {
			http.Error(w, "Not Found", 404)
			return
		}
		pr, _ := strconv.Atoi(r.Form.Get("priority"))
		for _, id := range strings.Split(r.Form.Get("id"), "|") {
			if n, err := strconv.Atoi(id); err == nil && n >= 0 && n < len(t.prio) {
				t.prio[n] = pr
			}
		}
	case "/api/v2/torrents/delete":
		r.ParseForm()
		for _, h := range strings.Split(r.Form.Get("hashes"), "|") {
			h = strings.ToLower(h)
			if t := s.torrents[h]; t != nil && r.Form.Get("deleteFiles") == "true" && s.Dir != nil {
				for _, f := range t.files {
					os.Remove(filepath.Join(s.Dir(t.save), f.Name))
					if root, _, multi := strings.Cut(f.Name, "/"); multi {
						os.RemoveAll(filepath.Join(s.Dir(t.save), root)) // qBittorrent removes a multi-file torrent's folder
					}
				}
			}
			delete(s.torrents, h)
			s.Deleted = append(s.Deleted, h)
		}
	default:
		http.NotFound(w, r)
	}
}

// info advances a torrent one poll: metaDL for MetaPolls polls, then half the selected bytes per poll.
func (s *Server) info(t *torrent) map[string]any {
	t.polls++
	state := "metaDL"
	var total, size int64
	if t.polls > s.MetaPolls {
		state = "downloading"
		if t.polls > s.MetaPolls+1 && !s.Stall {
			t.progress = min(1, t.progress+0.5)
		}
		for i, f := range t.files {
			total += int64(len(f.Data))
			if t.prio[i] > 0 {
				size += int64(len(f.Data))
			}
		}
		if t.progress >= 1 {
			state = "stalledUP"
			if s.Dir != nil {
				for i, f := range t.files {
					if t.prio[i] > 0 {
						p := filepath.Join(s.Dir(t.save), f.Name)
						os.MkdirAll(filepath.Dir(p), 0o755)
						os.WriteFile(p, f.Data, 0o644)
					}
				}
			}
		}
	}
	return map[string]any{"hash": t.hash, "name": t.hash, "state": state, "progress": t.progress, "dlspeed": 1000,
		"size": size, "total_size": total, "amount_left": int64(float64(size) * (1 - t.progress)), "num_seeds": 3, "num_leechs": 1,
		"save_path": t.save + "/", "category": t.category}
}

func (s *Server) cookie() string {
	if s.V5 {
		return "QBT_SID_8085"
	}
	return "SID"
}
