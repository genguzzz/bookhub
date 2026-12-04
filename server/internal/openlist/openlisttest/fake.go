// Package openlisttest is a fake OpenList server for tests: the fs API (list, get, put, mkdir,
// remove) over a temp folder, plus /d/<path>?sign=… that 302-redirects to a "CDN" URL bound to the
// requester's User-Agent, like OpenList in 302 mode in front of 115.
package openlisttest

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

const Token = "test-token"

type Server struct {
	*httptest.Server
	Root string // backing folder; OpenList path /a/b is Root/a/b

	Downloads atomic.Int64 // CDN fetches
	Puts      atomic.Int64
}

func New(root string) *Server {
	s := &Server{Root: root}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/fs/", s.api)
	mux.HandleFunc("/d/", s.d)
	mux.HandleFunc("/cdn/", s.cdn)
	s.Server = httptest.NewServer(mux)
	return s
}

func (s *Server) local(p string) string {
	return filepath.Join(s.Root, filepath.FromSlash(path.Clean("/"+p)))
}

// Sign is the sign the fake hands out for a path.
func Sign(p string) string {
	h := sha1.Sum([]byte("sign:" + p))
	return hex.EncodeToString(h[:8]) + ":0"
}

type entry struct {
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	IsDir    bool      `json:"is_dir"`
	Modified time.Time `json:"modified"`
	Sign     string    `json:"sign"`
	RawURL   string    `json:"raw_url"`
}

func reply(w http.ResponseWriter, code int, msg string, data any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"code": code, "message": msg, "data": data})
}

func (s *Server) entry(p string, fi os.FileInfo) entry {
	e := entry{Name: fi.Name(), Size: fi.Size(), IsDir: fi.IsDir(), Modified: fi.ModTime().UTC().Truncate(time.Second)}
	if fi.IsDir() {
		e.Size = 0
	} else {
		e.Sign = Sign(p)
	}
	return e
}

func (s *Server) api(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != Token {
		reply(w, 401, "token is invalidated", nil)
		return
	}
	op := strings.TrimPrefix(r.URL.Path, "/api/fs/")
	if op == "put" {
		p, err := url.PathUnescape(r.Header.Get("File-Path"))
		if err != nil || p == "" {
			reply(w, 400, "bad File-Path", nil)
			return
		}
		if _, err := os.Stat(filepath.Dir(s.local(p))); err != nil {
			reply(w, 500, "failed get dir: object not found", nil)
			return
		}
		f, err := os.Create(s.local(p))
		if err != nil {
			reply(w, 500, err.Error(), nil)
			return
		}
		n, err := io.Copy(f, r.Body)
		f.Close()
		if err != nil || n != r.ContentLength {
			os.Remove(s.local(p))
			reply(w, 500, "upload cut short", nil)
			return
		}
		s.Puts.Add(1)
		reply(w, 200, "success", nil)
		return
	}
	var in struct {
		Path  string   `json:"path"`
		Dir   string   `json:"dir"`
		Names []string `json:"names"`
	}
	json.NewDecoder(r.Body).Decode(&in)
	switch op {
	case "list":
		ents, err := os.ReadDir(s.local(in.Path))
		if err != nil {
			reply(w, 500, "failed get objs: object not found", nil)
			return
		}
		out := []entry{}
		for _, e := range ents {
			fi, err := e.Info()
			if err == nil {
				out = append(out, s.entry(path.Join(in.Path, e.Name()), fi))
			}
		}
		reply(w, 200, "success", map[string]any{"content": out, "total": len(out)})
	case "get":
		fi, err := os.Stat(s.local(in.Path))
		if err != nil {
			reply(w, 500, "object not found", nil)
			return
		}
		e := s.entry(in.Path, fi)
		e.RawURL = s.URL + "/cdn" + in.Path
		reply(w, 200, "success", e)
	case "mkdir":
		if err := os.MkdirAll(s.local(in.Path), 0o755); err != nil {
			reply(w, 500, err.Error(), nil)
			return
		}
		reply(w, 200, "success", nil)
	case "remove":
		for _, n := range in.Names {
			if err := os.RemoveAll(s.local(path.Join(in.Dir, n))); err != nil {
				reply(w, 500, err.Error(), nil)
				return
			}
		}
		reply(w, 200, "success", nil)
	default:
		reply(w, 404, "no such api", nil)
	}
}

// d checks the sign and redirects to the UA-bound CDN URL.
func (s *Server) d(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/d")
	if r.URL.Query().Get("sign") != Sign(p) {
		http.Error(w, `{"code":401,"message":"sign mismatch"}`, http.StatusUnauthorized)
		return
	}
	if _, err := os.Stat(s.local(p)); err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	u := s.URL + "/cdn" + (&url.URL{Path: p}).EscapedPath() + "?ua=" + url.QueryEscape(r.UserAgent())
	http.Redirect(w, r, u, http.StatusFound)
}

func (s *Server) cdn(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("ua") != r.UserAgent() {
		http.Error(w, "user agent mismatch", http.StatusForbidden)
		return
	}
	s.Downloads.Add(1)
	http.ServeFile(w, r, s.local(strings.TrimPrefix(r.URL.Path, "/cdn")))
}
