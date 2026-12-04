package annas

// Page transport: every request to a mirror (search, /md5/, fast_download.json) goes through the
// Chrome-fingerprinted httpx.Browser with a persisted cookie jar. DDoS-Guard answers an uncleared
// client with 302 → ?check=1 and then a 403 JS challenge page. The designed flow on a challenge:
// solve once with the configured solver (session "bookhub-annas"), store its cookies + User-Agent /
// client hints, repeat the request once. Anything else is an error with a user action — no retries.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"bookhub/internal/model"
	"bookhub/internal/sources/httpx"
	"bookhub/internal/sources/solver"
)

const (
	solverSession = "bookhub-annas"
	solveTimeout  = 90 * time.Second
	pageTimeout   = 40 * time.Second
	maxRedirects  = 5
)

var (
	ddgTitleRE = regexp.MustCompile(`(?i)<title>\s*ddos-guard\s*</title>`)
	ddgPageRE  = regexp.MustCompile(`/\.well-known/ddos-guard/(js-challenge|ddg-captcha-page)/`)
)

// isChallenge reports whether a response is DDoS-Guard's check instead of the page: the 302 to
// ?check=1, or the 403/200 challenge / manual-captcha page (title "DDoS-Guard", /.well-known/ddos-guard/).
func isChallenge(status int, hdr http.Header, body []byte) bool {
	ddg := strings.EqualFold(hdr.Get("Server"), "ddos-guard")
	if status >= 300 && status < 400 {
		return ddg && strings.Contains(hdr.Get("Location"), "check=1")
	}
	head := body[:min(len(body), 4096)]
	return (ddg || status == http.StatusForbidden) && (ddgTitleRE.Match(head) || ddgPageRE.Match(head))
}

// needsSetupMsg is the error and status text when a challenge is hit without a solver.
const needsSetupMsg = "需要配置 FLARESOLVERR_URL 才能通过 Anna's Archive 的 DDoS-Guard"

// errChallenge marks a challenge the flow could not clear (wrapped into a UserError by fail()).
var errChallenge = errors.New("ddos-guard challenge")

// browserHeaders are the solver's User-Agent + client hints, persisted next to the cookies because
// the clearance is bound to them.
func (s *Source) headersPath() string {
	if s.d.Dir == "" {
		return ""
	}
	return filepath.Join(s.d.Dir, "browser.json")
}

func (s *Source) loadHeaders() map[string]string {
	h := map[string]string{"User-Agent": httpx.BrowserUA}
	p := s.headersPath()
	if p == "" {
		return h
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return h
	}
	var saved map[string]string
	if err == nil {
		err = json.Unmarshal(b, &saved)
	}
	if err != nil || saved["User-Agent"] == "" {
		s.d.Log.Warn("annas browser headers unreadable, using defaults", "path", p, "err", err)
		return h
	}
	return saved
}

func (s *Source) saveHeaders(h map[string]string) error {
	p := s.headersPath()
	if p == "" {
		return nil
	}
	b, _ := json.MarshalIndent(h, "", " ")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o600)
}

// browser returns the current client (built lazily from the persisted headers).
func (s *Source) browser() (*httpx.Browser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.br != nil {
		return s.br, nil
	}
	b, err := httpx.NewBrowser(s.d.Config.ProxyURL(ID), s.loadHeaders(), s.jar, pageTimeout)
	if err != nil {
		return nil, err
	}
	s.br = b
	return b, nil
}

type page struct {
	status int
	header http.Header
	body   []byte
}

// send performs one GET, following same-site redirects (not DDoS-Guard's check redirect, which is
// returned so the caller sees the challenge).
func (s *Source) send(ctx context.Context, rawURL string, mode httpx.Mode) (*page, error) {
	b, err := s.browser()
	if err != nil {
		return nil, err
	}
	for range maxRedirects + 1 {
		resp, err := b.Do(ctx, http.MethodGet, rawURL, nil, mode, nil)
		if err != nil {
			return nil, err
		}
		body, err := httpx.ReadAll(resp.Body, httpx.MaxPage)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		p := &page{status: resp.Status, header: resp.Header, body: body}
		loc := resp.Header.Get("Location")
		if resp.Status < 300 || resp.Status >= 400 || loc == "" || isChallenge(p.status, p.header, p.body) {
			return p, nil
		}
		next, err := resp.URL.Parse(loc)
		if err != nil {
			return nil, fmt.Errorf("bad redirect %q: %w", loc, err)
		}
		rawURL = next.String()
	}
	return nil, fmt.Errorf("too many redirects at %s", rawURL)
}

// fetch is send + the challenge flow. It returns the response whatever its status (callers decide).
func (s *Source) fetch(ctx context.Context, rawURL string, mode httpx.Mode) (*page, error) {
	start := time.Now()
	p, err := s.send(ctx, rawURL, mode)
	if err != nil || !isChallenge(p.status, p.header, p.body) {
		s.noteResult(err)
		return p, err
	}
	if s.d.Solver == nil {
		s.setState(model.SourceNeedsSetup, needsSetupMsg)
		return nil, model.Errorf(model.CodeUnavailable, needsSetupMsg).WithAction(model.ActionSettings, "打开设置").
			Wrap(fmt.Errorf("%w at %s (HTTP %d), no solver configured", errChallenge, rawURL, p.status))
	}
	if err := s.solve(ctx, rawURL, start); err != nil {
		return nil, err
	}
	p, err = s.send(ctx, rawURL, mode)
	if err != nil {
		return nil, err
	}
	if isChallenge(p.status, p.header, p.body) {
		const msg = "Anna's Archive 的 DDoS-Guard 验证后仍被拦截"
		s.setState(model.SourceNeedsVerification, msg)
		return nil, model.Errorf(model.CodeSourceVerification, msg).WithAction(model.ActionVerify, "重新验证").
			Wrap(fmt.Errorf("%w still served after solving at %s (HTTP %d, cookies %v)", errChallenge, rawURL, p.status, s.jar.Names()))
	}
	s.noteResult(nil)
	return p, nil
}

