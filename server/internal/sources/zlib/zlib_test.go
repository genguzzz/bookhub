package zlib

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"bookhub/internal/config"
	"bookhub/internal/logx"
	"bookhub/internal/sources/cookiestore"
	"bookhub/internal/sources/srcutil"
)

// Fixtures in testdata/ are eapi answers captured from zh.z-library.sk on 2026-12-04 (search.json,
// book.json, error_*.json, diamwall_*.html; account-bound fields removed) plus synthetic login.json /
// file.json with the live field names and invented values.

func fixture(t *testing.T, name string, v any) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	if v != nil {
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	return b
}

func testSource(t *testing.T) *Source {
	s, err := New(Deps{Config: &config.Config{ZlibMirrors: []string{"https://zh.z-library.sk"}}, Dir: t.TempDir(), Log: logx.Logger("zlib")})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSearchFixture(t *testing.T) {
	var out searchResp
	fixture(t, "search.json", &out)
	s := testSource(t)
	p := s.pageFrom(out, 1)
	if len(p.Items) != 3 || !p.HasMore || p.Total == nil || *p.Total != 500 {
		t.Fatalf("page: %d items hasMore=%v total=%v", len(p.Items), p.HasMore, p.Total)
	}
	it := p.Items[0]
	if it.ID != "16880384-478969" || !srcutil.SafeID(it.ID) {
		t.Errorf("id %q", it.ID)
	}
	if it.SourceID != ID || len(it.Authors) != 1 || it.Authors[0] != "刘慈欣" || it.Year == nil || *it.Year != 2014 {
		t.Errorf("item %+v", it)
	}
	if len(it.Formats) != 1 || it.Formats[0] != "epub" || it.Size == nil || *it.Size <= 0 {
		t.Errorf("format/size %v %v", it.Formats, it.Size)
	}
	if it.CoverURL == nil || it.MD5 == "" {
		t.Errorf("cover/md5 missing")
	}
	for _, x := range p.Items {
		if _, _, ok := splitItemID(x.ID); !ok {
			t.Errorf("id not splittable: %q", x.ID)
		}
	}
}

func TestDetailFixture(t *testing.T) {
	var out bookResp
	fixture(t, "book.json", &out)
	s := testSource(t)
	d := detailFrom(s.toItem(out.Book), out.Book)
	if d.ID != "11327746-fea447" || d.ISBN != "9787553520643" || d.MD5 != "418faf26094babc6647dd13b2d194085" {
		t.Fatalf("detail ids: %q %q %q", d.ID, d.ISBN, d.MD5)
	}
	if len(d.Variants) != 1 || d.Variants[0].ID != "epub" || d.Variants[0].Label != "EPUB · 373 KB · 中文" {
		t.Fatalf("variants %+v", d.Variants)
	}
	if d.Publisher == nil || *d.Publisher != "上海文化出版社" {
		t.Errorf("publisher %v", d.Publisher)
	}
}

func TestErrorsAndShapes(t *testing.T) {
	var e apiResult
	fixture(t, "error_invalid_hash.json", &e)
	if e.Success != 0 || e.message() != "无效哈希" {
		t.Errorf("error message %q", e.message())
	}
	var l struct {
		apiResult
		User struct {
			ID           json.Number `json:"id"`
			RemixUserkey string      `json:"remix_userkey"`
		} `json:"user"`
	}
	fixture(t, "login.json", &l)
	if l.Success != 1 || l.User.ID.String() != "1234567" || l.User.RemixUserkey == "" {
		t.Errorf("login %+v", l)
	}
	var f fileResp
	fixture(t, "file.json", &f)
	if f.File.DownloadLink == "" || f.File.Extension != "epub" {
		t.Errorf("file %+v", f)
	}
}

func TestChallengeDetection(t *testing.T) {
	if !isChallenge(517, fixture(t, "diamwall_517.html", nil)) {
		t.Error("517 page not detected")
	}
	if !isChallenge(307, fixture(t, "diamwall_307.html", nil)) {
		t.Error("307 bootstrap body should look like DiamWall")
	}
	if isChallenge(200, fixture(t, "search.json", nil)) {
		t.Error("search JSON flagged as challenge")
	}
	if !sameURL("https://zh.z-library.sk/eapi/book/search", "https://zh.z-library.sk/eapi/book/search") || sameURL("/login", "https://zh.z-library.sk/eapi/book/search") {
		t.Error("sameURL")
	}
}

func TestItemIDs(t *testing.T) {
	for _, bad := range []string{"", "123", "12-", "-ab", "12-a/b", "1.2-ab"} {
		if _, _, ok := splitItemID(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
	if a, h, ok := splitItemID("11327746-fea447"); !ok || a != "11327746" || h != "fea447" {
		t.Error("split")
	}
	if s := testSource(t); s.cookieDomain() != ".z-library.sk" {
		t.Errorf("cookie domain %q", s.cookieDomain())
	}
}

func TestCredentialsNotConfigured(t *testing.T) {
	s := testSource(t)
	if _, err := s.creds(); err == nil {
		t.Fatal("expected error without ZLIB_ENV_FILE")
	}
	env := filepath.Join(t.TempDir(), "zlib")
	os.WriteFile(env, []byte("ZLIB_EMAIL=a@example.com\nZLIB_PASSWORD='x y'\n"), 0o600)
	s.d.Config.ZlibEnvFile = env
	cs, err := s.creds()
	if err != nil || len(cs) != 1 || cs[0].email != "a@example.com" || cs[0].password != "x y" || !cs[0].legacy {
		t.Fatalf("credentials: %v %+v", err, cs)
	}
}

func TestPaceCoolDown(t *testing.T) {
	s := &Source{}
	if err := s.pace(context.Background()); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	if err := s.pace(context.Background()); err != nil || time.Since(t0) < callGap-50*time.Millisecond {
		t.Fatalf("second call not spaced: %v after %v", err, time.Since(t0))
	}
}

func TestHostCoolDown(t *testing.T) {
	s := &Source{}
	d, fresh := s.coolFor("https://zh.z-library.sk", "15")
	if !fresh || d != coolDown {
		t.Fatalf("first 429: %v %v", d, fresh)
	}
	if _, fresh := s.coolFor("https://zh.z-library.sk", ""); fresh {
		t.Fatal("a 429 during the pause must not double it")
	}
	if s.cooling("https://zh.z-library.sk") <= 0 || s.cooling("https://z-library.sk") != 0 {
		t.Fatal("only the throttled host pauses")
	}
	s.cool["zh.z-library.sk"].until = time.Now().Add(-time.Second)
	if d, _ := s.coolFor("https://zh.z-library.sk", ""); d != 2*coolDown {
		t.Fatalf("second strike: %v", d)
	}
	s.hostOK("https://zh.z-library.sk")
	if s.cooling("https://zh.z-library.sk") != 0 {
		t.Fatal("success clears the pause")
	}
}

// A jar pinned to a broken backend (bsrv) gets 429 "Oops"; the call drops the pin and the retry succeeds.
func TestBackendCookieDroppedOn429(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie("bsrv"); err == nil {
			w.Header().Set("Retry-After", "15")
			w.WriteHeader(http.StatusTooManyRequests)
			w.Write([]byte("Oops! Something went wrong. Please reload the page and try again."))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"success":1}`))
	}))
	defer srv.Close()
	s := testSource(t)
	a := s.anon
	if err := a.jar.Merge([]cookiestore.Cookie{{Name: "bsrv", Value: "broken", Domain: "127.0.0.1", Path: "/"}}); err != nil {
		t.Fatal(err)
	}
	var out struct{ Success int }
	if err := s.call(context.Background(), a, srv.URL, http.MethodGet, "/eapi/book/most-popular", nil, &out); err != nil || out.Success != 1 {
		t.Fatalf("call: %v %+v", err, out)
	}
	if _, ok := a.jar.Get("bsrv"); ok {
		t.Fatal("bsrv still in the jar")
	}
	if s.cooling(srv.URL) != 0 {
		t.Fatal("host paused although the retry worked")
	}
}

// The single-account jar (data/sources/zlib/cookies.json) stays the one of ZLIB_ENV_FILE's account across restarts.
func TestBackendCookieDroppedOnStart(t *testing.T) {
	dir := t.TempDir()
	jar, _ := cookiestore.Open(filepath.Join(dir, "cookies.json"))
	jar.Merge([]cookiestore.Cookie{{Name: "bsrv", Value: "x", Domain: "zh.z-library.sk", Path: "/"}, {Name: "remix_userid", Value: "1", Domain: ".z-library.sk", Path: "/", Expires: time.Now().Add(time.Hour)}})
	env := filepath.Join(t.TempDir(), "zlib")
	os.WriteFile(env, []byte("ZLIB_EMAIL=a@example.com\nZLIB_PASSWORD=x\n"), 0o600)
	s, err := New(Deps{Config: &config.Config{ZlibEnvFile: env}, Dir: dir, Log: logx.Logger("zlib")})
	if err != nil {
		t.Fatal(err)
	}
	accs, err := s.accounts()
	if err != nil || len(accs) != 1 {
		t.Fatalf("accounts: %v %d", err, len(accs))
	}
	if _, ok := accs[0].jar.Get("bsrv"); ok {
		t.Fatal("bsrv survived a restart")
	}
	if _, ok := accs[0].jar.Get("remix_userid"); !ok {
		t.Fatal("login cookie lost")
	}
}
