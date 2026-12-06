// Package zlib is the Z-Library source, using the site's JSON "eapi" (the same API the official apps use).
//
// Z-Library sits behind DiamWall, which rejects non-browser TLS/HTTP2 fingerprints (Go net/http and curl
// get HTTP 517). A Chrome fingerprint (bogdanfinn/tls-client, profile matching our User-Agent) passes
// without any browser: the first request gets a 307 to the same URL with a __diamwall cookie, which is
// followed once with the cookie. Flow (docs/SOURCES.md "zlib"):
//
//	POST /eapi/user/login        form email,password → user.id + user.remix_userkey (cookies remix_userid/remix_userkey)
//	POST /eapi/book/search       form message,page,limit,extensions[],languages[] → books[]
//	GET  /eapi/book/{id}/{hash}  → book (detail)
//	GET  /eapi/book/{id}/{hash}/file → file.downloadLink (CDN, fetched with a plain proxy-aware client)
//	GET  /eapi/user/profile      → downloads_today / downloads_limit (status)
//
// Credentials (ZLIB_EMAIL/ZLIB_PASSWORD from ZLIB_ENV_FILE, more accounts from ZLIB_POOL_FILE) are read at
// login time, never stored or logged. Downloads rotate over the accounts' daily quotas (pool.go).
// A challenge page (513/517/DiamWall) is reported as source_needs_verification with no retry loop.
package zlib

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"bookhub/internal/config"
	"bookhub/internal/model"
	"bookhub/internal/sources/cookiestore"
	"bookhub/internal/sources/httpx"
	"bookhub/internal/sources/solver"
	"bookhub/internal/sources/srcutil"
)

const (
	ID   = "zlib"
	name = "Z-Library"

	userIDCookie  = "remix_userid"
	userKeyCookie = "remix_userkey"
	backendCookie = "bsrv"

	// userAgent must match a profile in httpx.chromeProfiles (Chrome 146 → chrome_146).
	userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/146.0.0.0 Safari/537.36"
	pageSize  = 25
)

// defaultMirrors: the main domain first; zh. is a fallback (it serves the same eapi; the "Popular in Chinese" list is asked there).
var defaultMirrors = []string{"https://z-library.sk", "https://zh.z-library.sk"}

// Deps is what the registry hands the source.
type Deps struct {
	Config   *config.Config
	Store    model.SourceStore
	Dir      string // data/sources/zlib (cookies.json for ZLIB_ENV_FILE's account, accounts/<key>.json for the pool; 0600)
	OnStatus func(model.SourceStatus)
	Log      *slog.Logger
	// Solver is an optional hook kept for registry compatibility. The EAPI path never calls it:
	// the Chrome TLS fingerprint passes DiamWall without a browser (docs/SOURCES.md "zlib").
	Solver solver.Solver
}

type Source struct {
	d        Deps
	settings *srcutil.Settings
	mirrors  *srcutil.Mirrors
	cdn      *http.Client

	mu      sync.Mutex
	lastErr string

	accMu sync.Mutex
	accs  map[string]*account // by accountKey; see pool.go
	anon  *account            // in-memory session for the mirror check when no account is configured

	// pacing (docs/SOURCES.md "zlib": every call leaves from the server, one IP and one account)
	paceMu   sync.Mutex
	lastCall time.Time
	cool     map[string]*hostCool // per mirror host: Z-Library throttles one mirror while another still answers

	lists   *srcutil.Memo[*model.SourcePage]   // explore sections, 30 min
	details *srcutil.Memo[*model.SourceDetail] // book details, 6 h
	results *srcutil.Memo[*model.SourcePage]   // searches, 10 min
}

const (
	// callGap: Z-Library answers bursts with HTTP 429 (several lists and details at once from the Discover page)
	callGap = 1200 * time.Millisecond
	// coolDown: after a 429 no call goes to that mirror host for this long (or the site's Retry-After) and calls
	// go to the next mirror; another 429 from it right after doubles the pause, up to coolMax (a mirror that stays
	// blocked is not probed every minute). 429s from calls already in flight during a pause count once.
	coolDown = 60 * time.Second
	coolMax  = 30 * time.Minute
)

type hostCool struct {
	until   time.Time
	strikes int
}

type profile struct {
	Today int
	Limit int
	At    time.Time
}

func New(d Deps) (*Source, error) {
	st := srcutil.LoadSettings(context.Background(), d.Store, ID)
	s := &Source{d: d, settings: st,
		lists: srcutil.NewMemo[*model.SourcePage](30*time.Minute, 64), details: srcutil.NewMemo[*model.SourceDetail](6*time.Hour, 500),
		results: srcutil.NewMemo[*model.SourcePage](10*time.Minute, 200),
		mirrors: srcutil.NewMirrors(d.Config.ZlibMirrors, defaultMirrors, st),
		cdn:     httpx.Plain(d.Config, ID, 0)}
	anon, err := s.openAccount("anon", "")
	if err != nil {
		return nil, err
	}
	anon.label, anon.masked = "未登录", "-"
	s.anon = anon
	// open the configured accounts' jars now (drops bsrv at start); a config error shows in Status
	if _, err := s.accounts(); err != nil {
		d.Log.Info("zlib accounts not configured", "err", err)
	}
	return s, nil
}

func (s *Source) Info() model.SourceInfo {
	hosts := []string{}
	for _, m := range s.mirrors.List() {
		hosts = append(hosts, strings.TrimPrefix(m, "https://"))
	}
	return model.SourceInfo{
		ID: ID, Name: name, Kind: model.KindEbook, Version: "1", Hosts: hosts,
		Caps: model.SourceCaps{Search: true, Login: true, Download: true},
		Filters: []model.SourceFilter{
			{Key: "extensions", Label: "格式", Type: "multi", Options: opts("epub", "EPUB", "pdf", "PDF", "mobi", "MOBI", "azw3", "AZW3", "fb2", "FB2", "txt", "TXT")},
			{Key: "languages", Label: "语言", Type: "multi", Options: opts("chinese", "中文", "english", "英文", "japanese", "日文")},
			{Key: "yearFrom", Label: "起始年份", Type: "number"},
			{Key: "yearTo", Label: "截止年份", Type: "number"},
		},
	}
}

