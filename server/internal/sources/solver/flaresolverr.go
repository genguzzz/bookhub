package solver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// FlareSolverr talks to FlareSolverr's HTTP API (POST {base}/v1). A named browser session is created
// once per source and reused: a warm session answers in a few seconds, a new one re-solves (~15 s).
type FlareSolverr struct {
	Base   string
	client *http.Client // FlareSolverr is a local/LAN service: no proxy

	mu      sync.Mutex
	created map[string]bool
}

func NewFlareSolverr(base string) *FlareSolverr {
	return &FlareSolverr{
		Base:    strings.TrimRight(base, "/"),
		client:  &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 3 * time.Minute},
		created: map[string]bool{},
	}
}

func (f *FlareSolverr) Name() string { return "FlareSolverr" }

type fsProxy struct {
	URL string `json:"url"`
}

type fsRequest struct {
	Cmd        string   `json:"cmd"`
	URL        string   `json:"url,omitempty"`
	Session    string   `json:"session,omitempty"`
	MaxTimeout int      `json:"maxTimeout,omitempty"`
	Proxy      *fsProxy `json:"proxy,omitempty"`
}

type fsResponse struct {
	Status   string   `json:"status"`
	Message  string   `json:"message"`
	Sessions []string `json:"sessions"`
	Solution *struct {
		URL       string            `json:"url"`
		Status    int               `json:"status"`
		Headers   map[string]string `json:"headers"`
		Response  string            `json:"response"`
		Cookies   []browserCookie   `json:"cookies"`
		UserAgent string            `json:"userAgent"`
	} `json:"solution"`
}

func (f *FlareSolverr) call(ctx context.Context, r fsRequest) (*fsResponse, error) {
	b, _ := json.Marshal(r)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.Base+"/v1", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("flaresolverr %s: %w", r.Cmd, err)
	}
	defer resp.Body.Close()
	var out fsResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("flaresolverr %s: HTTP %d, bad JSON: %w", r.Cmd, resp.StatusCode, err)
	}
	if out.Status != "ok" {
		return &out, fmt.Errorf("flaresolverr %s: %s", r.Cmd, out.Message)
	}
	return &out, nil
}

// ensureSession creates the named session unless FlareSolverr already lists it.
func (f *FlareSolverr) ensureSession(ctx context.Context, name string, proxy *fsProxy) error {
	f.mu.Lock()
	done := f.created[name]
	f.mu.Unlock()
	if done {
		return nil
	}
	list, err := f.call(ctx, fsRequest{Cmd: "sessions.list"})
	if err != nil {
		return err
	}
	found := false
	for _, s := range list.Sessions {
		if s == name {
			found = true
		}
	}
	if !found {
		if _, err := f.call(ctx, fsRequest{Cmd: "sessions.create", Session: name, Proxy: proxy}); err != nil {
			return err
		}
	}
	f.mu.Lock()
	f.created[name] = true
	f.mu.Unlock()
	return nil
}

func (f *FlareSolverr) Solve(ctx context.Context, r Request) (*Solution, error) {
	timeout := r.Timeout
	if timeout == 0 {
		timeout = 60 * time.Second
	}
	var proxy *fsProxy
	if r.ProxyURL != "" {
		proxy = &fsProxy{URL: r.ProxyURL}
	}
	fr := fsRequest{Cmd: "request.get", URL: r.URL, MaxTimeout: int(timeout / time.Millisecond)}
	if r.Session != "" {
		if err := f.ensureSession(ctx, r.Session, proxy); err != nil {
			return nil, err
		}
		fr.Session = r.Session
	} else {
		fr.Proxy = proxy
	}
	out, err := f.call(ctx, fr)
	if err != nil {
		if r.Session != "" && strings.Contains(strings.ToLower(err.Error()), "session") {
			// FlareSolverr restarted and lost the session: the next explicit solve recreates it.
			f.mu.Lock()
			delete(f.created, r.Session)
			f.mu.Unlock()
		}
		return nil, err
	}
	if out.Solution == nil {
		return nil, fmt.Errorf("flaresolverr: empty solution")
	}
	s := out.Solution
	hdr := filterHeaders(s.Headers)
	hdr["User-Agent"] = s.UserAgent
	return &Solution{URL: s.URL, Status: s.Status, Title: titleOf(s.Response), UserAgent: s.UserAgent,
		Headers: hdr, Cookies: convertCookies(s.Cookies)}, nil
}
