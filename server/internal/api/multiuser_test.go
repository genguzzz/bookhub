package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"bookhub/internal/ai"
	"bookhub/internal/auth"
	"bookhub/internal/config"
	coverstore "bookhub/internal/covers"
	"bookhub/internal/db"
	"bookhub/internal/kosync"
	"bookhub/internal/library"
	"bookhub/internal/logx"
	"bookhub/internal/metadata"
	"bookhub/internal/model"
	"bookhub/internal/opds"
	"bookhub/internal/sources"
	"bookhub/internal/store"
	"bookhub/internal/tasks"
	"bookhub/internal/testutil"
	"bookhub/internal/updates"
)

type rig struct {
	t   *testing.T
	srv *httptest.Server
	s   *Server
}

func newRig(t *testing.T) *rig {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{DataDir: dir, BaseURL: "http://127.0.0.1", DefaultQuota: 200}
	for _, d := range []string{"covers", "cache", "staging", "inbox", "sources"} {
		os.MkdirAll(cfg.Path(d), 0o755)
	}
	d, err := db.Open(cfg.Path("bookhub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := db.Migrate(ctx, d); err != nil {
		t.Fatal(err)
	}
	hub := tasks.NewHub("test")
	src := sources.New(sources.Deps{Config: cfg, Store: store.NewSourceStore(d),
		DataDir:  func(id string) string { p := cfg.Path("sources", id); os.MkdirAll(p, 0o700); return p },
		OnStatus: func(string, model.SourceStatus) {}, Log: logx.Logger("test")})
	tm := tasks.NewManager(cfg, d, hub, src)
	lib := library.NewManager(cfg, d, hub, tm, metadata.NewRegistry(cfg, d), coverstore.New(cfg.Path("covers"), d), src)
	if err := tm.Start(ctx); err != nil {
		t.Fatal(err)
	}
	a := auth.New(d, cfg.DefaultQuota)
	s := &Server{Version: "test", StartedAt: time.Now(), Cfg: cfg, DB: d, Auth: a, Hub: hub, Tasks: tm, Library: lib,
		Meta: metadata.NewRegistry(cfg, d), Sources: src, OPDS: opds.New(cfg, lib), KOSync: kosync.New(d, a),
		Updates: updates.New(cfg.Path("updates"), cfg.BaseURL), AI: ai.New(cfg, d)}
	srv := httptest.NewServer(s.Router())
	t.Cleanup(srv.Close)
	return &rig{t: t, srv: srv, s: s}
}

// call sends a JSON request with a bearer token and decodes the answer into out (may be nil); returns the status.
func (g *rig) call(tok, method, path string, body any, out any) int {
	g.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, g.srv.URL+path, rd)
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		g.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if out != nil && len(data) > 0 {
		json.Unmarshal(data, out)
	}
	return resp.StatusCode
}

type errBody struct {
	Error struct{ Code, Message string } `json:"error"`
}