func opts(kv ...string) []model.Option {
	out := make([]model.Option, 0, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		out = append(out, model.Option{Value: kv[i], Label: kv[i+1]})
	}
	return out
}

func (s *Source) base() string { return s.mirrors.Current() }

// cookieDomain is ".z-library.sk" for "https://zh.z-library.sk".
func (s *Source) cookieDomain() string {
	h := hostOf(s.base())
	if parts := strings.Split(h, "."); len(parts) > 2 {
		h = strings.Join(parts[len(parts)-2:], ".")
	}
	return "." + h
}

func hostOf(base string) string {
	u, err := url.Parse(base)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// ---------- status, settings, actions ----------

func (s *Source) Status(ctx context.Context) model.SourceStatus {
	s.mu.Lock()
	lastErr := s.lastErr
	s.mu.Unlock()
	details := s.mirrors.Details()
	accs, credErr := s.accounts()
	now := time.Now()
	loggedIn := false
	for _, a := range accs {
		loggedIn = loggedIn || a.loggedIn()
	}
	switch {
	case len(accs) == 1:
		a := accs[0]
		if key, ok := a.jar.Get(userKeyCookie); ok {
			v := "已登录"
			if !key.Expires.IsZero() {
				v += "（有效至 " + key.Expires.Local().Format("2006-01-02") + "）"
			}
			details = append(details, model.LabelValue{Label: "登录状态", Value: v})
		} else {
			details = append(details, model.LabelValue{Label: "登录状态", Value: "未登录"})
		}
		if p, _ := a.snapshot(); p != nil && p.Limit > 0 && now.Sub(p.At) < 24*time.Hour {
			details = append(details, model.LabelValue{Label: "今日下载", Value: fmt.Sprintf("%d/%d", p.Today, p.Limit)})
		}
	case len(accs) > 1:
		details = append(details, model.LabelValue{Label: "账号池", Value: poolSummary(accs, now)})
		for _, a := range accs {
			details = append(details, model.LabelValue{Label: a.label, Value: accountLine(a, now)})
		}
	}
	var st model.SourceStatus
	switch {
	case credErr != nil:
		st = srcutil.Status(model.SourceNeedsSetup, "未配置 Z-Library 账号（ZLIB_ENV_FILE / ZLIB_POOL_FILE）", details, srcutil.ActCheck)
	case lastErr != "":
		st = srcutil.Status(model.SourceError, lastErr, details, srcutil.ActCheck, srcutil.ActLogin)
	case !loggedIn:
		// credentials are configured and the first use logs in: nothing for the user to do, so the state is ok
		st = srcutil.Status(model.SourceOK, "还未登录，第一次使用时自动登录", details, srcutil.ActLogin, srcutil.ActCheck)
	default:
		// "Log in" stays offered while a pool account is logged out (it logs in every account)
		acts := []model.SourceAction{srcutil.ActCheck}
		for _, a := range accs {
			if !a.loggedIn() {
				acts = append(acts, srcutil.ActLogin)
				break
			}
		}
		st = srcutil.Status(model.SourceOK, "", details, append(acts, srcutil.ActLogout)...)
	}
	st.CheckedAt = s.mirrors.CheckedAt()
	return st
}

func (s *Source) Settings() []model.SourceSetting {
	state := "未设置"
	if cs, err := s.creds(); err == nil {
		state = "已设置"
		if len(cs) > 1 {
			state = fmt.Sprintf("已设置（%d 个账号）", len(cs))
		}
	}
	return []model.SourceSetting{
		s.mirrors.Setting(),
		{Key: "account", Label: "账号", Type: "text", Value: &state, Help: "账号从服务器的 ZLIB_ENV_FILE / ZLIB_POOL_FILE 读取，不保存在书库里；有多个账号时下载轮流使用各账号的每日额度"},
	}
}

func (s *Source) ApplySettings(values map[string]*string) error {
	for k := range values {
		if k != "mirror" {
			return model.Errorf(model.CodeBadRequest, "不能修改设置：%s", k)
		}
	}
	if err := s.settings.Apply(context.Background(), values); err != nil {
		return err
	}
	s.publish()
	return nil
}

func (s *Source) publish() {
	if s.d.OnStatus != nil {
		s.d.OnStatus(s.Status(context.Background()))
	}
}

func (s *Source) RunAction(ctx context.Context, action string) (model.SourceStatus, error) {
	var err error
	switch action {
	case "login": // every account of the pool; the first failure is reported after the others were tried
		var accs []*account
		if accs, err = s.accounts(); err != nil {
			err = model.Errorf(model.CodeSourceLogin, "未配置 Z-Library 账号（ZLIB_ENV_FILE / ZLIB_POOL_FILE）").WithAction(model.ActionSettings, "打开设置").Wrap(err)
			break
		}
		for _, a := range accs {
			e := s.login(ctx, a)
			if e == nil {
				e = s.refreshProfile(ctx, a)
			}
			if e != nil && err == nil {
				err = e
			}
		}
	case "logout":
		accs, _ := s.accounts()
		for _, a := range accs {
			if e := a.jar.Delete(userIDCookie, userKeyCookie); e != nil && err == nil {
				err = e
			}
			a.mu.Lock()
			a.prof, a.spent = nil, time.Time{}
			a.mu.Unlock()
		}
	case "check", "verify": // verify = the action attached to challenge errors; a check is the honest re-test
		// Probe every mirror through the Chrome-fingerprinted client: a JSON answer from the eapi
		// means DiamWall let us through.
		probe := s.anon
		accs, _ := s.accounts()
		if len(accs) > 0 {
			probe = accs[0]
		}
		err = s.mirrors.Check(ctx, func(ctx context.Context, base string) error {
			var out struct {
				Success int `json:"success"`
			}
			return s.call(ctx, probe, base, http.MethodGet, "/eapi/info/languages", nil, &out)
		})
		if err == nil {
			s.setErr("")
			for _, a := range accs {
				if a.loggedIn() {
					if e := s.refreshProfile(ctx, a); e != nil && err == nil {
						err = e
					}
				}
			}
		}
	default:
		return model.SourceStatus{}, srcutil.UnknownAction(action)
	}
	s.publish()
	if err != nil {
		return model.SourceStatus{}, s.fail("action "+action, err)
	}
	return s.Status(ctx), nil
}

func (s *Source) setErr(msg string) {
	s.mu.Lock()
	s.lastErr = msg
	s.mu.Unlock()
}

// fail logs the technical cause and returns the user error.
func (s *Source) fail(op string, err error) error {
	ue := httpx.NetError(name, err)
	s.d.Log.Warn("zlib failed", "op", op, "code", ue.Code, "err", err)
	return ue
}

// ---------- transport ----------

// client is the account's Chrome-fingerprinted client (bound to its cookie jar).
func (s *Source) client(a *account) (*httpx.Browser, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.browser != nil {
		return a.browser, nil
	}
	b, err := httpx.NewBrowser(s.d.Config.ProxyURL(ID), map[string]string{"User-Agent": userAgent}, a.jar, 60*time.Second)
	if err != nil {
		return nil, err
	}
	a.browser = b
	return b, nil
}

var challengeRE = regexp.MustCompile(`DiamWall|Verifying your browser|Just a moment|cf-challenge`)

// isChallenge follows ebook-client's looksLikeChallenge.
func isChallenge(status int, body []byte) bool {
	if status == 513 || status == 517 {
		return true
	}
	head := body
	if len(head) > 2000 {
		head = head[:2000]
	}
	return challengeRE.Match(head)
}

// call performs one eapi request against base and decodes the JSON answer into out. DiamWall's 307
// cookie bootstrap (Location = same URL) is followed once.
// pace waits for this call's turn (callGap after the previous one).
func (s *Source) pace(ctx context.Context) error {
	s.paceMu.Lock()
	defer s.paceMu.Unlock()
	if wait := callGap - time.Since(s.lastCall); wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s.lastCall = time.Now()
	return nil
}

func rateLimited(left time.Duration) error {
	secs := int(left.Seconds() + 0.999)
	if secs > 120 {
		return model.Errorf(model.CodeRateLimited, "Z-Library 暂时限制了访问，请 %d 分钟后再试", (secs+59)/60).WithAction(model.ActionRetry, "重试")
	}
	return model.Errorf(model.CodeRateLimited, "Z-Library 请求太频繁，请 %d 秒后再试", secs).WithAction(model.ActionRetry, "重试")
}

// call sends one eapi request with account a's session. A 429 pauses that mirror host (coolFor) and the request goes to the next mirror
// of the list that is not paused; only when every candidate is paused does it fail with rate_limited. A base
// outside the mirror list, or callVia without fallback (a section whose content depends on the host), stays put.
func (s *Source) call(ctx context.Context, a *account, base, method, path string, form url.Values, out any) error {
	return s.callVia(ctx, a, base, true, method, path, form, out)
}

func (s *Source) callVia(ctx context.Context, a *account, base string, fallback bool, method, path string, form url.Values, out any) error {
	cands := []string{base}
	mirrors := s.mirrors.List()
	if fallback && slices.Contains(mirrors, base) {
		for _, m := range mirrors {
			if m != base {
				cands = append(cands, m)
			}
		}
	}
	var wait time.Duration
	for _, c := range cands {
		if left := s.cooling(c); left > 0 {
			if wait == 0 || left < wait {
				wait = left
			}
			continue
		}
		err := s.callOnce(ctx, a, c, method, path, form, out)
		var lim *limitedError
		if !errors.As(err, &lim) {
			return err
		}
		if wait == 0 || lim.left < wait {
			wait = lim.left
		}
	}
	return rateLimited(wait)
}

// limitedError is callOnce's answer to a 429; call turns it into a fallback or rate_limited.
type limitedError struct{ left time.Duration }

func (e *limitedError) Error() string { return fmt.Sprintf("rate limited for %v", e.left) }

// cooling is how long the mirror host of base stays paused (0 = usable).
func (s *Source) cooling(base string) time.Duration {
	s.paceMu.Lock()
	defer s.paceMu.Unlock()
	if c := s.cool[hostOf(base)]; c != nil {
		return max(0, time.Until(c.until))
	}
	return 0
}

// coolFor pauses base's host after a 429 and returns how long. A 429 that lands while the host is already
// paused (another call was in flight) keeps the pause instead of doubling it again.
func (s *Source) coolFor(base string, retryAfter string) (time.Duration, bool) {
	s.paceMu.Lock()
	defer s.paceMu.Unlock()
	if s.cool == nil {
		s.cool = map[string]*hostCool{}
	}
	h := hostOf(base)
	c := s.cool[h]
	if c == nil {
		c = &hostCool{}
		s.cool[h] = c
	}
	if left := time.Until(c.until); left > 0 {
		return left, false
	}
	c.strikes++
	d := min(coolMax, coolDown<<min(c.strikes-1, 6))
	if ra, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil && ra > 0 {
		d = max(d, time.Duration(ra)*time.Second)
	}
	c.until = time.Now().Add(d)
	return d, true
}

// dropBackend forgets the backend pin (bsrv) so the next request is balanced anew; false if there was none.
func (s *Source) dropBackend(a *account, base string) bool {
	if _, ok := a.jar.Get(backendCookie); !ok {
		return false
	}
	if err := a.jar.Delete(backendCookie); err != nil {
		s.d.Log.Warn("zlib: cannot drop backend cookie", "err", err)
		return false
	}
	s.d.Log.Info("zlib 429: dropped backend cookie, retrying", "host", hostOf(base))
	return true
}

func (s *Source) hostOK(base string) {
	s.paceMu.Lock()
	defer s.paceMu.Unlock()
	delete(s.cool, hostOf(base))
}

func (s *Source) callOnce(ctx context.Context, a *account, base, method, path string, form url.Values, out any) error {
	if err := s.pace(ctx); err != nil {
		return err
	}
	b, err := s.client(a)
	if err != nil {
		return err
	}
	full := base + path
	send := func() (*httpx.Response, []byte, error) {
		var body io.Reader
		extra := map[string]string{"Accept": "application/json, text/javascript, */*; q=0.01"}
		if form != nil {
			body = strings.NewReader(form.Encode())
			extra["Content-Type"] = "application/x-www-form-urlencoded"
		}
		if id, ok := a.jar.Get(userIDCookie); ok {
			if key, ok := a.jar.Get(userKeyCookie); ok {
				extra["remix-userid"], extra["remix-userkey"] = id.Value, key.Value
			}
		}
		resp, err := b.Do(ctx, method, full, body, httpx.XHR, extra)
		if err != nil {
			return nil, nil, err
		}
		defer resp.Body.Close()
		data, err := httpx.ReadAll(resp.Body, httpx.MaxPage)
		return resp, data, err
	}
	resp, data, err := send()
	if err != nil {
		return err
	}
	if resp.Status == http.StatusTemporaryRedirect && sameURL(resp.Header.Get("Location"), full) {
		if resp, data, err = send(); err != nil {
			return err
		}
	}
	if resp.Status == http.StatusTooManyRequests && s.dropBackend(a, base) {
		// a fresh session lands on another backend: the 429 may come from the one bsrv pinned
		if resp, data, err = send(); err != nil {
			return err
		}
		if resp.Status == http.StatusTemporaryRedirect && sameURL(resp.Header.Get("Location"), full) {
			if resp, data, err = send(); err != nil {
				return err
			}
		}
	}
	if resp.Status == http.StatusTooManyRequests {
		left, fresh := s.coolFor(base, resp.Header.Get("Retry-After"))
		if fresh {
			s.d.Log.Warn("zlib mirror rate limited, pausing it", "host", hostOf(base), "path", path, "for", left)
		}
		return &limitedError{left: left}
	}
	if isChallenge(resp.Status, data) || resp.Status == http.StatusTemporaryRedirect {
		s.setErr("Z-Library 防护拦截了请求")
		return model.Errorf(model.CodeSourceVerification, "Z-Library 防护拦截了请求（HTTP %d），可在来源页“检测连接”或换镜像", resp.Status).
			WithAction(model.ActionVerify, "检测连接").Wrap(fmt.Errorf("challenge: HTTP %d %s", resp.Status, httpx.Snippet(data)))
	}
	s.hostOK(base)
	// The eapi answers application errors as HTTP 400 with {"success":0,"error":"…"}; decode those too.
	isJSON := strings.Contains(resp.Header.Get("Content-Type"), "json") || len(data) > 0 && data[0] == '{'
	if resp.Status != http.StatusOK && !(resp.Status == http.StatusBadRequest && isJSON) {
		return &httpx.StatusError{URL: path, Status: resp.Status, Snippet: httpx.Snippet(data)}
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("zlib %s: bad JSON: %w (%s)", path, err, httpx.Snippet(data))
	}
	return nil
}

func sameURL(loc, full string) bool {
	if loc == "" {
		return false
	}
	lu, err1 := url.Parse(loc)
	fu, err2 := url.Parse(full)
	if err1 != nil || err2 != nil {
		return false
	}
	lu = fu.ResolveReference(lu)
	return lu.Path == fu.Path && lu.Host == fu.Host
}

// apiError is the {success:0, error:"..."} shape.
type apiResult struct {
	Success int             `json:"success"`
	Error   json.RawMessage `json:"error"`
	Errors  json.RawMessage `json:"errors"`
}

func (r apiResult) message() string {
	for _, raw := range []json.RawMessage{r.Error, r.Errors} {
		if len(raw) == 0 || string(raw) == "null" || string(raw) == "[]" || string(raw) == `""` {
			continue
		}
		var str string
		if json.Unmarshal(raw, &str) == nil {
			return str
		}
		var list []any
		if json.Unmarshal(raw, &list) == nil && len(list) > 0 {
			if m, ok := list[0].(map[string]any); ok {
				if msg, ok := m["message"].(string); ok {
					return msg
				}
			}
			return fmt.Sprint(list[0])
		}
		return strings.Trim(string(raw), `"{}[]`)
	}
	return ""
}

// ---------- login / profile ----------

var loginMu sync.Mutex

func (s *Source) login(ctx context.Context, a *account) error {
	loginMu.Lock()
	defer loginMu.Unlock()
	password, err := s.password(a)
	if err != nil {
		return model.Errorf(model.CodeSourceLogin, "未配置 Z-Library 账号（ZLIB_ENV_FILE / ZLIB_POOL_FILE）").WithAction(model.ActionSettings, "打开设置").Wrap(err)
	}
	var out struct {
		apiResult
		User struct {
			ID             json.Number `json:"id"`
			RemixUserkey   string      `json:"remix_userkey"`
			DownloadsToday int         `json:"downloads_today"`
			DownloadsLimit int         `json:"downloads_limit"`
		} `json:"user"`
	}
	if err := s.call(ctx, a, s.base(), http.MethodPost, "/eapi/user/login", url.Values{"email": {s.email(a)}, "password": {password}}, &out); err != nil {
		return err
	}
	if out.Success != 1 || out.User.ID == "" || out.User.RemixUserkey == "" {
		msg := out.message()
		if msg == "" {
			msg = "没有返回会话"
		}
		s.setErr("Z-Library 登录失败（" + a.label + "）")
		s.d.Log.Warn("zlib login refused", "account", a.label, "user", a.masked, "msg", msg)
		return model.Errorf(model.CodeSourceLogin, "Z-Library 登录失败（%s）：%s", a.label, msg).WithAction(model.ActionLogin, "重新登录")
	}
	exp := time.Now().Add(42 * 24 * time.Hour)
	dom := s.cookieDomain()
	if err := a.jar.Merge([]cookiestore.Cookie{
		{Name: userIDCookie, Value: out.User.ID.String(), Domain: dom, Path: "/", Expires: exp, Secure: true},
		{Name: userKeyCookie, Value: out.User.RemixUserkey, Domain: dom, Path: "/", Expires: exp, Secure: true},
	}); err != nil {
		return err
	}
	a.setProfile(profile{Today: out.User.DownloadsToday, Limit: out.User.DownloadsLimit, At: time.Now()})
	s.setErr("")
	s.d.Log.Info("zlib logged in", "account", a.label, "user", a.masked, "mirror", s.base(),
		"quota", fmt.Sprintf("%d/%d", out.User.DownloadsToday, out.User.DownloadsLimit))
	return nil
}

// ensureLogin logs a in when it has no session cookie (an explicit, logged precondition of every call).
func (s *Source) ensureLogin(ctx context.Context, a *account) error {
	if a.loggedIn() {
		return nil
	}
	s.d.Log.Info("zlib logging in", "account", a.label, "reason", "no session")
	err := s.login(ctx, a)
	s.publish()
	return err
}

// main is the session for search, details and lists: the first account of the pool that is logged in or can
// log in now. An account whose login fails is passed over; other failures (network, rate limit) stop.
func (s *Source) main(ctx context.Context) (*account, error) {
	accs, err := s.accounts()
	if err != nil {
		return nil, model.Errorf(model.CodeSourceLogin, "未配置 Z-Library 账号（ZLIB_ENV_FILE / ZLIB_POOL_FILE）").WithAction(model.ActionSettings, "打开设置").Wrap(err)
	}
	var first error
	for _, a := range accs {
		err := s.ensureLogin(ctx, a)
		if err == nil {
			return a, nil
		}
		if codeOf(err) != model.CodeSourceLogin {
			return nil, err
		}
		if first == nil {
			first = err
		}
	}
	return nil, first
}

func codeOf(err error) string {
	var ue *model.UserError
	if errors.As(err, &ue) {
		return ue.Code
	}
	return ""
}

func (s *Source) refreshProfile(ctx context.Context, a *account) error {
	var out struct {
		apiResult
		User struct {
			DownloadsToday int `json:"downloads_today"`
			DownloadsLimit int `json:"downloads_limit"`
		} `json:"user"`
	}
	if err := s.call(ctx, a, s.base(), http.MethodGet, "/eapi/user/profile", nil, &out); err != nil {
		return err
	}
	if out.Success != 1 {
		return s.loggedOut(a, out.message())
	}
	a.setProfile(profile{Today: out.User.DownloadsToday, Limit: out.User.DownloadsLimit, At: time.Now()})
	return nil
}

// loggedOut drops a's session after the API reported it invalid.
func (s *Source) loggedOut(a *account, msg string) error {
	_ = a.jar.Delete(userIDCookie, userKeyCookie)
	s.d.Log.Warn("zlib session invalid, dropped", "account", a.label, "msg", msg)
	s.publish()
	return model.Errorf(model.CodeSourceLogin, "Z-Library 登录已失效（%s）", a.label).WithAction(model.ActionLogin, "重新登录").Wrap(errors.New(msg))
}

// ---------- search / detail / fetch ----------

// book is the eapi book record.
type book struct {
	ID             json.Number `json:"id"`
	Hash           string      `json:"hash"`
	Title          string      `json:"title"`
	Author         string      `json:"author"`
	Year           json.Number `json:"year"`
	Language       string      `json:"language"`
	Publisher      string      `json:"publisher"`
	Extension      string      `json:"extension"`
	Filesize       json.Number `json:"filesize"`
	FilesizeString string      `json:"filesizeString"`
	Cover          string      `json:"cover"`
	Description    string      `json:"description"`
	Identifier     string      `json:"identifier"` // ISBNs, comma separated
	Pages          json.Number `json:"pages"`
	Series         string      `json:"series"`
	Edition        string      `json:"edition"`
	Href           string      `json:"href"`
	MD5            string      `json:"md5"`
}

type searchResp struct {
	apiResult
	Books      []book `json:"books"`
	Pagination struct {
		TotalItems int `json:"total_items"`
		TotalPages int `json:"total_pages"`
	} `json:"pagination"`
}

type bookResp struct {
	apiResult
	Book book `json:"book"`
}

type fileResp struct {
	apiResult
	File struct {
		DownloadLink string `json:"downloadLink"`
		Description  string `json:"description"`
		Author       string `json:"author"`
		Extension    string `json:"extension"`
	} `json:"file"`
}

// pageFrom maps a search answer to a SourcePage.
func (s *Source) pageFrom(out searchResp, page int) *model.SourcePage {
	res := &model.SourcePage{Items: make([]model.SourceItem, 0, len(out.Books)), Page: page}
	for _, b := range out.Books {
		if b.ID.String() == "" || b.Hash == "" || strings.TrimSpace(b.Title) == "" {
			continue
		}
		res.Items = append(res.Items, s.toItem(b))
	}
	if out.Pagination.TotalPages > 0 {
		res.HasMore = page < out.Pagination.TotalPages
		if out.Pagination.TotalItems > 0 {
			t := out.Pagination.TotalItems
			res.Total = &t
		}
	} else {
		res.HasMore = len(out.Books) >= pageSize
	}
	return res
}

var (
	hashRE = regexp.MustCompile(`^[A-Za-z0-9]+$`)
	isbnRE = regexp.MustCompile(`^(97[89]\d{10}|\d{9}[\dXx])$`)
)

// itemID is "{id}-{hash}" (both URL-safe).
func itemID(b book) string { return b.ID.String() + "-" + b.Hash }

func splitItemID(id string) (string, string, bool) {
	a, h, ok := strings.Cut(id, "-")
	if !ok || a == "" || !hashRE.MatchString(a) || !hashRE.MatchString(h) {
		return "", "", false
	}
	return a, h, true
}

func (s *Source) toItem(b book) model.SourceItem {
	size, _ := b.Filesize.Int64()
	ext := strings.ToLower(b.Extension)
	it := model.SourceItem{
		SourceID: ID, ID: itemID(b), Kind: model.KindEbook, Title: strings.TrimSpace(b.Title),
		Authors: splitAuthors(b.Author), Year: srcutil.Int(b.Year.String()), Language: srcutil.Str(b.Language),
		Publisher: srcutil.Str(b.Publisher), Formats: []string{}, Size: srcutil.I64(size), Tags: []string{},
		Description: srcutil.Str(b.Description),
		URL:         srcutil.Str(s.base() + "/book/" + b.ID.String() + "/" + b.Hash),
	}
	if ext != "" {
		it.Formats = []string{ext}
	}
	if strings.HasPrefix(b.Cover, "https://") && !strings.Contains(b.Cover, "cover-not-exists") {
		c := b.Cover
		it.CoverURL = &c
	}
	it.MD5 = strings.ToLower(b.MD5)
	// identifier is "isbn13,isbn10,asin": take the first 13/10-digit ISBN.
	for _, x := range strings.Split(b.Identifier, ",") {
		if x = strings.TrimSpace(x); isbnRE.MatchString(x) {
			it.ISBN = x
			break
		}
	}
	return it
}

func splitAuthors(s string) []string {
	out := []string{}
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ';' || r == '；' }) {
		for _, q := range strings.Split(p, ", ") {
			if q = strings.TrimSpace(q); q != "" {
				out = append(out, q)
			}
		}
	}
	return out
}

