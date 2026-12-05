package zlib

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"bookhub/internal/config"
	"bookhub/internal/logx"
	"bookhub/internal/model"
	"bookhub/internal/sources/cookiestore"
)

// writePool writes a ZLIB_POOL_FILE with n invented accounts (acc1@example.com …).
func writePool(t *testing.T, n int) string {
	t.Helper()
	type acc struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	var f struct {
		Accounts []acc `json:"accounts"`
	}
	for i := 1; i <= n; i++ {
		f.Accounts = append(f.Accounts, acc{Email: fmt.Sprintf("acc%d@example.com", i), Password: fmt.Sprintf("pw%d", i)})
	}
	b, _ := json.Marshal(f)
	p := filepath.Join(t.TempDir(), "zlib-pool.json")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPoolCreds(t *testing.T) {
	env := filepath.Join(t.TempDir(), "zlib")
	os.WriteFile(env, []byte("ZLIB_EMAIL=acc1@example.com\nZLIB_PASSWORD=main\n"), 0o600)
	s := testSource(t)
	s.d.Config.ZlibEnvFile, s.d.Config.ZlibPoolFile = env, writePool(t, 3)
	cs, err := s.creds()
	if err != nil {
		t.Fatal(err)
	}
	// ZLIB_ENV_FILE first, its account not repeated by the pool file, pool order kept
	if len(cs) != 3 || !cs[0].legacy || cs[0].password != "main" || cs[1].email != "acc2@example.com" || cs[2].email != "acc3@example.com" {
		t.Fatalf("creds %+v", cs)
	}
	accs, err := s.accounts()
	if err != nil || len(accs) != 3 {
		t.Fatalf("accounts: %v %d", err, len(accs))
	}
	// the main account keeps the single-account jar, the others get one file each
	if accs[0].jar == accs[1].jar || accs[0].label != "账号 1" || accs[1].masked != "ac***@example.com" {
		t.Fatalf("accounts %+v", accs[1])
	}
	if a2, _ := s.accounts(); a2[1] != accs[1] {
		t.Fatal("account state not kept between calls")
	}
	// a pool file that cannot be parsed is an error, not a silent fallback
	bad := filepath.Join(t.TempDir(), "bad.json")
	os.WriteFile(bad, []byte("{"), 0o600)
	s.d.Config.ZlibPoolFile = bad
	if _, err := s.creds(); err == nil || strings.Contains(err.Error(), "password") {
		t.Fatalf("bad pool file: %v", err)
	}
}

func TestAccountQuotaState(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	a := &account{masked: "ac***@example.com", label: "账号 2"}
	if a.left() != -1 || !a.needsProfile(now) || a.isSpent(now) {
		t.Fatal("fresh account")
	}
	a.setProfile(profile{Today: 4, Limit: 10, At: now})
	if a.left() != 6 || a.needsProfile(now) || a.isSpent(now) {
		t.Fatalf("left %d", a.left())
	}
	if a.needsProfile(now.Add(31*time.Minute)) != true {
		t.Fatal("a quota read 31 min ago must be refreshed")
	}
	// using the last download marks the account as spent until the daily reset (00:00 UTC)
	for i := 0; i < 6; i++ {
		a.used(now)
	}
	if a.left() != 0 || !a.isSpent(now) {
		t.Fatalf("not spent: left=%d", a.left())
	}
	// 10:00 UTC: the recheck comes before the daily reset (00:00 UTC)
	if want := now.Add(spentRecheck); a.spent != want {
		t.Fatalf("spent until %v, want %v", a.spent, want)
	}
	// close to the reset the account is blocked only until it; afterwards a fresh profile frees it
	late := time.Date(2026, 12, 5, 23, 0, 0, 0, time.UTC)
	a.markSpent(late)
	if a.spent != nextReset(late) {
		t.Fatalf("spent until %v, want the reset %v", a.spent, nextReset(late))
	}
	after := nextReset(late).Add(time.Minute)
	if a.isSpent(after) || !a.needsProfile(after) {
		t.Fatal("account still blocked after the reset")
	}
	a.setProfile(profile{Today: 0, Limit: 10, At: after})
	if a.isSpent(after) || a.left() != 10 {
		t.Fatalf("after reset: left=%d spent=%v", a.left(), a.spent)
	}
	// the limit error marks it spent even without a profile read; far from midnight the recheck is spentRecheck
	noon := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	a.markSpent(noon)
	if !a.isSpent(noon.Add(time.Hour)) || a.isSpent(noon.Add(spentRecheck+time.Minute)) {
		t.Fatalf("markSpent window: %v", a.spent)
	}
}

func TestPoolSummaryAndLines(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	jar := func() *cookiestore.Jar { j, _ := cookiestore.Open(""); return j }
	accs := []*account{{masked: "a1***@example.com", jar: jar()}, {masked: "a2***@example.com", jar: jar()}, {masked: "a3***@example.com", jar: jar()}}
	accs[0].setProfile(profile{Today: 10, Limit: 10, At: now}) // spent
	accs[1].setProfile(profile{Today: 3, Limit: 10, At: now})  // 7 left
	accs[2].setProfile(profile{Today: 0, Limit: 10, At: now})  // 10 left
	if got := poolSummary(accs, now); got != "3 个，可下载 2 个，今日剩余 17 次" {
		t.Fatalf("summary %q", got)
	}
	// a quota read before today's reset says nothing about today: the account counts as usable
	accs[0].setProfile(profile{Today: 10, Limit: 10, At: now.Add(-24 * time.Hour)})
	accs[0].spent = time.Time{}
	if got := poolSummary(accs, now); got != "3 个，可下载 3 个，今日剩余 17 次" {
		t.Fatalf("summary with a stale read %q", got)
	}
	if got := accountLine(accs[1], now); got != "a2***@example.com · 未登录" {
		t.Fatalf("line %q", got)
	}
	if got := resetHint(now); got != "明天 08:00（北京时间）" {
		t.Fatalf("reset hint %q", got)
	}
	if maskEmail("a@example.com") != "a***@example.com" || maskEmail("longname@x.y") != "lo***@x.y" {
		t.Fatal("mask")
	}
	if isLimit("No such file") || !isLimit("Daily download limit reached") || !isLimit("今日下载次数已用完") {
		t.Fatal("isLimit")
	}
}

// eapiFake serves login / profile / file for the pool accounts: quota[email] is the account's downloads_today,
// limits[email] its downloads_limit. A file call of a spent account answers the eapi's limit error.
type eapiFake struct {
	mu     sync.Mutex
	today  map[string]int
	limit  int
	ids    map[string]string // remix_userid → email
	files  int               // successful file calls
	byAcct map[string]int    // email → successful file calls
}

func newFake(emails []string, today map[string]int, limit int) *eapiFake {
	f := &eapiFake{today: map[string]int{}, limit: limit, ids: map[string]string{}, byAcct: map[string]int{}}
	for i, e := range emails {
		f.today[e] = today[e]
		f.ids[fmt.Sprint(100+i)] = e
	}
	return f
}

func (f *eapiFake) server() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		email := ""
		if id := r.Header.Get("remix-userid"); id != "" {
			email = f.ids[id]
		}
		switch {
		case r.URL.Path == "/eapi/user/login":
			r.ParseForm()
			email = r.PostForm.Get("email")
			id := ""
			for k, v := range f.ids {
				if v == email {
					id = k
				}
			}
			if id == "" {
				fmt.Fprint(w, `{"success":0,"error":"Incorrect email or password"}`)
				return
			}
			fmt.Fprintf(w, `{"success":1,"user":{"id":%s,"remix_userkey":"key%s","downloads_today":%d,"downloads_limit":%d}}`, id, id, f.today[email], f.limit)
		case r.URL.Path == "/eapi/user/profile":
			fmt.Fprintf(w, `{"success":1,"user":{"downloads_today":%d,"downloads_limit":%d}}`, f.today[email], f.limit)
		case strings.HasSuffix(r.URL.Path, "/file"):
			if f.today[email] >= f.limit {
				fmt.Fprint(w, `{"success":0,"error":"Daily download limit reached"}`)
				return
			}
			f.today[email]++
			f.files++
			f.byAcct[email]++
			fmt.Fprint(w, `{"success":1,"file":{"downloadLink":"https://cdn.example.com/x.epub","description":"book","extension":"epub"}}`)
		default:
			fmt.Fprint(w, `{"success":1}`)
		}
	}))
}

