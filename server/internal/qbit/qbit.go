// Package qbit is a small client for the qBittorrent WebUI API v2 (4.1+ and 5.x): log in, add a magnet or a
// .torrent, read a torrent and its files, set file priorities and delete. The magnet source's download tasks use it
// (docs/SOURCES.md "prowlarr", docs/DESIGN.md §6).
//
// API: POST /api/v2/auth/login (form username, password) → cookie SID (5.x: QBT_SID_<port>); every other call carries the cookie. A 403
// means the session expired: the client logs in again once and repeats that call (part of the protocol, not a
// retry layer). POST /api/v2/torrents/add (multipart urls | torrents, savepath, category), GET torrents/info?hashes=,
// GET torrents/files?hash=, POST torrents/filePrio (hash, id=a|b, priority), POST torrents/delete (hashes,
// deleteFiles).
package qbit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Options configure a Client.
type Options struct {
	URL, User, Password string
	Proxy               func(*http.Request) (*url.URL, error)
}

// Client talks to one qBittorrent WebUI.
type Client struct {
	base, user, pass string
	http             *http.Client

	mu           sync.Mutex
	sid, sidName string // the session cookie (its name differs between 4.x and 5.x)
}

// New returns nil when no URL is configured.
func New(o Options) *Client {
	if strings.TrimSpace(o.URL) == "" {
		return nil
	}
	tr := &http.Transport{Proxy: o.Proxy, MaxIdleConnsPerHost: 4, IdleConnTimeout: 90 * time.Second}
	return &Client{base: strings.TrimRight(o.URL, "/"), user: o.User, pass: o.Password,
		http: &http.Client{Transport: tr, Timeout: 60 * time.Second}}
}

// Base is the WebUI URL (for status rows; holds no secret).
func (c *Client) Base() string { return c.base }

// Error is a qBittorrent failure: an HTTP status or an API answer such as "Fails.".
type Error struct {
	Op      string
	Status  int
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("qbittorrent %s: %d %s", e.Op, e.Status, e.Message)
}

// ErrLogin is returned when qBittorrent refuses the user name or password (or has banned this IP).
var ErrLogin = errors.New("qbittorrent login refused")

func (c *Client) login(ctx context.Context) error {
	form := url.Values{"username": {c.user}, "password": {c.pass}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/api/v2/auth/login", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", c.base) // CSRF check of the WebUI
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("qbittorrent login: %w", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	if resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("%w: HTTP 403 (too many failed logins: IP banned for a while)", ErrLogin)
	}
	// 4.x: 200 "Ok." + cookie SID; 5.x: 204 + cookie QBT_SID_<port>
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		return &Error{Op: "login", Status: resp.StatusCode, Message: strings.TrimSpace(string(b))}
	}
	for _, ck := range resp.Cookies() {
		if ck.Name == "SID" || strings.HasPrefix(ck.Name, "QBT_SID_") {
			c.mu.Lock()
			c.sid, c.sidName = ck.Value, ck.Name
			c.mu.Unlock()
			return nil
		}
	}
	if strings.TrimSpace(string(b)) == "Ok." {
		// authentication disabled for this address (WebUI "bypass authentication for clients on localhost/whitelist")
		return nil
	}
	return fmt.Errorf("%w: %s", ErrLogin, strings.TrimSpace(string(b)))
}

// call sends one API request; body builds a fresh body per attempt (nil = GET).
func (c *Client) call(ctx context.Context, op string, query url.Values, body func() (io.Reader, string, error)) ([]byte, error) {
	for attempt := 0; ; attempt++ {
		c.mu.Lock()
		sid, sidName := c.sid, c.sidName
		c.mu.Unlock()
		if sid == "" && attempt == 0 {
			if err := c.login(ctx); err != nil {
				return nil, err
			}
			c.mu.Lock()
			sid, sidName = c.sid, c.sidName
			c.mu.Unlock()
		}
		u := c.base + "/api/v2/" + op
		if len(query) > 0 {
			u += "?" + query.Encode()
		}
		method := http.MethodGet
		var rd io.Reader
		ctype := ""
		if body != nil {
			method = http.MethodPost
			var err error
			if rd, ctype, err = body(); err != nil {
				return nil, err
			}
		}
		req, err := http.NewRequestWithContext(ctx, method, u, rd)
		if err != nil {
			return nil, err
		}
		if ctype != "" {
			req.Header.Set("Content-Type", ctype)
		}
		req.Header.Set("Referer", c.base)
		if sid != "" {
			req.AddCookie(&http.Cookie{Name: sidName, Value: sid})
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return nil, fmt.Errorf("qbittorrent %s: %w", op, err)
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("qbittorrent %s: %w", op, err)
		}
		if resp.StatusCode == http.StatusForbidden && attempt == 0 {
			// session expired: log in again and repeat this call once
			if err := c.login(ctx); err != nil {
				return nil, err
			}
			continue
		}
		if resp.StatusCode != http.StatusOK {
			return nil, &Error{Op: op, Status: resp.StatusCode, Message: strings.TrimSpace(string(b))}
		}
		return b, nil
	}
}