// Search, Detail and Explore answer from a short cache (srcutil.Memo); a copy goes out, since callers fill in
// fields (sourceId, inLibrary) on what they get.
func (s *Source) Search(ctx context.Context, q model.Query) (*model.SourcePage, error) {
	key, _ := json.Marshal(q)
	p, err := s.results.Do(string(key), func() (*model.SourcePage, error) { return s.search(ctx, q) })
	return copyPage(p), err
}

func (s *Source) Detail(ctx context.Context, id string) (*model.SourceDetail, error) {
	d, err := s.details.Do(id, func() (*model.SourceDetail, error) { return s.detail(ctx, id) })
	if err != nil {
		return nil, err
	}
	c := *d
	return &c, nil
}

func copyPage(p *model.SourcePage) *model.SourcePage {
	if p == nil {
		return nil
	}
	c := *p
	c.Items = append([]model.SourceItem(nil), p.Items...)
	return &c
}

func (s *Source) search(ctx context.Context, q model.Query) (*model.SourcePage, error) {
	if strings.TrimSpace(q.Q) == "" {
		return nil, model.Errorf(model.CodeBadRequest, "请输入关键词")
	}
	page := q.Page
	if page < 1 {
		page = 1
	}
	a, err := s.main(ctx)
	if err != nil {
		return nil, s.fail("login", err)
	}
	form := url.Values{"message": {strings.TrimSpace(q.Q)}, "page": {strconv.Itoa(page)}, "limit": {strconv.Itoa(pageSize)}}
	for _, k := range []string{"extensions", "languages"} {
		for _, x := range q.Filters[k] {
			form.Add(k+"[]", x)
		}
	}
	for _, k := range []string{"yearFrom", "yearTo"} {
		if x := q.Filters[k]; len(x) > 0 && x[0] != "" {
			form.Set(k, x[0])
		}
	}
	var out searchResp
	if err := s.call(ctx, a, s.base(), http.MethodPost, "/eapi/book/search", form, &out); err != nil {
		return nil, s.fail("search", err)
	}
	if out.Success != 1 {
		return nil, s.fail("search", model.Errorf(model.CodeSourceError, "Z-Library 搜索失败：%s", out.message()).WithAction(model.ActionRetry, "重试"))
	}
	res := s.pageFrom(out, page)
	s.setErr("")
	return res, nil
}

