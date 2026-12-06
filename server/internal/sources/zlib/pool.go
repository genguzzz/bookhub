package zlib

// Account pool (docs/SOURCES.md "zlib", "Account pool"). Every Z-Library account has a daily download quota
// (profile downloads_today/downloads_limit). The accounts come from ZLIB_ENV_FILE (first, if set) and
// ZLIB_POOL_FILE ({"accounts":[{"email","password"}]}), read at use time; passwords stay in those files.
// Each account has its own cookie jar, session, profile and Chrome-fingerprinted client. Search, details and
// lists use the first account that is (or can be) logged in; a download takes the first account with quota left
// and moves on when one is spent.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"bookhub/internal/config"
	"bookhub/internal/sources/cookiestore"
	"bookhub/internal/sources/httpx"
)

const (
	// profileStale: a quota read older than this is read again before a download relies on it.
	profileStale = 30 * time.Minute
	// spentRecheck: a spent account is not tried again before the next 00:00 UTC (Z-Library's daily reset) or
	// this long, whichever comes first; then its profile is read again (and it stays spent if the quota has not
	// come back yet).
	spentRecheck = 3 * time.Hour
)

// cst is the time zone of the reset hint shown to the user (UTC+8, no tzdata needed).
var cst = time.FixedZone("CST", 8*3600)

type cred struct {
	email, password string
	legacy          bool // from ZLIB_ENV_FILE: keeps the original jar data/sources/zlib/cookies.json
}

type account struct {
	key    string // sha256(lower(email))[:12]: jar file name and map key
	label  string // "Account N" (position in the pool when first seen), for logs and status
	masked string // ab***@example.com, for status and logs
	jar    *cookiestore.Jar

	mu      sync.Mutex
	browser *httpx.Browser
	prof    *profile
	spent   time.Time // quota used up: no download try (and no profile read for one) before this
}

func accountKey(email string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(email))))
	return hex.EncodeToString(sum[:])[:12]
}

func maskEmail(email string) string {
	local, domain, ok := strings.Cut(strings.TrimSpace(email), "@")
	if !ok {
		domain = "?"
	}
	r := []rune(local)
	if len(r) > 2 {
		r = r[:2]
	}
	return string(r) + "***@" + domain
}

// creds reads the configured accounts: ZLIB_ENV_FILE first, then ZLIB_POOL_FILE, duplicates (same email) dropped.
// A configured file that cannot be read is an error (no silent fallback to the other one).
func (s *Source) creds() ([]cred, error) {
	var out []cred
	seen := map[string]bool{}
	add := func(c cred) {
		if k := accountKey(c.email); !seen[k] {
			seen[k] = true
			out = append(out, c)
		}
	}
	envPath, poolPath := s.d.Config.ZlibEnvFile, s.d.Config.ZlibPoolFile
	if envPath == "" && poolPath == "" {
		return nil, errors.New("ZLIB_ENV_FILE / ZLIB_POOL_FILE not set")
	}
	if envPath != "" {
		vals, err := config.ReadEnvFile(envPath)
		if err != nil {
			return nil, fmt.Errorf("read ZLIB_ENV_FILE: %w", err)
		}
		if vals["ZLIB_EMAIL"] == "" || vals["ZLIB_PASSWORD"] == "" {
			return nil, errors.New("ZLIB_EMAIL / ZLIB_PASSWORD missing in ZLIB_ENV_FILE")
		}
		add(cred{email: vals["ZLIB_EMAIL"], password: vals["ZLIB_PASSWORD"], legacy: true})
	}
	if poolPath != "" {
		b, err := os.ReadFile(poolPath)
		if err != nil {
			return nil, fmt.Errorf("read ZLIB_POOL_FILE: %w", err)
		}
		var f struct {
			Accounts []struct {
				Email    string `json:"email"`
				Password string `json:"password"`
			} `json:"accounts"`
		}
		if err := json.Unmarshal(b, &f); err != nil {
			return nil, fmt.Errorf("ZLIB_POOL_FILE: bad JSON: %v", err) // %v: the decoder error carries no file content
		}
		for i, a := range f.Accounts {
			if strings.TrimSpace(a.Email) == "" || a.Password == "" {
				return nil, fmt.Errorf("ZLIB_POOL_FILE: account %d has no email or password", i+1)
			}
			add(cred{email: strings.TrimSpace(a.Email), password: a.Password})
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no Z-Library account configured")
	}
	return out, nil
}

// accounts returns the pool in its configured order; state (jar, session, profile) is kept per email across calls.
func (s *Source) accounts() ([]*account, error) {
	cs, err := s.creds()
	if err != nil {
		return nil, err
	}
	s.accMu.Lock()
	defer s.accMu.Unlock()
	if s.accs == nil {
		s.accs = map[string]*account{}
	}
	out := make([]*account, 0, len(cs))
	for i, c := range cs {
		key := accountKey(c.email)
		a := s.accs[key]
		if a == nil {
			path := filepath.Join(s.d.Dir, "accounts", key+".json")
			if c.legacy {
				path = filepath.Join(s.d.Dir, "cookies.json")
			}
			if a, err = s.openAccount(key, path); err != nil {
				return nil, err
			}
			a.label = fmt.Sprintf("账号 %d", i+1)
			a.masked = maskEmail(c.email)
			s.accs[key] = a
		}
		out = append(out, a)
	}
	return out, nil
}

func (s *Source) openAccount(key, path string) (*account, error) {
	jar, err := cookiestore.Open(path)
	if err != nil {
		return nil, fmt.Errorf("zlib cookies: %w", err)
	}
	// bsrv pins a session to one Z-Library backend. It is a session cookie: a browser drops it on restart, and a
	// jar that kept it stayed on a broken backend that answered every call with 429 "Oops! Something went wrong".
	if err := jar.Delete(backendCookie); err != nil {
		return nil, fmt.Errorf("zlib cookies: %w", err)
	}
	return &account{key: key, jar: jar}, nil
}

// password reads the account's password at login time.
func (s *Source) password(a *account) (string, error) {
	cs, err := s.creds()
	if err != nil {
		return "", err
	}
	for _, c := range cs {
		if accountKey(c.email) == a.key {
			return c.password, nil
		}
	}
	return "", errors.New("account no longer configured")
}

// email reads the account's email (for the login form) at login time.
func (s *Source) email(a *account) string {
	cs, _ := s.creds()
	for _, c := range cs {
		if accountKey(c.email) == a.key {
			return c.email
		}
	}
	return ""
}

func (a *account) loggedIn() bool {
	_, ok := a.jar.Get(userKeyCookie)
	return ok
}

// nextReset is the next 00:00 UTC after now.
func nextReset(now time.Time) time.Time {
	return now.UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
}

// spendUntil is when a spent account is looked at again.
func spendUntil(now time.Time) time.Time {
	if r := nextReset(now); r.Before(now.Add(spentRecheck)) {
		return r
	}
	return now.Add(spentRecheck)
}

func (a *account) setProfile(p profile) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.prof = &p
	if p.Limit > 0 && p.Today >= p.Limit {
		if !a.spent.After(p.At) {
			a.spent = spendUntil(p.At)
		}
	} else {
		a.spent = time.Time{}
	}
}