func poolSource(t *testing.T, srv *httptest.Server, n int) *Source {
	t.Helper()
	s, err := New(Deps{Config: &config.Config{ZlibMirrors: []string{srv.URL}, ZlibPoolFile: writePool(t, n)},
		Dir: t.TempDir(), Log: logx.Logger("zlib")})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Rotation: account 1 has no quota left by its profile, account 2 answers the file call with the limit error,
// account 3 serves the download; a second download goes straight to account 3.
func TestFetchRotation(t *testing.T) {
	emails := []string{"acc1@example.com", "acc2@example.com", "acc3@example.com"}
	// account 2's profile says 1 left but the site refuses: the fake counts it as spent
	fake := newFake(emails, map[string]int{emails[0]: 10, emails[1]: 1, emails[2]: 0}, 10)
	fake.today[emails[1]] = 10 // the site is already at the limit while the profile answer below says 9
	srv := fake.server()
	defer srv.Close()
	s := poolSource(t, srv, 3)
	accs, err := s.accounts()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// pre-seed the profiles so the test does not need a profile call per account (pacing: 1.2 s each)
	for _, a := range accs {
		if err := s.login(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	accs[1].setProfile(profile{Today: 9, Limit: 10, At: time.Now()})
	if !accs[0].isSpent(time.Now()) {
		t.Fatal("account 1 should be spent after login (10/10)")
	}
	d, err := s.Fetch(ctx, "123-abc", "epub")
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if d.Filename != "book.epub" {
		t.Errorf("filename %q", d.Filename)
	}
	if fake.byAcct[emails[2]] != 1 || fake.files != 1 {
		t.Fatalf("download not served by account 3: %v", fake.byAcct)
	}
	if !accs[1].isSpent(time.Now()) {
		t.Fatal("account 2 not marked spent after the limit error")
	}
	if _, err := s.Fetch(ctx, "124-abc", "epub"); err != nil {
		t.Fatalf("second fetch: %v", err)
	}
	if fake.byAcct[emails[2]] != 2 {
		t.Fatalf("second download not on account 3: %v", fake.byAcct)
	}
	// status shows the pool
	st := s.Status(ctx)
	var pool string
	for _, lv := range st.Details {
		if lv.Label == "账号池" {
			pool = lv.Value
		}
	}
	if !strings.HasPrefix(pool, "3 个，可下载 1 个") {
		t.Fatalf("pool line %q (details %+v)", pool, st.Details)
	}
}

// Every account spent → source_limit with the Chinese message, and no call to the site.
func TestFetchAllSpent(t *testing.T) {
	emails := []string{"acc1@example.com", "acc2@example.com"}
	fake := newFake(emails, map[string]int{emails[0]: 10, emails[1]: 10}, 10)
	srv := fake.server()
	defer srv.Close()
	s := poolSource(t, srv, 2)
	accs, _ := s.accounts()
	now := time.Now()
	for _, a := range accs {
		a.setProfile(profile{Today: 10, Limit: 10, At: now})
	}
	_, err := s.Fetch(context.Background(), "123-abc", "epub")
	var ue *model.UserError
	if err == nil || !asUserError(err, &ue) || ue.Code != model.CodeSourceLimit {
		t.Fatalf("err %v", err)
	}
	if !strings.Contains(ue.Message, "2 个账号都用完了") || !strings.Contains(ue.Message, "恢复") {
		t.Fatalf("message %q", ue.Message)
	}
	if fake.files != 0 {
		t.Fatal("a spent pool must not call the site")
	}
	// after the reset the accounts are tried again: a fresh profile frees them
	fake.mu.Lock()
	for _, e := range emails {
		fake.today[e] = 0
	}
	fake.mu.Unlock()
	for _, a := range accs {
		a.spent = time.Time{}
		a.setProfile(profile{Today: 0, Limit: 10, At: time.Now()})
	}
	if _, err := s.Fetch(context.Background(), "123-abc", "epub"); err != nil {
		t.Fatalf("after reset: %v", err)
	}
	if fake.byAcct[emails[0]] != 1 {
		t.Fatalf("download not on the first account: %v", fake.byAcct)
	}
}

func asUserError(err error, out **model.UserError) bool {
	ue, ok := err.(*model.UserError)
	if ok {
		*out = ue
	}
	return ok
}