func (g *rig) wait(id int64) {
	for i := 0; i < 300; i++ {
		t, _ := g.s.Tasks.Get(context.Background(), id)
		if t != nil && (t.Status == model.TaskDone || t.Status == model.TaskFailed) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	g.t.Fatalf("task %d did not finish", id)
}

// The API end to end: register with an invite, an empty library, 404 on book routes outside it, add a store book,
// quota_exceeded, admin routes.
func TestMultiUserRoutes(t *testing.T) {
	g := newRig(t)
	var setup model.LoginResult
	if st := g.call("", "POST", "/api/auth/setup", map[string]string{"username": "admin", "password": "adminpass"}, &setup); st != 200 {
		t.Fatalf("setup %d", st)
	}
	admin := setup.Token
	root := filepath.Join(g.s.Cfg.DataDir, "books")
	testutil.EPUB(filepath.Join(root, "a", "三体.epub"), "三体", "刘慈欣", "zh", "", 0)
	testutil.EPUB(filepath.Join(root, "b", "活着.epub"), "活着", "余华", "zh", "", 0)
	var lib model.Library
	if st := g.call(admin, "POST", "/api/libraries", map[string]any{"name": "书", "kind": "ebook", "rootPath": root, "watch": false}, &lib); st != 200 {
		t.Fatalf("library %d", st)
	}
	var list []model.Task
	g.call(admin, "GET", "/api/tasks?kind=scan", nil, &list)
	g.wait(list[0].ID)
	var books model.Paged[model.BookSummary]
	g.call(admin, "GET", "/api/books?sort=title", nil, &books)
	if books.Total != 2 {
		t.Fatalf("admin books: %+v", books)
	}
	book, other := books.Items[1].ID, books.Items[0].ID // the Three-Body title (pinyin "santi") sorts after the "To Live" title ("huozhe")

	// invites (admin only) and registration
	var state map[string]any
	g.call("", "GET", "/api/auth/state", nil, &state)
	if state["registration"] != "invite" {
		t.Fatalf("auth state: %+v", state)
	}
	var invites []auth.Invite
	if st := g.call(admin, "POST", "/api/admin/invites", map[string]any{"count": 1, "quota": 1, "note": "测试"}, &invites); st != 200 || len(invites) != 1 {
		t.Fatalf("invites %d %+v", st, invites)
	}
	var reg model.LoginResult
	if st := g.call("", "POST", "/api/auth/register", map[string]string{"email": "ann@example.com", "password": "password1", "inviteCode": invites[0].Code}, &reg); st != 200 {
		t.Fatalf("register %d", st)
	}
	ann := reg.Token
	var eb errBody
	if st := g.call("", "POST", "/api/auth/register", map[string]string{"email": "bea@example.com", "password": "password1", "inviteCode": invites[0].Code}, &eb); st != 400 || eb.Error.Code != "invite_invalid" {
		t.Fatalf("used invite: %d %+v", st, eb)
	}
	if st := g.call("", "POST", "/api/auth/login", map[string]string{"username": "ann@example.com", "password": "password1"}, nil); st != 200 {
		t.Fatalf("login by email: %d", st)
	}
	var me model.Me
	g.call(ann, "GET", "/api/me", nil, &me)
	if me.Email == nil || *me.Email != "ann@example.com" || me.Quota.Limit == nil || *me.Quota.Limit != 1 || me.Quota.Used != 0 {
		t.Fatalf("me: %+v", me)
	}
	if st := g.call(ann, "GET", "/api/admin/users", nil, nil); st != 403 {
		t.Fatalf("admin route for a user: %d", st)
	}

	// an empty library; every book route answers 404
	g.call(ann, "GET", "/api/books", nil, &books)
	if books.Total != 0 {
		t.Fatalf("ann's books: %+v", books)
	}
	var b model.Book
	g.call(admin, "GET", fmt.Sprintf("/api/books/%d", book), nil, &b)
	fileID, coverURL := b.Files[0].ID, b.Cover.URL
	for _, p := range []string{fmt.Sprintf("/api/books/%d", book), fmt.Sprintf("/api/books/%d/reading", book), fmt.Sprintf("/api/books/%d/annotations", book),
		fmt.Sprintf("/api/books/%d/progress", book), fmt.Sprintf("/api/files/%d/content", fileID), fmt.Sprintf("/api/files/%d/link", fileID), coverURL} {
		if st := g.call(ann, "GET", p, nil, nil); st != 404 {
			t.Errorf("GET %s for a non-member: %d", p, st)
		}
	}
	if st := g.call(ann, "PUT", fmt.Sprintf("/api/books/%d/progress", book), map[string]any{"fileId": fileID, "locator": map[string]any{"type": "cfi", "cfi": "x", "fraction": 0.1}, "percentage": 0.1, "device": "t", "updatedAt": time.Now()}, nil); st != 404 {
		t.Errorf("progress write for a non-member: %d", st)
	}
	if st := g.call(ann, "POST", "/api/shares", map[string]any{"kind": "book", "targetId": book}, nil); st != 404 {
		t.Errorf("share of a non-member book: %d", st)
	}
	if st := g.call(ann, "DELETE", fmt.Sprintf("/api/books/%d", book), nil, nil); st != 403 {
		t.Errorf("trash by a user: %d", st)
	}

	// add a store book, then the quota (1 work) is full
	var added struct {
		Added int         `json:"added"`
		Quota model.Quota `json:"quota"`
	}
	if st := g.call(ann, "POST", "/api/me/library", map[string]any{"bookIds": []int64{book}}, &added); st != 200 || added.Added != 1 || added.Quota.Used != 1 {
		t.Fatalf("add: %d %+v", st, added)
	}
	if st := g.call(ann, "GET", fmt.Sprintf("/api/books/%d/reading", book), nil, nil); st != 200 {
		t.Fatalf("reading after add: %d", st)
	}
	if st := g.call(ann, "GET", coverURL, nil, nil); st != 200 {
		t.Fatalf("cover after add: %d", st)
	}
	if st := g.call(ann, "POST", "/api/me/library", map[string]any{"bookIds": []int64{other}}, &eb); st != 409 || eb.Error.Code != "quota_exceeded" {
		t.Fatalf("quota: %d %+v", st, eb)
	}
	// editing shared store data is admin-only, even for a member of the book
	edits := []struct {
		method, path string
		body         any
	}{
		{"PATCH", fmt.Sprintf("/api/books/%d", book), map[string]any{"title": "x"}},
		{"PUT", fmt.Sprintf("/api/books/%d/cover", book), map[string]any{"url": "https://example.com/c.jpg"}},
		{"DELETE", fmt.Sprintf("/api/books/%d/cover", book), nil},
		{"POST", fmt.Sprintf("/api/books/%d/metadata/search", book), map[string]any{}},
		{"POST", fmt.Sprintf("/api/books/%d/metadata/apply", book), map[string]any{"provider": "x", "candidateId": "y", "fields": []string{"title"}}},
		{"POST", fmt.Sprintf("/api/books/%d/refresh", book), nil},
	}
	edits = append(edits, []struct {
		method, path string
		body         any
	}{
		{"PATCH", "/api/series/1", map[string]any{"name": "x"}},
		{"PUT", "/api/series/1/relations", map[string]any{"relatedId": 2, "kind": "sequel"}},
		{"DELETE", "/api/series/1/relations/2", nil},
	}...)
	for _, e := range edits {
		if st := g.call(ann, e.method, e.path, e.body, &eb); st != 403 || eb.Error.Code != "forbidden" {
			t.Errorf("%s %s by a user: %d %+v", e.method, e.path, st, eb)
		}
	}
	if st := g.call(admin, "PATCH", fmt.Sprintf("/api/books/%d", book), map[string]any{"subtitle": "副标题"}, nil); st != 200 {
		t.Errorf("book edit by an admin: %d", st)
	}
	var removed struct {
		Removed int         `json:"removed"`
		Quota   model.Quota `json:"quota"`
	}
	if st := g.call(ann, "DELETE", fmt.Sprintf("/api/me/library/books/%d", book), nil, &removed); st != 200 || removed.Removed != 1 || removed.Quota.Used != 0 {
		t.Fatalf("remove: %d %+v", st, removed)
	}

	// admin console
	var users []auth.AdminUser
	g.call(admin, "GET", "/api/admin/users", nil, &users)
	if len(users) != 2 || users[1].Invite == nil || users[1].Invite.Code != invites[0].Code {
		t.Fatalf("admin users: %+v", users)
	}
	var patched auth.AdminUser
	if st := g.call(admin, "PATCH", fmt.Sprintf("/api/admin/users/%d", users[1].ID), map[string]any{"quota": nil}, &patched); st != 200 || patched.Quota.Limit != nil {
		t.Fatalf("unlimited: %d %+v", st, patched)
	}
	if st := g.call(admin, "PATCH", fmt.Sprintf("/api/admin/users/%d", users[1].ID), map[string]any{"disabled": true}, nil); st != 200 {
		t.Fatalf("disable: %d", st)
	}
	if st := g.call(ann, "GET", "/api/me", nil, nil); st != 401 {
		t.Fatalf("a disabled user's token: %d", st)
	}
	if st := g.call("", "POST", "/api/auth/login", map[string]string{"username": "ann", "password": "password1"}, &eb); st != 403 || eb.Error.Code != "account_disabled" {
		t.Fatalf("disabled login: %d %+v", st, eb)
	}
	var stats auth.Stats
	if st := g.call(admin, "GET", "/api/admin/stats", nil, &stats); st != 200 || stats.Users != 2 || stats.StoreBooks != 2 || len(stats.Daily) != 30 {
		t.Fatalf("stats: %d %+v", st, stats)
	}
	var inv []auth.Invite
	g.call(admin, "GET", "/api/admin/invites", nil, &inv)
	if len(inv) != 1 || inv[0].Status != "used" || len(inv[0].Users) != 1 {
		t.Fatalf("invite list: %+v", inv)
	}
	if st := g.call(admin, "DELETE", fmt.Sprintf("/api/admin/users/%d", users[0].ID), nil, nil); st != 400 {
		t.Fatalf("delete yourself: %d", st)
	}
}
