// Package solver clears browser challenges (Z-Library's DiamWall, Cloudflare) for sources that need a
// real browser once and can then reuse its cookies + User-Agent from a fingerprinted Go client.
//
// One implementation is chosen by configuration (never an automatic fallback between them):
//   - FlareSolverr: FLARESOLVERR_URL (production; persistent session per source).
//   - Command: BOOKHUB_SOLVER_COMMAND (local development, e.g. the owner's shield-bypass CLI).
//
// The solver must leave through the same egress IP as the source's Go client, because the clearance
// is bound to IP + User-Agent + TLS fingerprint.
package solver

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"bookhub/internal/config"
	"bookhub/internal/sources/cookiestore"
)

// Request asks the solver to load URL in a real browser and wait until the challenge is gone.
type Request struct {
	URL      string
	ProxyURL string // "" = solver's own network
	Session  string // persistent browser session name (FlareSolverr), e.g. "bookhub-zlib"
	Timeout  time.Duration
}

// Solution is what the browser ended with. Cookies are secrets; never log their values.
type Solution struct {
	URL       string
	Status    int
	Title     string
	UserAgent string
	Headers   map[string]string // User-Agent, client hints and Accept-Language of the browser
	Cookies   []cookiestore.Cookie
}

type Solver interface {
	Name() string
	Solve(ctx context.Context, r Request) (*Solution, error)
}

// ErrNotConfigured: neither FLARESOLVERR_URL nor BOOKHUB_SOLVER_COMMAND is set.
var ErrNotConfigured = errors.New("no challenge solver configured (FLARESOLVERR_URL or BOOKHUB_SOLVER_COMMAND)")

// FromConfig returns the configured solver. BOOKHUB_SOLVER_COMMAND wins when both are set
// (it is a deliberate local-development override).
func FromConfig(cfg *config.Config) (Solver, error) {
	switch {
	case cfg.SolverCommand != "":
		return &Command{Cmd: cfg.SolverCommand}, nil
	case cfg.FlareSolverrURL != "":
		return NewFlareSolverr(cfg.FlareSolverrURL), nil
	default:
		return nil, ErrNotConfigured
	}
}

// keepHeaders are the request headers worth copying from the solving browser.
var keepHeaders = map[string]string{
	"user-agent":         "User-Agent",
	"accept-language":    "Accept-Language",
	"sec-ch-ua":          "Sec-Ch-Ua",
	"sec-ch-ua-mobile":   "Sec-Ch-Ua-Mobile",
	"sec-ch-ua-platform": "Sec-Ch-Ua-Platform",
}

func filterHeaders(in map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range in {
		if canon, ok := keepHeaders[strings.ToLower(k)]; ok && v != "" {
			out[canon] = v
		}
	}
	return out
}

// browserCookie is the cookie shape of Playwright/Puppeteer (FlareSolverr and shield-bypass both use it).
type browserCookie struct {
	Name     string  `json:"name"`
	Value    string  `json:"value"`
	Domain   string  `json:"domain"`
	Path     string  `json:"path"`
	Expires  float64 `json:"expires"` // unix seconds, -1 / 0 = session
	HTTPOnly bool    `json:"httpOnly"`
	Secure   bool    `json:"secure"`
}

func convertCookies(in []browserCookie) []cookiestore.Cookie {
	out := make([]cookiestore.Cookie, 0, len(in))
	for _, c := range in {
		cc := cookiestore.Cookie{Name: c.Name, Value: c.Value, Domain: strings.ToLower(c.Domain), Path: c.Path,
			Secure: c.Secure, HTTPOnly: c.HTTPOnly}
		if c.Expires > 0 {
			sec, frac := math.Modf(c.Expires)
			cc.Expires = time.Unix(int64(sec), int64(frac*1e9))
		}
		out = append(out, cc)
	}
	return out
}

func titleOf(html string) string {
	l := strings.ToLower(html)
	i := strings.Index(l, "<title")
	if i < 0 {
		return ""
	}
	j := strings.Index(l[i:], ">")
	if j < 0 {
		return ""
	}
	start := i + j + 1
	k := strings.Index(l[start:], "</title>")
	if k < 0 {
		return ""
	}
	return strings.TrimSpace(html[start : start+k])
}
