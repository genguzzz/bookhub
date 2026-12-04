package solver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Command runs a local program that opens the URL in a real browser and prints JSON on stdout:
//
//	{ "url": "...", "title": "...", "cookies": [{name,value,domain,path,expires,httpOnly,secure}],
//	  "headers": {"User-Agent": "...", "Sec-CH-UA": "...", ...}, "userAgent": "..." }
//
// This is the shape of the owner's shield-bypass `export --format json` (headers.User-Agent) and of
// FlareSolverr's solution (userAgent). Cmd is split on spaces (no shell); "{url}" is replaced by the
// URL, otherwise the URL is appended. The proxy is passed as HTTPS_PROXY/HTTP_PROXY in the environment.
type Command struct {
	Cmd string
}

func (c *Command) Name() string { return "本地验证命令" }

type cmdOutput struct {
	URL         string            `json:"url"`
	Title       string            `json:"title"`
	UserAgent   string            `json:"userAgent"`
	Headers     map[string]string `json:"headers"`
	Cookies     []browserCookie   `json:"cookies"`
	Fingerprint struct {
		Navigator struct {
			UserAgent string `json:"userAgent"`
		} `json:"navigator"`
	} `json:"fingerprint"`
}

func (c *Command) Solve(ctx context.Context, r Request) (*Solution, error) {
	timeout := r.Timeout
	if timeout == 0 {
		timeout = 90 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout+30*time.Second)
	defer cancel()
	args := strings.Fields(c.Cmd)
	if len(args) == 0 {
		return nil, ErrNotConfigured
	}
	replaced := false
	for i, a := range args {
		if strings.Contains(a, "{url}") {
			args[i] = strings.ReplaceAll(a, "{url}", r.URL)
			replaced = true
		}
	}
	if !replaced {
		args = append(args, r.URL)
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = os.Environ()
	if r.ProxyURL != "" {
		cmd.Env = append(cmd.Env, "HTTPS_PROXY="+r.ProxyURL, "HTTP_PROXY="+r.ProxyURL, "https_proxy="+r.ProxyURL, "http_proxy="+r.ProxyURL)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("solver command %s: %w: %s", args[0], err, lastLine(stderr.String()))
	}
	return parseCommandOutput(stdout.Bytes(), stderr.String())
}

func parseCommandOutput(raw []byte, stderr string) (*Solution, error) {
	i, j := bytes.IndexByte(raw, '{'), bytes.LastIndexByte(raw, '}')
	if i < 0 || j < i {
		return nil, fmt.Errorf("solver command printed no JSON: %s", lastLine(stderr))
	}
	var out cmdOutput
	if err := json.Unmarshal(raw[i:j+1], &out); err != nil {
		return nil, fmt.Errorf("solver command JSON: %w", err)
	}
	hdr := filterHeaders(out.Headers)
	ua := firstNonEmpty(hdr["User-Agent"], out.UserAgent, out.Fingerprint.Navigator.UserAgent)
	if ua == "" {
		return nil, fmt.Errorf("solver command returned no User-Agent")
	}
	hdr["User-Agent"] = ua
	return &Solution{URL: out.URL, Status: 200, Title: out.Title, UserAgent: ua, Headers: hdr,
		Cookies: convertCookies(out.Cookies)}, nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
