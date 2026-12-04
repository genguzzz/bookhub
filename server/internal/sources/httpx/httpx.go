// Package httpx builds the outbound HTTP clients of the sources. Every client honours the proxy configured
// for its source id (config.ProxyFunc / ProxyURL, default HTTPS_PROXY) — never http.DefaultClient.
//
//   - Plain: net/http for APIs and CDNs (MangaDex, OPDS, LibGen, Anna's Archive, Z-Library's CDN).
//   - Browser: bogdanfinn/tls-client with a Chrome TLS + HTTP/2 fingerprint for sites that fingerprint
//     clients (Z-Library's DiamWall). See browser.go.
package httpx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"bookhub/internal/config"
	"bookhub/internal/model"
)

// UA is the honest User-Agent for API sources (MangaDex asks for one; a fake browser UA gets challenged).
const UA = "bookhub/1.0 (personal library server)"

// BrowserUA is used for HTML sites that serve nothing to non-browser agents. It does not try to pass a
// fingerprint check (use Browser for that).
const BrowserUA = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/146.0.0.0 Safari/537.36"

// MaxPage caps the HTML/JSON bodies parsed by sources.
const MaxPage = 16 << 20

// Plain returns a net/http client using the proxy of source id. timeout 0 = no overall timeout
// (downloads; use the context instead).
func Plain(cfg *config.Config, id string, timeout time.Duration) *http.Client {
	tr := &http.Transport{
		Proxy:                 cfg.ProxyFunc(id),
		DialContext:           (&net.Dialer{Timeout: 20 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   20 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
	}
	return &http.Client{Transport: tr, Timeout: timeout}
}

// ReadAll reads at most limit bytes and fails when the body is larger.
func ReadAll(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("response larger than %d bytes", limit)
	}
	return b, nil
}

// Get performs a GET with the given headers and returns the body of a 2xx response (≤ MaxPage).
// Non-2xx responses become *StatusError.
func Get(ctx context.Context, c *http.Client, rawURL string, hdr map[string]string) ([]byte, *http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, nil, err
	}
	if _, ok := hdr["User-Agent"]; !ok {
		req.Header.Set("User-Agent", UA)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := ReadAll(resp.Body, MaxPage)
	if err != nil {
		return nil, resp, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return body, resp, &StatusError{URL: rawURL, Status: resp.StatusCode, Snippet: Snippet(body)}
	}
	return body, resp, nil
}

// StatusError is an unexpected HTTP status from a source.
type StatusError struct {
	URL     string
	Status  int
	Snippet string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("HTTP %d from %s: %s", e.Status, e.URL, e.Snippet)
}

// Snippet is a short single-line excerpt of a body for log lines (title if HTML).
func Snippet(b []byte) string {
	s := string(b)
	if i := strings.Index(strings.ToLower(s), "<title>"); i >= 0 {
		rest := s[i+7:]
		if j := strings.Index(strings.ToLower(rest), "</title>"); j >= 0 {
			return "title=" + strings.TrimSpace(rest[:j])
		}
	}
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 160 {
		s = s[:160]
	}
	return s
}

// NetError turns a transport/status error into the user-facing source error (Chinese message, retry
// action), keeping the technical cause for the log line. name is the source's display name.
func NetError(name string, err error) *model.UserError {
	var ue *model.UserError
	if errors.As(err, &ue) {
		return ue
	}
	var se *StatusError
	switch {
	case errors.Is(err, context.Canceled):
		return model.Errorf(model.CodeSourceError, "已取消").Wrap(err)
	case errors.Is(err, context.DeadlineExceeded) || isTimeout(err):
		return model.Errorf(model.CodeSourceError, "%s 响应超时", name).WithAction(model.ActionRetry, "重试").Wrap(err)
	case errors.As(err, &se) && se.Status == http.StatusTooManyRequests:
		return model.Errorf(model.CodeRateLimited, "%s 请求过于频繁，请稍后再试", name).WithAction(model.ActionRetry, "重试").Wrap(err)
	case errors.As(err, &se) && (se.Status == http.StatusForbidden || se.Status == 503):
		return model.Errorf(model.CodeSourceError, "%s 拒绝了访问（HTTP %d），可能被防护拦截", name, se.Status).WithAction(model.ActionRetry, "重试").Wrap(err)
	case errors.As(err, &se):
		return model.Errorf(model.CodeSourceError, "%s 返回错误（HTTP %d）", name, se.Status).WithAction(model.ActionRetry, "重试").Wrap(err)
	default:
		return model.Errorf(model.CodeSourceError, "未能连接 %s", name).WithAction(model.ActionRetry, "重试").Wrap(err)
	}
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// OpenRange starts a (resumable) GET of a file. offset>0 sends Range; a server that ignores Range
// (200 instead of 206) is an error rather than silently restarting, so the caller can decide.
// total is the full file size or -1.
func OpenRange(ctx context.Context, c *http.Client, rawURL string, hdr map[string]string, offset int64) (io.ReadCloser, int64, *http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, -1, nil, err
	}
	req.Header.Set("User-Agent", UA)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, -1, nil, err
	}
	switch {
	case offset > 0 && resp.StatusCode == http.StatusPartialContent:
		total := int64(-1)
		if cr := resp.Header.Get("Content-Range"); cr != "" {
			var a, b, t int64
			if _, err := fmt.Sscanf(cr, "bytes %d-%d/%d", &a, &b, &t); err == nil {
				total = t
			}
		}
		return resp.Body, total, resp, nil
	case offset > 0 && resp.StatusCode == http.StatusOK:
		resp.Body.Close()
		return nil, -1, resp, fmt.Errorf("server ignored Range (HTTP 200) for %s", rawURL)
	case resp.StatusCode == http.StatusOK:
		return resp.Body, resp.ContentLength, resp, nil
	default:
		b, _ := ReadAll(resp.Body, 64<<10)
		resp.Body.Close()
		return nil, -1, resp, &StatusError{URL: rawURL, Status: resp.StatusCode, Snippet: Snippet(b)}
	}
}