func (s *Source) detail(ctx context.Context, id string) (*model.SourceDetail, error) {
	bid, hash, ok := splitItemID(id)
	if !ok {
		return nil, srcutil.BadID()
	}
	a, err := s.main(ctx)
	if err != nil {
		return nil, s.fail("login", err)
	}
	var out bookResp
	if err := s.call(ctx, a, s.base(), http.MethodGet, "/eapi/book/"+bid+"/"+hash, nil, &out); err != nil {
		return nil, s.fail("detail", err)
	}
	if out.Success != 1 || out.Book.ID.String() == "" {
		return nil, s.fail("detail", model.Errorf(model.CodeNotFound, "Z-Library 上没有这本书").Wrap(errors.New(out.message())))
	}
	return detailFrom(s.toItem(out.Book), out.Book), nil
}

func detailFrom(it model.SourceItem, b book) *model.SourceDetail {
	d := &model.SourceDetail{SourceItem: it, Variants: []model.Variant{}, Chapters: []model.Chapter{}, Extra: []model.LabelValue{}}
	add := func(label, v string) {
		if v = strings.TrimSpace(v); v != "" && v != "0" {
			d.Extra = append(d.Extra, model.LabelValue{Label: label, Value: v})
		}
	}
	add("ISBN", b.Identifier)
	add("页数", b.Pages.String())
	add("丛书", b.Series)
	add("版次", b.Edition)
	size, _ := b.Filesize.Int64()
	lang := ""
	if it.Language != nil {
		lang = *it.Language
	}
	// One file per Z-Library record. The variant id is the format (the file endpoint needs only id+hash).
	format := strings.ToLower(b.Extension)
	vid := format
	if !srcutil.SafeID(vid) {
		vid = "file"
	}
	d.Variants = append(d.Variants, model.Variant{ID: vid, Format: format, Size: srcutil.I64(size), Language: it.Language,
		Label: srcutil.VariantLabel(format, size, lang)})
	return d
}

