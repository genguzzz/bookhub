// Package openlist is a small client for an OpenList (AList fork) server: list, get (sign), mkdir,
// upload, remove and download of files. Libraries with storage "openlist" keep their book files there
// (docs/DESIGN.md §5 "Storage"); the server only caches files it needs to read.
//
// API: POST /api/fs/list {path}, POST /api/fs/get {path} → data.sign, PUT /api/fs/put (File-Path
// header, body = file), POST /api/fs/mkdir {path}, POST /api/fs/remove {dir, names}. Every call carries
// "Authorization: <token>". Responses are {code, message, data}; code 200 is success.
// Downloads go through /d/<path>?sign=…, which 302-redirects to the storage CDN (115) when the
// storage is in 302 mode; CDN links are bound to the User-Agent of whoever asked for /d/, so the
// redirect is followed by the same client with the same User-Agent.
package openlist

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

// UserAgent is sent on every request, including the CDN redirect of a download.
const UserAgent = "bookhub"

// Client talks to one OpenList server.
type Client struct {
	base      string // internal API base, no trailing slash
	public    string // public base for /d/ links handed to clients
	token     string
	tokenFile string
	http      *http.Client
	dl        *http.Client

	mu    sync.Mutex
	signs map[string]signEntry
}

type signEntry struct {
	sign    string
	fetched time.Time
}

// signTTL bounds how long a sign is reused for /link. Signs are long-lived (OpenList's link expiry
// setting); the short reuse only saves fs/get calls when a client opens the same book again.
const signTTL = 10 * time.Minute

// Options configure a Client. TokenFile, when set, is read on every call (rotation without restart);
// it holds either the bare token or a KEY=VALUE line OPENLIST_TOKEN=….
type Options struct {
	URL, PublicURL   string
	Token, TokenFile string
	Proxy            func(*http.Request) (*url.URL, error)
}

// New returns nil when no URL is configured.
func New(o Options) *Client {
	if strings.TrimSpace(o.URL) == "" {
		return nil
	}
	pub := strings.TrimRight(o.PublicURL, "/")
	if pub == "" {
		pub = strings.TrimRight(o.URL, "/")
	}
	tr := &http.Transport{Proxy: o.Proxy, MaxIdleConnsPerHost: 4, IdleConnTimeout: 90 * time.Second}
	return &Client{
		base: strings.TrimRight(o.URL, "/"), public: pub, token: o.Token, tokenFile: o.TokenFile,
		http:  &http.Client{Transport: tr, Timeout: 60 * time.Second},
		dl:    &http.Client{Transport: tr}, // whole-file downloads and uploads: bounded by ctx only
		signs: map[string]signEntry{},
	}
}

// Entry is one file or folder.
type Entry struct {
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	IsDir    bool      `json:"is_dir"`
	Modified time.Time `json:"modified"`
	Sign     string    `json:"sign"`
	RawURL   string    `json:"raw_url"`
}

// Error is an OpenList failure (HTTP status or the code in the JSON body).
type Error struct {
	Op, Path string
	Code     int
	Message  string
}

func (e *Error) Error() string {
	return fmt.Sprintf("openlist %s %s: %d %s", e.Op, e.Path, e.Code, e.Message)
}

// IsNotFound reports whether err says the path does not exist.
func IsNotFound(err error) bool {
	var e *Error
	if !errors.As(err, &e) {
		return false
	}
	m := strings.ToLower(e.Message)
	return e.Code == 404 || strings.Contains(m, "not found") || strings.Contains(m, "not exist")
}

func (c *Client) authToken() (string, error) {
	if c.tokenFile == "" {
		if c.token == "" {
			return "", errors.New("OPENLIST_TOKEN is not set")
		}
		return c.token, nil
	}
	b, err := os.ReadFile(c.tokenFile)
	if err != nil {
		return "", fmt.Errorf("OPENLIST_TOKEN_FILE: %w", err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "export "))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			if strings.TrimSpace(k) == "OPENLIST_TOKEN" {
				return strings.Trim(strings.TrimSpace(v), `"'`), nil
			}
			continue
		}
		return line, nil
	}
	return "", errors.New("OPENLIST_TOKEN_FILE holds no token")
}

func (c *Client) call(ctx context.Context, op, p string, body any, out any) error {
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/api/fs/"+op, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.do(c.http, req, op, p, out)
}

func (c *Client) do(hc *http.Client, req *http.Request, op, p string, out any) error {
	tok, err := c.authToken()
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", tok)
	req.Header.Set("User-Agent", UserAgent)
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("openlist %s %s: %w", op, p, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return fmt.Errorf("openlist %s %s: %w", op, p, err)
	}
	var env struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return &Error{Op: op, Path: p, Code: resp.StatusCode, Message: strings.TrimSpace(string(raw[:min(len(raw), 200)]))}
	}
	if resp.StatusCode != http.StatusOK || env.Code != 200 {
		code := env.Code
		if code == 0 {
			code = resp.StatusCode
		}
		return &Error{Op: op, Path: p, Code: code, Message: env.Message}
	}
	if out != nil && len(env.Data) > 0 && string(env.Data) != "null" {
		return json.Unmarshal(env.Data, out)
	}
	return nil
}

