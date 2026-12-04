package annas

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"bookhub/internal/config"
	"bookhub/internal/logx"
	"bookhub/internal/model"
	"bookhub/internal/sources/cookiestore"
	"bookhub/internal/sources/solver"
)

const solvedUA = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/152.0.0.0 Safari/537.36"

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// fakeDDG imitates DDoS-Guard in front of the mirror: without the clearance cookie and the solver's
// User-Agent a page request gets 302 → ?check=1 → 403 challenge page.
type fakeDDG struct {
	t        *testing.T
	accept   bool // false: the clearance is never accepted (cookie bound to something else)
	mu       sync.Mutex
	searches int
}

func (f *fakeDDG) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Server", "ddos-guard")
	cleared := false
	if c, err := r.Cookie("__ddg2_"); err == nil && c.Value == "ok" && r.UserAgent() == solvedUA {
		cleared = f.accept
	}
	if r.URL.Path == "/search" {
		f.mu.Lock()
		f.searches++
		f.mu.Unlock()
	}
	switch {
	case cleared && r.URL.Path == "/search":
		w.Write(fixture(f.t, "search.html"))
	case cleared && strings.HasPrefix(r.URL.Path, "/md5/"):
		w.Write(fixture(f.t, "md5.html"))
	case r.URL.Query().Get("check") == "1":
		http.SetCookie(w, &http.Cookie{Name: "__ddg1_", Value: "x", Path: "/"})
		w.WriteHeader(http.StatusForbidden)
		w.Write(fixture(f.t, "ddg_challenge.html"))
	default:
		q := r.URL.Query()
		q.Set("check", "1")
		http.Redirect(w, r, r.URL.Path+"?"+q.Encode(), http.StatusFound)
	}
}

type fakeSolver struct {
	host  string
	title string
	err   error
	calls int
	req   solver.Request
}

func (f *fakeSolver) Name() string { return "FakeSolver" }

func (f *fakeSolver) Solve(_ context.Context, r solver.Request) (*solver.Solution, error) {
	f.calls++
	f.req = r
	if f.err != nil {
		return nil, f.err
	}
	return &solver.Solution{URL: r.URL, Status: 200, Title: f.title, UserAgent: solvedUA,
		Headers: map[string]string{"User-Agent": solvedUA, "Accept-Language": "en-US,en;q=0.9"},
		Cookies: []cookiestore.Cookie{{Name: "__ddg2_", Value: "ok", Domain: f.host, Path: "/"}}}, nil
}