func form(v url.Values) func() (io.Reader, string, error) {
	return func() (io.Reader, string, error) {
		return strings.NewReader(v.Encode()), "application/x-www-form-urlencoded", nil
	}
}

// Version returns the application version ("v4.6.7").
func (c *Client) Version(ctx context.Context) (string, error) {
	b, err := c.call(ctx, "app/version", nil, nil)
	return strings.TrimSpace(string(b)), err
}

// Add adds a torrent: a magnet link, or the contents of a .torrent file (file wins when both are given). The
// torrent starts at once, saving into savePath with the category. qBittorrent answers "Fails." when it already
// has the torrent.
func (c *Client) Add(ctx context.Context, magnet string, file []byte, savePath, category string) error {
	body := func() (io.Reader, string, error) {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		if len(file) > 0 {
			fw, err := w.CreateFormFile("torrents", "bookhub.torrent")
			if err != nil {
				return nil, "", err
			}
			fw.Write(file)
		} else {
			w.WriteField("urls", magnet)
		}
		w.WriteField("savepath", savePath)
		w.WriteField("category", category)
		w.WriteField("autoTMM", "false")
		if err := w.Close(); err != nil {
			return nil, "", err
		}
		return &buf, w.FormDataContentType(), nil
	}
	// 4.x answers "Ok." / "Fails.", 5.1+ a JSON summary; the caller checks the result with Info(hash)
	_, err := c.call(ctx, "torrents/add", nil, body)
	return err
}

// Torrent is one entry of torrents/info.
type Torrent struct {
	Hash       string  `json:"hash"`
	Name       string  `json:"name"`
	State      string  `json:"state"`    // downloading, stalledDL, metaDL, uploading, stalledUP, pausedDL/stoppedDL, error, missingFiles, …
	Progress   float64 `json:"progress"` // 0..1 of the selected files
	DLSpeed    int64   `json:"dlspeed"`
	Size       int64   `json:"size"` // selected files
	TotalSize  int64   `json:"total_size"`
	Downloaded int64   `json:"downloaded"`
	AmountLeft int64   `json:"amount_left"`
	NumSeeds   int     `json:"num_seeds"`
	NumLeechs  int     `json:"num_leechs"`
	SavePath   string  `json:"save_path"`
	Category   string  `json:"category"`
}

// HasMetadata reports whether qBittorrent knows the torrent's files (a magnet first fetches them from peers).
func (t *Torrent) HasMetadata() bool {
	return t.State != "metaDL" && t.State != "forcedMetaDL" && t.TotalSize > 0
}

// Info returns the torrent with this hash, or nil when qBittorrent does not have it.
func (c *Client) Info(ctx context.Context, hash string) (*Torrent, error) {
	b, err := c.call(ctx, "torrents/info", url.Values{"hashes": {strings.ToLower(hash)}}, nil)
	if err != nil {
		return nil, err
	}
	var list []Torrent
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, fmt.Errorf("qbittorrent torrents/info: %w", err)
	}
	for i := range list {
		if strings.EqualFold(list[i].Hash, hash) {
			return &list[i], nil
		}
	}
	return nil, nil
}

// File is one entry of torrents/files. Name is the path inside the save path ("Folder/book.epub").
type File struct {
	Index    int     `json:"index"`
	Name     string  `json:"name"`
	Size     int64   `json:"size"`
	Progress float64 `json:"progress"`
	Priority int     `json:"priority"` // 0 = do not download
}

// Files lists the torrent's files (empty until a magnet's metadata has arrived).
func (c *Client) Files(ctx context.Context, hash string) ([]File, error) {
	b, err := c.call(ctx, "torrents/files", url.Values{"hash": {strings.ToLower(hash)}}, nil)
	if err != nil {
		return nil, err
	}
	var list []File
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, fmt.Errorf("qbittorrent torrents/files: %w", err)
	}
	for i := range list {
		if list[i].Index == 0 && i > 0 { // qBittorrent < 4.2 has no index field: it is the position
			list[i].Index = i
		}
	}
	return list, nil
}

// SetPriority sets the priority of files (0 = skip, 1 = normal).
func (c *Client) SetPriority(ctx context.Context, hash string, ids []int, priority int) error {
	if len(ids) == 0 {
		return nil
	}
	s := make([]string, len(ids))
	for i, id := range ids {
		s[i] = strconv.Itoa(id)
	}
	_, err := c.call(ctx, "torrents/filePrio", nil, form(url.Values{"hash": {strings.ToLower(hash)}, "id": {strings.Join(s, "|")},
		"priority": {strconv.Itoa(priority)}}))
	return err
}

// Delete removes the torrent; deleteFiles also removes its downloaded data.
func (c *Client) Delete(ctx context.Context, hash string, deleteFiles bool) error {
	_, err := c.call(ctx, "torrents/delete", nil, form(url.Values{"hashes": {strings.ToLower(hash)}, "deleteFiles": {strconv.FormatBool(deleteFiles)}}))
	return err
}