// downloadAccounts returns the pool in order with the accounts whose quota is known to be used up left out;
// quotas that are missing or stale are read first (one profile call per account, paced like any other call).
func (s *Source) downloadAccounts(ctx context.Context) ([]*account, error) {
	accs, err := s.accounts()
	if err != nil {
		return nil, model.Errorf(model.CodeSourceLogin, "未配置 Z-Library 账号（ZLIB_ENV_FILE / ZLIB_POOL_FILE）").WithAction(model.ActionSettings, "打开设置").Wrap(err)
	}
	var out []*account
	var loginErr error
	for _, a := range accs {
		now := time.Now()
		if a.isSpent(now) {
			continue
		}
		if err := s.ensureLogin(ctx, a); err != nil {
			if codeOf(err) != model.CodeSourceLogin {
				return nil, err
			}
			if loginErr == nil {
				loginErr = err
			}
			continue
		}
		if a.needsProfile(time.Now()) {
			if err := s.refreshProfile(ctx, a); err != nil {
				if codeOf(err) != model.CodeSourceLogin {
					return nil, err
				}
				if loginErr == nil {
					loginErr = err
				}
				continue
			}
			if a.isSpent(time.Now()) {
				s.d.Log.Info("zlib account out of quota", "account", a.label, "user", a.masked)
				continue
			}
		}
		if a.left() == 0 {
			continue
		}
		out = append(out, a)
	}
	if len(out) == 0 {
		if loginErr != nil {
			return nil, loginErr
		}
		return nil, s.allSpent(accs)
	}
	return out, nil
}

