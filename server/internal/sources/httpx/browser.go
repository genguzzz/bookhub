package httpx

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/bogdanfinn/tls-client/profiles"

	"bookhub/internal/sources/cookiestore"
)

// chromeProfiles maps a Chrome major version to the tls-client profile with that fingerprint.
// ProfileFor picks the newest profile whose major is ≤ the User-Agent's major (Chrome's ClientHello
// and HTTP/2 settings change rarely between majors). This table is the only list of profiles.
var chromeProfiles = map[int]profiles.ClientProfile{
	117: profiles.Chrome_117,
	120: profiles.Chrome_120,
	124: profiles.Chrome_124,
	131: profiles.Chrome_131,
	133: profiles.Chrome_133,
	144: profiles.Chrome_144,
	146: profiles.Chrome_146,
}

var chromeMajorRE = regexp.MustCompile(`Chrome/(\d+)\.`)

// ProfileFor returns the profile for a Chrome User-Agent and its name ("chrome_146").
func ProfileFor(ua string) (profiles.ClientProfile, string, error) {
	m := chromeMajorRE.FindStringSubmatch(ua)
	if m == nil {
		return profiles.ClientProfile{}, "", fmt.Errorf("user agent is not Chrome: %q", ua)
	}
	major, _ := strconv.Atoi(m[1])
	var majors []int
	for k := range chromeProfiles {
		majors = append(majors, k)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(majors)))
	for _, k := range majors {
		if k <= major {
			return chromeProfiles[k], fmt.Sprintf("chrome_%d", k), nil
		}
	}
	return profiles.ClientProfile{}, "", fmt.Errorf("no TLS profile for Chrome %d", major)
}

// Browser is a Chrome-fingerprinted client bound to one cookie jar and one header set (taken from the
// browser that solved the site's challenge: same User-Agent and client hints). It never follows
// redirects; callers handle them, because challenge redirects carry meaning.
type Browser struct {
	c       tls_client.HttpClient
	jar     *cookiestore.Jar
	headers map[string]string // canonical names: User-Agent, Accept-Language, Sec-CH-UA, …
	Profile string
}

// browserHeaderOrder is Chrome's request header order for navigations.
var browserHeaderOrder = []string{
	"cache-control", "sec-ch-ua", "sec-ch-ua-mobile", "sec-ch-ua-platform", "upgrade-insecure-requests",
	"user-agent", "accept", "x-requested-with", "content-type", "origin", "sec-fetch-site", "sec-fetch-mode",
	"sec-fetch-user", "sec-fetch-dest", "referer", "accept-encoding", "accept-language", "cookie", "priority",
}

// NewBrowser builds the client. headers must contain User-Agent (Chrome); proxyURL "" = direct.
func NewBrowser(proxyURL string, headers map[string]string, jar *cookiestore.Jar, timeout time.Duration) (*Browser, error) {
	ua := headers["User-Agent"]
	prof, name, err := ProfileFor(ua)
	if err != nil {
		return nil, err
	}
	opts := []tls_client.HttpClientOption{
		tls_client.WithClientProfile(prof),
		tls_client.WithNotFollowRedirects(),
		tls_client.WithTimeoutSeconds(int(timeout / time.Second)),
		tls_client.WithDisableHttp3(),
	}
	if proxyURL != "" {
		opts = append(opts, tls_client.WithProxyUrl(proxyURL))
	}
	c, err := tls_client.NewHttpClient(tls_client.NewNoopLogger(), opts...)
	if err != nil {
		return nil, err
	}
	// tls-client keeps its own jar; we manage cookies explicitly through cookiestore.
	c.SetCookieJar(noJar{})
	h := map[string]string{}
	for k, v := range headers {
		h[http.CanonicalHeaderKey(k)] = v
	}
	if h["Sec-Ch-Ua"] == "" {
		m := chromeMajorRE.FindStringSubmatch(ua)
		h["Sec-Ch-Ua"] = fmt.Sprintf(`"Chromium";v="%s", "Google Chrome";v="%s", "Not)A;Brand";v="24"`, m[1], m[1])
		h["Sec-Ch-Ua-Mobile"] = "?0"
		if strings.Contains(ua, "Windows") {
			h["Sec-Ch-Ua-Platform"] = `"Windows"`
		} else if strings.Contains(ua, "Mac OS") {
			h["Sec-Ch-Ua-Platform"] = `"macOS"`
		} else {
			h["Sec-Ch-Ua-Platform"] = `"Linux"`
		}
	}
	if h["Accept-Language"] == "" {
		h["Accept-Language"] = "zh-CN,zh;q=0.9,en;q=0.8"
	}
	return &Browser{c: c, jar: jar, headers: h, Profile: name}, nil
}

type noJar struct{}

func (noJar) SetCookies(*url.URL, []*fhttp.Cookie) {}
func (noJar) Cookies(*url.URL) []*fhttp.Cookie     { return nil }

// UserAgent returns the User-Agent the client sends.
func (b *Browser) UserAgent() string { return b.headers["User-Agent"] }

// Response is a browser response with a net/http header type. Body is decompressed.
type Response struct {
	Status int
	Header http.Header
	URL    *url.URL
	Body   io.ReadCloser
}

// Mode selects the Sec-Fetch-* / Accept headers.
type Mode int

const (
	Navigate Mode = iota // top-level page load
	XHR                  // same-origin fetch / XMLHttpRequest
)

// Do sends one request. Set-Cookie headers are merged into the jar before returning.
func (b *Browser) Do(ctx context.Context, method, rawURL string, body io.Reader, mode Mode, extra map[string]string) (*Response, error) {
	req, err := fhttp.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, err
	}
	u := req.URL
	h := fhttp.Header{}
	for k, v := range b.headers {
		h.Set(k, v)
	}
	h.Set("Accept-Encoding", "gzip, deflate, br, zstd")
	h.Set("Sec-Fetch-Site", "same-origin")
	switch mode {
	case Navigate:
		if h.Get("Accept") == "" {
			h.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7")
		}
		h.Set("Upgrade-Insecure-Requests", "1")
		h.Set("Sec-Fetch-Mode", "navigate")
		h.Set("Sec-Fetch-User", "?1")
		h.Set("Sec-Fetch-Dest", "document")
		h.Set("Priority", "u=0, i")
	case XHR:
		h.Set("Accept", "application/json, text/javascript, */*; q=0.01")
		h.Set("X-Requested-With", "XMLHttpRequest")
		h.Set("Sec-Fetch-Mode", "cors")
		h.Set("Sec-Fetch-Dest", "empty")
		h.Set("Origin", u.Scheme+"://"+u.Host)
		h.Set("Priority", "u=1, i")
	}
	for k, v := range extra {
		h.Set(k, v)
	}
	if ck := b.jar.Header(u); ck != "" {
		h.Set("Cookie", ck)
	}
	h[fhttp.HeaderOrderKey] = browserHeaderOrder
	req.Header = h
	resp, err := b.c.Do(req)
	if err != nil {
		return nil, err
	}
	if err := b.jar.Update(u, resp.Header.Values("Set-Cookie")); err != nil {
		resp.Body.Close()
		return nil, fmt.Errorf("save cookies: %w", err)
	}
	rb := resp.Body
	if ce := resp.Header.Get("Content-Encoding"); ce != "" && ce != "identity" && !resp.Uncompressed {
		rb = fhttp.DecompressBodyByType(resp.Body, ce)
	}
	return &Response{Status: resp.StatusCode, Header: http.Header(resp.Header), URL: u, Body: rb}, nil
}
