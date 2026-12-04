// Package cookiestore is a small persisted cookie jar for one source: data/sources/<id>/cookies.json (0600).
// It is deliberately simpler than net/http/cookiejar: sources need to list, export (to a solver or a
// browser-fingerprint client) and replace cookies as a whole, and the jar must survive restarts.
// Cookie values are secrets: never log them (Names() exists for log lines).
package cookiestore

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Cookie struct {
	Name     string    `json:"name"`
	Value    string    `json:"value"`
	Domain   string    `json:"domain"` // leading "." = include subdomains; bare host = host-only
	Path     string    `json:"path"`
	Expires  time.Time `json:"expires"` // zero = session cookie (kept until replaced)
	Secure   bool      `json:"secure,omitempty"`
	HTTPOnly bool      `json:"httpOnly,omitempty"`
}

func (c Cookie) expired(now time.Time) bool { return !c.Expires.IsZero() && !c.Expires.After(now) }

type Jar struct {
	mu      sync.Mutex
	path    string // "" = in memory only (tests)
	cookies []Cookie
}

// Open loads path (missing file = empty jar). path "" gives an in-memory jar.
func Open(path string) (*Jar, error) {
	j := &Jar{path: path}
	if path == "" {
		return j, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return j, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &j.cookies); err != nil {
		return nil, err
	}
	return j, nil
}

func (j *Jar) saveLocked() error {
	if j.path == "" {
		return nil
	}
	now := time.Now()
	keep := j.cookies[:0]
	for _, c := range j.cookies {
		if !c.expired(now) {
			keep = append(keep, c)
		}
	}
	j.cookies = keep
	b, err := json.MarshalIndent(j.cookies, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(j.path), 0o700); err != nil {
		return err
	}
	tmp := j.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, j.path)
}

func domainMatch(cookieDomain, host string) bool {
	d := strings.ToLower(cookieDomain)
	host = strings.ToLower(host)
	if strings.HasPrefix(d, ".") {
		d = d[1:]
		return host == d || strings.HasSuffix(host, "."+d)
	}
	return host == d
}

// Header returns the Cookie header value for u (unexpired, matching domain/path/secure).
func (j *Jar) Header(u *url.URL) string {
	j.mu.Lock()
	defer j.mu.Unlock()
	now := time.Now()
	var parts []string
	seen := map[string]bool{}
	// Longer paths first (RFC 6265 ordering); later duplicates by name are dropped.
	cs := append([]Cookie(nil), j.cookies...)
	sort.SliceStable(cs, func(a, b int) bool { return len(cs[a].Path) > len(cs[b].Path) })
	p := u.EscapedPath()
	if p == "" {
		p = "/"
	}
	for _, c := range cs {
		if c.expired(now) || !domainMatch(c.Domain, u.Hostname()) || seen[c.Name] {
			continue
		}
		if c.Secure && u.Scheme != "https" {
			continue
		}
		if c.Path != "" && c.Path != "/" && !strings.HasPrefix(p, c.Path) {
			continue
		}
		seen[c.Name] = true
		parts = append(parts, c.Name+"="+c.Value)
	}
	return strings.Join(parts, "; ")
}

// Update applies Set-Cookie headers received from u and saves the jar.
func (j *Jar) Update(u *url.URL, setCookie []string) error {
	if len(setCookie) == 0 {
		return nil
	}
	h := http.Header{"Set-Cookie": setCookie}
	resp := http.Response{Header: h}
	now := time.Now()
	var add []Cookie
	for _, hc := range resp.Cookies() {
		c := Cookie{Name: hc.Name, Value: hc.Value, Path: hc.Path, Secure: hc.Secure, HTTPOnly: hc.HttpOnly}
		if c.Path == "" {
			c.Path = "/"
		}
		if hc.Domain != "" {
			c.Domain = "." + strings.TrimPrefix(strings.ToLower(hc.Domain), ".")
		} else {
			c.Domain = strings.ToLower(u.Hostname())
		}
		switch {
		case hc.MaxAge < 0:
			c.Expires = now.Add(-time.Second)
		case hc.MaxAge > 0:
			c.Expires = now.Add(time.Duration(hc.MaxAge) * time.Second)
		case !hc.Expires.IsZero():
			c.Expires = hc.Expires
		}
		add = append(add, c)
	}
	return j.Merge(add)
}

// Merge replaces cookies with the same name+domain+path and adds the rest, then saves.
func (j *Jar) Merge(cs []Cookie) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, c := range cs {
		if c.Path == "" {
			c.Path = "/"
		}
		replaced := false
		for i, old := range j.cookies {
			if old.Name == c.Name && strings.EqualFold(old.Domain, c.Domain) && old.Path == c.Path {
				j.cookies[i] = c
				replaced = true
				break
			}
		}
		if !replaced {
			j.cookies = append(j.cookies, c)
		}
	}
	return j.saveLocked()
}

// Get returns the unexpired cookie with this name (any domain).
func (j *Jar) Get(name string) (Cookie, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	now := time.Now()
	for _, c := range j.cookies {
		if c.Name == name && !c.expired(now) {
			return c, true
		}
	}
	return Cookie{}, false
}

// Delete removes all cookies with these names and saves.
func (j *Jar) Delete(names ...string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	drop := map[string]bool{}
	for _, n := range names {
		drop[n] = true
	}
	keep := j.cookies[:0]
	for _, c := range j.cookies {
		if !drop[c.Name] {
			keep = append(keep, c)
		}
	}
	j.cookies = keep
	return j.saveLocked()
}

// All returns a copy of the unexpired cookies.
func (j *Jar) All() []Cookie {
	j.mu.Lock()
	defer j.mu.Unlock()
	now := time.Now()
	out := make([]Cookie, 0, len(j.cookies))
	for _, c := range j.cookies {
		if !c.expired(now) {
			out = append(out, c)
		}
	}
	return out
}

// Names lists unexpired cookie names (for log lines; never log values).
func (j *Jar) Names() []string {
	var out []string
	for _, c := range j.All() {
		out = append(out, c.Name)
	}
	sort.Strings(out)
	return out
}