// List returns the entries of a folder. refresh asks OpenList to re-read the folder from the storage
// instead of its directory cache.
func (c *Client) List(ctx context.Context, dir string, refresh bool) ([]Entry, error) {
	var d struct {
		Content []Entry `json:"content"`
	}
	err := c.call(ctx, "list", dir, map[string]any{"path": dir, "page": 1, "per_page": 0, "refresh": refresh}, &d)
	return d.Content, err
}

// Get returns one entry (with its download sign).
func (c *Client) Get(ctx context.Context, p string) (*Entry, error) {
	var e Entry
	if err := c.call(ctx, "get", p, map[string]any{"path": p}, &e); err != nil {
		return nil, err
	}
	if e.Sign != "" {
		c.mu.Lock()
		c.signs[p] = signEntry{sign: e.Sign, fetched: time.Now()}
		c.mu.Unlock()
	}
	return &e, nil
}

// Mkdir creates a folder and its parents (OpenList's MakeDir is recursive; an existing folder is fine).
func (c *Client) Mkdir(ctx context.Context, dir string) error {
	return c.call(ctx, "mkdir", dir, map[string]any{"path": dir}, nil)
}

// Remove deletes files or folders by name inside dir.
func (c *Client) Remove(ctx context.Context, dir string, names ...string) error {
	if err := c.call(ctx, "remove", path.Join(dir, strings.Join(names, ",")), map[string]any{"dir": dir, "names": names}, nil); err != nil {
		return err
	}
	c.mu.Lock()
	for _, n := range names {
		delete(c.signs, path.Join(dir, n))
	}
	c.mu.Unlock()
	return nil
}

// Put uploads a local file to dst (a full path; the parent folder must exist). Synchronous: OpenList
// answers once the storage has the file.
func (c *Client) Put(ctx context.Context, src, dst string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.base+"/api/fs/put", f)
	if err != nil {
		return err
	}
	req.ContentLength = st.Size()
	req.Header.Set("File-Path", url.PathEscape(dst))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("As-Task", "false")
	if err := c.do(c.dl, req, "put", dst, nil); err != nil {
		return err
	}
	c.mu.Lock()
	delete(c.signs, dst)
	c.mu.Unlock()
	return nil
}

// sign returns a download sign for p, reusing one fetched within signTTL.
func (c *Client) sign(ctx context.Context, p string) (string, error) {
	c.mu.Lock()
	s, ok := c.signs[p]
	c.mu.Unlock()
	if ok && time.Since(s.fetched) < signTTL {
		return s.sign, nil
	}
	e, err := c.Get(ctx, p)
	if err != nil {
		return "", err
	}
	return e.Sign, nil
}

func dPath(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return "/d" + strings.Join(parts, "/")
}

// Link is a public download link for clients.
type Link struct {
	URL       string
	ExpiresAt *time.Time // nil = the sign does not expire
}

// PublicLink returns the signed public /d/ link of a file (302 to the storage CDN).
func (c *Client) PublicLink(ctx context.Context, p string) (*Link, error) {
	s, err := c.sign(ctx, p)
	if err != nil {
		return nil, err
	}
	u := c.public + dPath(p)
	if s != "" {
		u += "?sign=" + url.QueryEscape(s)
	}
	return &Link{URL: u, ExpiresAt: signExpiry(s)}, nil
}

// signExpiry reads the expiry from an OpenList sign ("<hmac>:<unix expiry>", 0 = never).
func signExpiry(s string) *time.Time {
	i := strings.LastIndexByte(s, ':')
	if i < 0 {
		return nil
	}
	n, err := strconv.ParseInt(s[i+1:], 10, 64)
	if err != nil || n <= 0 {
		return nil
	}
	t := time.Unix(n, 0).UTC()
	return &t
}

// Download streams a file into w through the internal /d/ link, following the CDN redirect with
// the same User-Agent. It returns the number of bytes written.
func (c *Client) Download(ctx context.Context, p string, w io.Writer) (int64, error) {
	s, err := c.sign(ctx, p)
	if err != nil {
		return 0, err
	}
	u := c.base + dPath(p)
	if s != "" {
		u += "?sign=" + url.QueryEscape(s)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", UserAgent)
	resp, err := c.dl.Do(req)
	if err != nil {
		return 0, fmt.Errorf("openlist download %s: %w", p, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			c.mu.Lock()
			delete(c.signs, p) // a stale sign: the next attempt fetches a new one
			c.mu.Unlock()
		}
		return 0, &Error{Op: "download", Path: p, Code: resp.StatusCode, Message: strings.TrimSpace(string(b))}
	}
	return io.Copy(w, resp.Body)
}