func (a *account) markSpent(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.spent = spendUntil(now)
	if a.prof != nil && a.prof.Limit > 0 {
		a.prof.Today = max(a.prof.Today, a.prof.Limit)
	}
}

// isSpent: the quota was used up and the recheck time has not come yet.
func (a *account) isSpent(now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return now.Before(a.spent)
}

// needsProfile: no quota read yet, the last one is older than profileStale, or it predates the end of a spent period.
func (a *account) needsProfile(now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.prof == nil || now.Sub(a.prof.At) > profileStale || (!a.spent.IsZero() && !a.prof.At.After(a.spent))
}

// left is the remaining quota by the last profile read (-1 = unknown).
func (a *account) left() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.prof == nil || a.prof.Limit <= 0 {
		return -1
	}
	return max(0, a.prof.Limit-a.prof.Today)
}

// used counts one download against the known quota (the profile is read again in the background).
func (a *account) used(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.prof != nil {
		a.prof.Today++
		if a.prof.Limit > 0 && a.prof.Today >= a.prof.Limit {
			a.spent = spendUntil(now)
		}
	}
}

func (a *account) snapshot() (p *profile, spent time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.prof != nil {
		c := *a.prof
		p = &c
	}
	return p, a.spent
}

// poolSummary is the status line "N accounts, M can download, K downloads left today"; quotas read before today's 00:00 UTC are not counted.
func poolSummary(accs []*account, now time.Time) string {
	usable, rest := 0, 0
	dayStart := now.UTC().Truncate(24 * time.Hour)
	for _, a := range accs {
		p, spent := a.snapshot()
		if now.Before(spent) {
			continue
		}
		if p == nil || p.Limit <= 0 || p.At.Before(dayStart) {
			usable++ // not read today: assume it can download
			continue
		}
		if l := p.Limit - p.Today; l > 0 {
			usable++
			rest += l
		}
	}
	return fmt.Sprintf("%d 个，可下载 %d 个，今日剩余 %d 次", len(accs), usable, rest)
}

// accountLine is one account's status row value.
func accountLine(a *account, now time.Time) string {
	v := a.masked
	if !a.loggedIn() {
		return v + " · 未登录"
	}
	p, spent := a.snapshot()
	if p != nil && p.Limit > 0 && now.Sub(p.At) < 24*time.Hour {
		v += fmt.Sprintf(" · 今日 %d/%d", p.Today, p.Limit)
	}
	if now.Before(spent) {
		v += " · 已用完"
	}
	return v
}

// resetHint is "tomorrow 08:00" style text for the next reset in UTC+8.
func resetHint(now time.Time) string {
	r := nextReset(now).In(cst)
	day := "明天"
	if r.Format("2006-01-02") == now.In(cst).Format("2006-01-02") {
		day = "今天"
	}
	return day + " " + r.Format("15:04") + "（北京时间）"
}