// solve clears the challenge for rawURL's mirror once. Concurrent callers that hit the same challenge
// wait for one solve: a solve that finished after the caller's request started counts for it.
func (s *Source) solve(ctx context.Context, rawURL string, since time.Time) error {
	s.solveMu.Lock()
	defer s.solveMu.Unlock()
	if s.solvedAt.After(since) {
		return nil
	}
	u, _ := url.Parse(rawURL)
	s.d.Log.Info("annas DDoS-Guard challenge, solving", "solver", s.d.Solver.Name(), "host", u.Host)
	t0 := time.Now()
	sol, err := s.d.Solver.Solve(ctx, solver.Request{URL: rawURL, ProxyURL: s.d.Config.ProxyURL(ID), Session: solverSession, Timeout: solveTimeout})
	if err != nil {
		const msg = "Anna's Archive 的 DDoS-Guard 验证失败"
		s.setState(model.SourceNeedsVerification, msg)
		return model.Errorf(model.CodeSourceVerification, "%s：%s", msg, s.d.Solver.Name()).WithAction(model.ActionVerify, "重新验证").Wrap(err)
	}
	if strings.Contains(strings.ToLower(sol.Title), "ddos-guard") {
		// The browser ended on DDoS-Guard's page: usually the manual captcha ("could not verify your
		// browser automatically"), which no automatic solver passes.
		const msg = "DDoS-Guard 要求人工验证，自动验证未通过"
		s.setState(model.SourceNeedsVerification, msg)
		return model.Errorf(model.CodeSourceVerification, "Anna's Archive：%s", msg).WithAction(model.ActionVerify, "重新验证").
			Wrap(fmt.Errorf("%w: %s ended on %q at %s", errChallenge, s.d.Solver.Name(), sol.Title, sol.URL))
	}
	if err := s.adopt(sol); err != nil {
		return fmt.Errorf("store clearance: %w", err)
	}
	s.solvedAt = time.Now()
	prof := ""
	if b, err := s.browser(); err == nil {
		prof = b.Profile
	}
	s.d.Log.Info("annas DDoS-Guard cleared", "host", u.Host, "took", time.Since(t0).Round(time.Millisecond),
		"cookies", s.jar.Names(), "profile", prof)
	return nil
}

// adopt stores the solver's cookies and rebuilds the client with its User-Agent and client hints.
func (s *Source) adopt(sol *solver.Solution) error {
	hdr := map[string]string{}
	for k, v := range sol.Headers {
		hdr[k] = v
	}
	if sol.UserAgent != "" {
		hdr["User-Agent"] = sol.UserAgent
	}
	if hdr["User-Agent"] == "" {
		return fmt.Errorf("solver returned no User-Agent")
	}
	b, err := httpx.NewBrowser(s.d.Config.ProxyURL(ID), hdr, s.jar, pageTimeout)
	if err != nil {
		return err
	}
	if err := s.jar.Merge(sol.Cookies); err != nil {
		return err
	}
	if err := s.saveHeaders(hdr); err != nil {
		return err
	}
	s.mu.Lock()
	s.br = b
	s.mu.Unlock()
	return nil
}

// get returns the body of a 2xx page (non-2xx → *httpx.StatusError).
func (s *Source) get(ctx context.Context, rawURL string) ([]byte, error) {
	p, err := s.fetch(ctx, rawURL, httpx.Navigate)
	if err != nil {
		return nil, err
	}
	if p.status < 200 || p.status >= 300 {
		return nil, &httpx.StatusError{URL: rawURL, Status: p.status, Snippet: httpx.Snippet(p.body)}
	}
	if isParked(p.body) {
		return nil, fmt.Errorf("mirror %s is a parked domain", rawURL)
	}
	return p.body, nil
}

// ---------- challenge state for Status ----------

func (s *Source) setState(state, msg string) {
	s.mu.Lock()
	changed := s.state != state || s.stateMsg != msg
	s.state, s.stateMsg = state, msg
	s.mu.Unlock()
	if changed && s.d.OnStatus != nil {
		s.d.OnStatus(s.Status(context.Background()))
	}
}

// noteResult clears a challenge state after a request that got through.
func (s *Source) noteResult(err error) {
	if err == nil {
		s.setState("", "")
	}
}

// verify is the explicit user action: solve the current mirror's challenge now.
func (s *Source) verify(ctx context.Context) error {
	if s.d.Solver == nil {
		s.setState(model.SourceNeedsSetup, needsSetupMsg)
		return model.Errorf(model.CodeUnavailable, needsSetupMsg).WithAction(model.ActionSettings, "打开设置")
	}
	target := s.mirrors.Current() + "/search?q=test"
	if err := s.solve(ctx, target, time.Now()); err != nil {
		return err
	}
	_, err := s.get(ctx, target)
	return err
}