// allSpent is the error when no account has quota left.
func (s *Source) allSpent(accs []*account) error {
	msg := "Z-Library 今日下载额度已用完，" + resetHint(time.Now()) + "恢复"
	if len(accs) > 1 {
		msg = fmt.Sprintf("Z-Library 今日下载额度已用完，%d 个账号都用完了，%s恢复", len(accs), resetHint(time.Now()))
	}
	s.publish()
	return model.Errorf(model.CodeSourceLimit, "%s", msg)
}

// isLimit reports whether the eapi's error message is "daily download limit reached".
func isLimit(msg string) bool {
	low := strings.ToLower(msg)
	return strings.Contains(low, "limit") || strings.Contains(low, "exceed") || strings.Contains(msg, "限制") || strings.Contains(msg, "额度") || strings.Contains(msg, "次数")
}

// Fetch resolves the download link with the first pool account that still has quota; an account that answers
// with the daily-limit error is marked as used up and the next one is tried (docs/SOURCES.md "zlib").
func (s *Source) Fetch(ctx context.Context, id, variantID string) (*model.Download, error) {
	bid, hash, ok := splitItemID(id)
	if !ok {
		return nil, srcutil.BadID()
	}
	accs, err := s.downloadAccounts(ctx)
	if err != nil {
		return nil, s.fail("download accounts", err)
	}
	for _, a := range accs {
		var out fileResp
		if err := s.call(ctx, a, s.base(), http.MethodGet, "/eapi/book/"+bid+"/"+hash+"/file", nil, &out); err != nil {
			return nil, s.fail("download link", err)
		}
		s.lists.Forget("downloaded|") // the download history gains this book
		if out.Success == 1 && out.File.DownloadLink != "" {
			return s.downloadFrom(ctx, a, id, bid, out)
		}
		msg := out.message()
		switch {
		case isLimit(msg):
			a.markSpent(time.Now())
			s.d.Log.Info("zlib account out of quota, switching", "account", a.label, "user", a.masked)
			go func(a *account) { _ = s.refreshProfile(context.Background(), a); s.publish() }(a)
			continue
		case strings.Contains(strings.ToLower(msg), "log in"), strings.Contains(strings.ToLower(msg), "login"), strings.Contains(strings.ToLower(msg), "auth"):
			return nil, s.fail("download link", s.loggedOut(a, msg))
		}
		if msg == "" {
			msg = "没有下载链接"
		}
		return nil, s.fail("download link", model.Errorf(model.CodeSourceError, "Z-Library 未能给出下载链接：%s", msg).WithAction(model.ActionRetry, "重试"))
	}
	all, _ := s.accounts()
	return nil, s.fail("download link", s.allSpent(all))
}