func newTestSource(t *testing.T, srv *httptest.Server, dir string, sv solver.Solver) *Source {
	t.Helper()
	d := Deps{Config: &config.Config{AnnasMirrors: []string{srv.URL}}, Dir: dir, Log: logx.Logger("annas")}
	if sv != nil {
		d.Solver = sv
	}
	s, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func userErr(t *testing.T, err error) *model.UserError {
	t.Helper()
	var ue *model.UserError
	if !errors.As(err, &ue) {
		t.Fatalf("want *model.UserError, got %v", err)
	}
	return ue
}

func TestIsChallenge(t *testing.T) {
	ddg := http.Header{"Server": {"ddos-guard"}}
	redirect := http.Header{"Server": {"ddos-guard"}, "Location": {"/search?q=x&check=1"}}
	cases := []struct {
		name   string
		status int
		hdr    http.Header
		body   []byte
		want   bool
	}{
		{"check redirect", 302, redirect, nil, true},
		{"other redirect", 302, http.Header{"Server": {"ddos-guard"}, "Location": {"/md5/x"}}, nil, false},
		{"js challenge", 403, ddg, fixture(t, "ddg_challenge.html"), true},
		{"manual captcha", 200, ddg, fixture(t, "ddg_captcha.html"), true},
		{"search page", 200, ddg, fixture(t, "search.html"), false},
		{"plain 403", 403, ddg, []byte("forbidden"), false},
	}
	for _, c := range cases {
		if got := isChallenge(c.status, c.hdr, c.body); got != c.want {
			t.Errorf("%s: isChallenge = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestChallengeSolvedOnceThenReused(t *testing.T) {
	ddg := &fakeDDG{t: t, accept: true}
	srv := httptest.NewServer(ddg)
	defer srv.Close()
	dir := t.TempDir()
	sv := &fakeSolver{host: "127.0.0.1"}
	s := newTestSource(t, srv, dir, sv)
	ctx := context.Background()

	page, err := s.Search(ctx, model.Query{Q: "三体"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 6 || sv.calls != 1 || sv.req.Session != solverSession {
		t.Fatalf("items=%d solver calls=%d session=%q", len(page.Items), sv.calls, sv.req.Session)
	}
	if !strings.Contains(sv.req.URL, "/search?q=") {
		t.Errorf("solver url = %s", sv.req.URL)
	}
	if _, err := s.Detail(ctx, "173eb3c049cbfeef976b75cc3a50f2db"); err != nil {
		t.Fatal(err)
	}
	if sv.calls != 1 {
		t.Errorf("clearance not reused: solver calls = %d", sv.calls)
	}
	if st := s.Status(ctx); st.State != model.SourceOK {
		t.Errorf("status = %s %v", st.State, st.Message)
	}
	for _, f := range []string{"cookies.json", "browser.json"} {
		if fi, err := os.Stat(filepath.Join(dir, f)); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", f, fi, err)
		}
	}
	// A restart reuses the persisted clearance and User-Agent without solving.
	sv2 := &fakeSolver{host: "127.0.0.1"}
	s2 := newTestSource(t, srv, dir, sv2)
	if _, err := s2.Search(ctx, model.Query{Q: "三体"}); err != nil || sv2.calls != 0 {
		t.Fatalf("after restart: err=%v solver calls=%d", err, sv2.calls)
	}
}

func TestChallengeWithoutSolver(t *testing.T) {
	srv := httptest.NewServer(&fakeDDG{t: t, accept: true})
	defer srv.Close()
	s := newTestSource(t, srv, t.TempDir(), nil)
	_, err := s.Search(context.Background(), model.Query{Q: "x"})
	ue := userErr(t, err)
	if ue.Code != model.CodeUnavailable || ue.Message != needsSetupMsg || ue.Action == nil || ue.Action.Kind != model.ActionSettings {
		t.Fatalf("err = %+v", ue)
	}
	if st := s.Status(context.Background()); st.State != model.SourceNeedsSetup || st.Message == nil || *st.Message != needsSetupMsg {
		t.Errorf("status = %s %v", st.State, st.Message)
	}
}

func TestSolverEndsOnCaptcha(t *testing.T) {
	ddg := &fakeDDG{t: t, accept: true}
	srv := httptest.NewServer(ddg)
	defer srv.Close()
	sv := &fakeSolver{host: "127.0.0.1", title: "DDOS-GUARD"}
	s := newTestSource(t, srv, t.TempDir(), sv)
	_, err := s.Search(context.Background(), model.Query{Q: "x"})
	ue := userErr(t, err)
	if ue.Code != model.CodeSourceVerification || ue.Action == nil || ue.Action.Kind != model.ActionVerify {
		t.Fatalf("err = %+v", ue)
	}
	if sv.calls != 1 || ddg.searches != 1 { // the 302 to ?check=1 is the challenge; no repeat after a failed solve
		t.Errorf("solver calls=%d searches=%d", sv.calls, ddg.searches)
	}
	if st := s.Status(context.Background()); st.State != model.SourceNeedsVerification {
		t.Errorf("status = %s", st.State)
	}
}

func TestStillChallengedAfterSolve(t *testing.T) {
	ddg := &fakeDDG{t: t, accept: false}
	srv := httptest.NewServer(ddg)
	defer srv.Close()
	sv := &fakeSolver{host: "127.0.0.1"}
	s := newTestSource(t, srv, t.TempDir(), sv)
	_, err := s.Search(context.Background(), model.Query{Q: "x"})
	ue := userErr(t, err)
	if ue.Code != model.CodeSourceVerification {
		t.Fatalf("err = %+v", ue)
	}
	if sv.calls != 1 || ddg.searches != 2 { // the request and its single repeat
		t.Errorf("solver calls=%d searches=%d", sv.calls, ddg.searches)
	}
}

func TestSolverError(t *testing.T) {
	srv := httptest.NewServer(&fakeDDG{t: t, accept: true})
	defer srv.Close()
	sv := &fakeSolver{host: "127.0.0.1", err: errors.New("flaresolverr request.get: timeout")}
	s := newTestSource(t, srv, t.TempDir(), sv)
	_, err := s.Search(context.Background(), model.Query{Q: "x"})
	if ue := userErr(t, err); ue.Code != model.CodeSourceVerification || sv.calls != 1 {
		t.Fatalf("err = %+v calls=%d", ue, sv.calls)
	}
}