func (s *Source) downloadFrom(ctx context.Context, a *account, id, bid string, out fileResp) (*model.Download, error) {
	ext := strings.ToLower(out.File.Extension)
	fn := strings.TrimSpace(out.File.Description)
	if fn == "" {
		fn = bid
	}
	if out.File.Author != "" {
		fn += " (" + out.File.Author + ")"
	}
	if ext != "" {
		fn += "." + ext
	}
	a.used(time.Now())
	s.d.Log.Info("zlib download link resolved", "item", id, "account", a.label, "left", a.left(), "cdn", hostOf(out.File.DownloadLink))
	go func() { _ = s.refreshProfile(context.Background(), a); s.publish() }()
	return s.cdnDownload(ctx, out.File.DownloadLink, sanitize(fn), ext)
}

func sanitize(fn string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\?%*:|"<>`, r) || r < 32 {
			return '_'
		}
		return r
	}, fn)
}

// cdnDownload returns a Download over the CDN link (plain client, same User-Agent, Range resume).
func (s *Source) cdnDownload(ctx context.Context, link, fn, ext string) (*model.Download, error) {
	hdr := map[string]string{"User-Agent": userAgent}
	return &model.Download{
		Filename: fn, Format: ext, Size: -1,
		Open: func(ctx context.Context, offset int64) (io.ReadCloser, int64, error) {
			rc, total, resp, err := httpx.OpenRange(ctx, s.cdn, link, hdr, offset)
			if err != nil {
				return nil, -1, s.fail("cdn", err)
			}
			if ct := resp.Header.Get("Content-Type"); strings.HasPrefix(ct, "text/html") {
				b, _ := httpx.ReadAll(rc, 64<<10)
				rc.Close()
				return nil, -1, s.fail("cdn", model.Errorf(model.CodeSourceError, "Z-Library 下载地址返回了网页而不是文件").
					WithAction(model.ActionRetry, "重试").Wrap(errors.New(httpx.Snippet(b))))
			}
			return rc, total, nil
		},
	}, nil
}

var (
	_ model.Source         = (*Source)(nil)
	_ model.EbookFetcher   = (*Source)(nil)
	_ model.StatusReporter = (*Source)(nil)
	_ model.Configurable   = (*Source)(nil)
	_ model.Actioner       = (*Source)(nil)
)

// ---------- explore ----------

// sections are the EAPI's own lists. most-popular answers for the site it is asked on: the zh. mirror gives the
// Chinese site's list, the main domain the international one. recommended is personal (from the account's
// downloads); downloaded is the account's download history (paged). /eapi/book/recently answers nothing.
var sections = []struct{ id, title, path string }{
	{"popular-zh", "中文热门", "/eapi/book/most-popular"},
	{"popular", "外文热门", "/eapi/book/most-popular"},
	{"recommended", "为你推荐", "/eapi/user/book/recommended"},
	{"downloaded", "下载记录", "/eapi/user/book/downloaded"},
}

func (s *Source) Sections(ctx context.Context) ([]model.ExploreSection, error) {
	out := make([]model.ExploreSection, 0, len(sections))
	zhPaused := s.cooling("https://zh."+strings.TrimPrefix(s.cookieDomain(), ".")) > 0
	for _, x := range sections {
		if x.id == "popular-zh" && zhPaused {
			continue // the zh. host is throttled: leave "Popular in Chinese" out rather than show an error card
		}
		out = append(out, model.ExploreSection{ID: x.id, Title: x.title})
	}
	return out, nil
}

func (s *Source) Explore(ctx context.Context, sectionID string, page int) (*model.SourcePage, error) {
	p, err := s.lists.Do(sectionID+"|"+strconv.Itoa(page), func() (*model.SourcePage, error) { return s.explore(ctx, sectionID, page) })
	return copyPage(p), err
}

func (s *Source) explore(ctx context.Context, sectionID string, page int) (*model.SourcePage, error) {
	path := ""
	for _, x := range sections {
		if x.id == sectionID {
			path = x.path
		}
	}
	if path == "" {
		return nil, model.Errorf(model.CodeNotFound, "没有这个分区")
	}
	page = max(page, 1)
	paged := sectionID == "downloaded"
	if page > 1 && !paged {
		return &model.SourcePage{Items: []model.SourceItem{}, Page: page}, nil
	}
	a, err := s.main(ctx)
	if err != nil {
		return nil, s.fail("login", err)
	}
	domain := strings.TrimPrefix(s.cookieDomain(), ".") // z-library.sk: the session cookies cover every subdomain
	base := s.base()
	switch sectionID {
	case "popular-zh":
		base = "https://zh." + domain
	case "popular":
		base = "https://" + domain
	}
	if paged {
		path += "?" + url.Values{"page": {strconv.Itoa(page)}, "limit": {strconv.Itoa(pageSize)}}.Encode()
	}
	var out searchResp
	// "Popular in Chinese" is what the zh. host ranks; another mirror would answer with the global list under this title
	if err := s.callVia(ctx, a, base, sectionID != "popular-zh", http.MethodGet, path, nil, &out); err != nil {
		return nil, s.fail("explore", err)
	}
	if out.Success != 1 {
		return nil, s.fail("explore", model.Errorf(model.CodeSourceError, "Z-Library 未能返回列表：%s", out.message()).WithAction(model.ActionRetry, "重试"))
	}
	res := s.pageFrom(out, page)
	if !paged {
		res.HasMore = false
	}
	res.Items = dedupe(res.Items)
	return res, nil
}

// dedupe drops repeated books (the recommended list holds several uploads of one title by one author).
func dedupe(items []model.SourceItem) []model.SourceItem {
	seen := map[string]bool{}
	out := items[:0]
	for _, it := range items {
		k := strings.ToLower(strings.Join(strings.Fields(it.Title), "")) + "\x00" + strings.ToLower(strings.Join(it.Authors, ","))
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, it)
	}
	return out
}
