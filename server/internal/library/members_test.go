package library

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bookhub/internal/db"
	"bookhub/internal/model"
	"bookhub/internal/tasks"
	"bookhub/internal/testutil"
)

// addUser inserts a non-admin user with a quota (nil = unlimited).
func (e *env) addUser(t *testing.T, name string, quota *int) int64 {
	t.Helper()
	res, err := e.m.db.Exec(`INSERT INTO user (name, password_hash, role, book_quota, created_at) VALUES (?, 'x', 'user', ?, 0)`, name, quota)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

// threeBooks: the Three-Body book and its sequel in one series, and The Second Book alone; the admin's scan adds them to the
// admin's library only.
func threeBooks(t *testing.T, e *env) (santi, santi2, second, series int64) {
	t.Helper()
	testutil.EPUB(filepath.Join(e.root, "刘慈欣", "三体.epub"), "三体", "刘慈欣", "zh", "地球往事", 1)
	testutil.EPUB(filepath.Join(e.root, "刘慈欣", "三体II.epub"), "三体II", "刘慈欣", "zh", "地球往事", 2)
	testutil.EPUB(filepath.Join(e.root, "Other", "Book Two.epub"), "The Second Book", "Jane Doe", "en", "", 0)
	e.library(t, model.KindEbook)
	page, err := e.m.Books(e.ctx, e.uid, BookQuery{Sort: "title"})
	if err != nil || page.Total != 3 {
		t.Fatalf("admin books: %v %+v", err, page)
	}
	for _, b := range page.Items {
		switch b.Title {
		case "三体":
			santi, series = b.ID, b.Series.ID
		case "三体II":
			santi2 = b.ID
		case "The Second Book":
			second = b.ID
		}
	}
	return
}

// Every list and detail route filters by the caller's personal library: two users with disjoint and shared books.
func TestMembershipFiltering(t *testing.T) {
	e := setup(t)
	santi, santi2, second, series := threeBooks(t, e)
	bob := e.addUser(t, "bob", nil)

	// an empty library: nothing anywhere
	if p, _ := e.m.Books(e.ctx, bob, BookQuery{}); p.Total != 0 {
		t.Fatalf("bob books: %+v", p)
	}
	if w, _ := e.m.Works(e.ctx, bob, WorkQuery{}); w.Total != 0 {
		t.Fatalf("bob works: %+v", w)
	}
	if s, _ := e.m.SeriesList(e.ctx, bob, SeriesQuery{}); s.Total != 0 {
		t.Fatalf("bob series: %+v", s)
	}
	if res, _ := e.m.Search(e.ctx, bob, "三体", "", "", 20); len(res.Books)+len(res.Series)+len(res.Persons) != 0 {
		t.Fatalf("bob search: %+v", res)
	}
	if p, _ := e.m.Persons(e.ctx, bob, "", "", 0, 50); p.Total != 0 {
		t.Fatalf("bob persons: %+v", p)
	}
	if tg, _ := e.m.Tags(e.ctx, bob); len(tg) != 0 {
		t.Fatalf("bob tags: %+v", tg)
	}
	if g, _ := e.m.Genres(e.ctx, bob, ""); len(g) != 0 {
		t.Fatalf("bob genres: %+v", g)
	}
	h, _ := e.m.Home(e.ctx, bob)
	if len(h.Recent)+len(h.RecentlyAdded)+len(h.RecentSeries)+len(h.ContinueReading) != 0 || h.Libraries[0].BookCount != 0 {
		t.Fatalf("bob home: %+v", h)
	}
	if _, err := e.m.Book(e.ctx, bob, santi); code(err) != model.CodeNotFound {
		t.Fatalf("bob opens a book outside his library: %v", err)
	}
	if _, err := e.m.Series(e.ctx, bob, series); code(err) != model.CodeNotFound {
		t.Fatalf("bob opens a series outside his library: %v", err)
	}
	var personID int64
	e.m.db.QueryRow(`SELECT id FROM person WHERE name = '刘慈欣'`).Scan(&personID)
	if _, err := e.m.Person(e.ctx, bob, personID); code(err) != model.CodeNotFound {
		t.Fatalf("bob opens a person outside his library: %v", err)
	}
	var fileID, coverID int64
	e.m.db.QueryRow(`SELECT f.id, b.cover_id FROM book_file f JOIN book b ON b.id = f.book_id WHERE b.id = ?`, santi).Scan(&fileID, &coverID)
	if code(e.m.RequireFile(e.ctx, bob, fileID)) != model.CodeNotFound || code(e.m.RequireCover(e.ctx, bob, coverID)) != model.CodeNotFound {
		t.Fatal("bob reaches a file or cover outside his library")
	}
	if _, err := e.m.CreateShare(e.ctx, bob, ShareInput{Kind: "book", TargetID: santi}); code(err) != model.CodeNotFound {
		t.Fatalf("bob shares a book outside his library: %v", err)
	}

	// one book of the series: the series shows only that book
	if n, err := e.m.AddToLibrary(e.ctx, bob, []int64{santi2}); err != nil || n != 1 {
		t.Fatalf("add: %d %v", n, err)
	}
	s, err := e.m.Series(e.ctx, bob, series)
	if err != nil || len(s.Books) != 1 || s.Books[0].ID != santi2 || s.BookCount != 1 {
		t.Fatalf("bob's series: %v %+v", err, s)
	}
	if res, _ := e.m.Search(e.ctx, bob, "三体", "", "", 20); len(res.Books) != 1 || res.Books[0].ID != santi2 {
		t.Fatalf("bob search after add: %+v", res.Books)
	}
	if w, _ := e.m.Works(e.ctx, bob, WorkQuery{}); w.Total != 1 || w.Items[0].Series == nil {
		t.Fatalf("bob works after add: %+v", w)
	}
	if p, _ := e.m.Persons(e.ctx, bob, "", "", 0, 50); p.Total != 1 || p.Items[0].BookCount != 1 {
		t.Fatalf("bob persons after add: %+v", p)
	}
	var cover2 int64
	e.m.db.QueryRow(`SELECT cover_id FROM book WHERE id = ?`, santi2).Scan(&cover2)
	if err := e.m.RequireCover(e.ctx, bob, cover2); err != nil {
		t.Fatalf("bob cannot see the cover of his own book: %v", err)
	}
	h, _ = e.m.Home(e.ctx, bob)
	if len(h.Recent) != 1 || h.Libraries[0].BookCount != 1 {
		t.Fatalf("bob home after add: %+v", h.Recent)
	}

	// shared and disjoint: carol has the Three-Body sequel too and The Second Book alone
	carol := e.addUser(t, "carol", nil)
	e.m.AddToLibrary(e.ctx, carol, []int64{santi2, second})
	if p, _ := e.m.Books(e.ctx, carol, BookQuery{}); p.Total != 2 {
		t.Fatalf("carol: %+v", p)
	}
	if p, _ := e.m.Books(e.ctx, bob, BookQuery{}); p.Total != 1 {
		t.Fatalf("bob after carol: %+v", p)
	}

	// a collection shared by carol shows each user only their books of it
	shared := true
	name := "共享"
	c, err := e.m.CreateCollection(e.ctx, carol, CollectionInput{Name: &name, Shared: &shared})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.m.AddToCollection(e.ctx, carol, c.ID, []int64{santi2, second, santi}); err != nil {
		t.Fatal(err)
	}
	cols, _ := e.m.Collections(e.ctx, bob)
	if len(cols) != 1 || cols[0].BookCount != 1 {
		t.Fatalf("bob's view of the shared list: %+v", cols)
	}
	cols, _ = e.m.Collections(e.ctx, carol)
	if cols[0].BookCount != 2 {
		t.Fatalf("carol's list holds a book outside her library: %+v", cols[0])
	}

	// removing keeps progress: adding back restores it
	var f2 int64
	e.m.db.QueryRow(`SELECT id FROM book_file WHERE book_id = ?`, santi2).Scan(&f2)
	if _, err := e.m.SaveProgress(e.ctx, bob, santi2, ProgressPut{FileID: f2, Locator: json.RawMessage(`{"type":"cfi","cfi":"x","fraction":0.4}`), Percentage: 0.4, Device: "t", UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if n, err := e.m.RemoveFromLibrary(e.ctx, bob, []int64{santi2}); err != nil || n != 1 {
		t.Fatalf("remove: %d %v", n, err)
	}
	if _, err := e.m.RemoveFromLibrary(e.ctx, bob, []int64{santi2}); code(err) != model.CodeNotFound {
		t.Fatalf("second remove: %v", err)
	}
	if h, _ := e.m.Home(e.ctx, bob); len(h.ContinueReading) != 0 {
		t.Fatal("a removed book is still in Continue reading")
	}
	e.m.AddSeriesToLibrary(e.ctx, bob, series)
	b, err := e.m.Book(e.ctx, bob, santi2)
	if err != nil || b.Progress == nil || b.Progress.Percentage != 0.4 {
		t.Fatalf("progress not restored: %v %+v", err, b)
	}
	if s, _ := e.m.Series(e.ctx, bob, series); len(s.Books) != 2 {
		t.Fatalf("series add: %+v", s.Books)
	}
}

// The quota counts works: a series once; the admin is unlimited; a download checks for room first.
func TestQuota(t *testing.T) {
	e := setup(t)
	santi, santi2, second, _ := threeBooks(t, e)
	two := 1
	dan := e.addUser(t, "dan", &two)
	if _, err := e.m.AddToLibrary(e.ctx, dan, []int64{santi}); err != nil {
		t.Fatal(err)
	}
	// another volume of the series adds no work: allowed at the limit
	if _, err := e.m.AddToLibrary(e.ctx, dan, []int64{santi2}); err != nil {
		t.Fatalf("second volume: %v", err)
	}
	q, _ := e.m.Quota(e.ctx, dan)
	if q.Used != 1 || q.Limit == nil || *q.Limit != 1 {
		t.Fatalf("quota: %+v", q)
	}
	_, err := e.m.AddToLibrary(e.ctx, dan, []int64{second})
	if ue := model.AsUserError(err); ue.Code != model.CodeQuotaExceeded || ue.HTTPStatus() != 409 || !strings.Contains(ue.Message, "最多 1 部作品") {
		t.Fatalf("over quota: %v", err)
	}
	if code(e.m.CheckRoom(e.ctx, dan, "sample", "x")) != model.CodeQuotaExceeded {
		t.Fatal("a download past the quota is not refused")
	}
	if code(e.m.NeedRoom(e.ctx, dan, 1)) != model.CodeQuotaExceeded {
		t.Fatal("an upload past the quota is not refused")
	}
	// admin: NULL quota
	q, _ = e.m.Quota(e.ctx, e.uid)
	if q.Limit != nil || q.Used != 2 {
		t.Fatalf("admin quota: %+v", q)
	}
	if err := e.m.CheckRoom(e.ctx, e.uid, "sample", "x"); err != nil {
		t.Fatal(err)
	}
}

// Downloading an item the store already has adds the membership: the task finishes at once with the store step;
// the quota still applies.
func TestStoreMatchDownload(t *testing.T) {
	e := setup(t)
	e.library(t, model.KindEbook)
	testutil.EPUB(e.cfg.Path("sample", "books", "桃花源记.epub"), "桃花源记", "陶渊明", "zh", "", 0)
	src, ok := e.m.sources.Get("sample")
	if !ok {
		t.Skip("sample source not registered")
	}
	page, err := src.Search(e.ctx, model.Query{Q: "桃花源", Page: 1})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("sample: %v %+v", err, page)
	}
	item := page.Items[0].ID
	d, _ := src.Detail(e.ctx, item)
	req := model.DownloadRequest{SourceID: "sample", ItemID: item, VariantID: d.Variants[0].ID, Title: "桃花源记"}
	first := e.wait(t, mustTask(t)(e.tm.SubmitDownload(e.ctx, e.uid, req)).ID)
	if first.Status != model.TaskDone || len(first.Result.BookIDs) != 1 {
		t.Fatalf("admin download: %+v", first)
	}
	book := first.Result.BookIDs[0]

	erin := e.addUser(t, "erin", nil)
	it := &model.SourceItem{SourceID: "sample", ID: item}
	lib, st := e.m.SplitMatch(e.ctx, erin, e.m.StoreMatch(e.ctx, it))
	if lib != nil || st == nil || st.BookID == nil || *st.BookID != book || st.Title != "桃花源记" {
		t.Fatalf("inStore for erin: %+v %+v", lib, st)
	}
	lib, st = e.m.SplitMatch(e.ctx, e.uid, e.m.StoreMatch(e.ctx, it))
	if lib == nil || st != nil {
		t.Fatalf("inLibrary for the admin: %+v %+v", lib, st)
	}

	tk, err := e.tm.SubmitDownload(e.ctx, erin, req)
	if err != nil {
		t.Fatal(err)
	}
	if tk.Status != model.TaskDone || len(tk.Steps) != 1 || tk.Steps[0].Label != "已在服务器，已加入书库" || tk.Result.BookIDs[0] != book {
		t.Fatalf("instant task: %+v", tk)
	}
	if !e.m.IsMember(e.ctx, erin, book) {
		t.Fatal("erin did not get the book")
	}
	var files int
	e.m.db.QueryRow(`SELECT COUNT(*) FROM book_file`).Scan(&files)
	if files != 1 {
		t.Fatalf("a second copy was stored: %d files", files)
	}

	// a full library: the store match is refused with quota_exceeded before anything happens
	zero := 0
	full := e.addUser(t, "full", &zero)
	if _, err := e.tm.SubmitDownload(e.ctx, full, req); code(err) != model.CodeQuotaExceeded {
		t.Fatalf("full library: %v", err)
	}
	// a fresh download is refused too
	testutil.EPUB(e.cfg.Path("sample", "books", "归去来兮辞.epub"), "归去来兮辞", "陶渊明", "zh", "", 0)
	page, _ = src.Search(e.ctx, model.Query{Q: "归去来", Page: 1})
	d2, _ := src.Detail(e.ctx, page.Items[0].ID)
	if _, err := e.tm.SubmitDownload(e.ctx, full, model.DownloadRequest{SourceID: "sample", ItemID: page.Items[0].ID, VariantID: d2.Variants[0].ID}); code(err) != model.CodeQuotaExceeded {
		t.Fatalf("full library, new download: %v", err)
	}
	// the downloader gets the new book, nobody else
	tk2 := e.wait(t, mustTask(t)(e.tm.SubmitDownload(e.ctx, erin, model.DownloadRequest{SourceID: "sample", ItemID: page.Items[0].ID, VariantID: d2.Variants[0].ID})).ID)
	if tk2.Status != model.TaskDone || len(tk2.Result.BookIDs) != 1 {
		t.Fatalf("erin's download: %+v %+v", tk2, tk2.Error)
	}
	if !e.m.IsMember(e.ctx, erin, tk2.Result.BookIDs[0]) || e.m.IsMember(e.ctx, e.uid, tk2.Result.BookIDs[0]) {
		t.Fatal("a download must join only the downloader's library")
	}
	// tasks are per user
	if list, _ := e.tm.List(e.ctx, erin, "recent", "", 50); len(list) != 2 {
		t.Fatalf("erin's tasks: %d", len(list))
	}
	if _, err := e.tm.GetFor(e.ctx, first.ID, erin, false); code(err) != model.CodeNotFound {
		t.Fatalf("erin sees the admin's task: %v", err)
	}
}

func mustTask(t *testing.T) func(*model.Task, error) *model.Task {
	return func(tk *model.Task, err error) *model.Task {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return tk
	}
}

// sse subscribes to the hub as a user and collects the library.changed events it receives.
func sse(t *testing.T, hub *tasks.Hub, userID int64, admin bool) (<-chan map[string]any, func()) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hub.ServeSSE(w, r, userID, admin) }))
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan map[string]any, 32)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			line := sc.Text()
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			var ev map[string]any
			if json.Unmarshal([]byte(line[6:]), &ev) == nil && ev["type"] == "library.changed" {
				out <- ev
			}
		}
	}()
	return out, func() { cancel(); resp.Body.Close(); srv.Close() }
}

func idsOf(v any) []int64 {
	var out []int64
	for _, x := range v.([]any) {
		out = append(out, int64(x.(float64)))
	}
	return out
}

// SSE privacy: library.changed reaches a user only with the books they have; admins get every event.
func TestEventPrivacy(t *testing.T) {
	e := setup(t)
	santi, _, second, _ := threeBooks(t, e)
	fay := e.addUser(t, "fay", nil)
	e.m.AddToLibrary(e.ctx, fay, []int64{second})
	userEv, stopUser := sse(t, e.m.hub, fay, false)
	defer stopUser()
	adminEv, stopAdmin := sse(t, e.m.hub, e.uid, true)
	defer stopAdmin()
	time.Sleep(50 * time.Millisecond) // both subscribed

	e.m.publishChanged(e.ctx, 1, []int64{santi, second}, nil, "updated")
	e.m.publishChanged(e.ctx, 1, []int64{santi}, nil, "updated")
	got := func(ch <-chan map[string]any) []map[string]any {
		var list []map[string]any
		deadline := time.After(500 * time.Millisecond)
		for {
			select {
			case ev := <-ch:
				list = append(list, ev)
			case <-deadline:
				return list
			}
		}
	}
	u := got(userEv)
	if len(u) != 1 || len(idsOf(u[0]["bookIds"])) != 1 || idsOf(u[0]["bookIds"])[0] != second {
		t.Fatalf("fay's events: %+v", u)
	}
	if a := got(adminEv); len(a) != 2 || len(idsOf(a[0]["bookIds"])) != 2 {
		t.Fatalf("admin's events: %+v", a)
	}
}

// Migration 0007 gives every existing user every non-deleted book, admins no quota and other users the default.
func TestMigrationGivesExistingBooks(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	// apply up to 0006 by marking 0007 as done, add data, then let 0007 run
	if _, err := d.Exec(`CREATE TABLE schema_migrations (name TEXT PRIMARY KEY, applied_at INTEGER NOT NULL); INSERT INTO schema_migrations VALUES ('0007_multiuser.sql', 0)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, d); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO user (id, name, password_hash, role, created_at) VALUES (1, 'admin', 'x', 'admin', 0), (2, 'reader', 'x', 'user', 0)`,
		`INSERT INTO library (id, name, kind, root_path, created_at) VALUES (1, 'l', 'ebook', '/x', 0)`,
		`INSERT INTO book (id, library_id, kind, title, sort_title, added_at, updated_at) VALUES (1, 1, 'ebook', 'a', 'a', 5, 5), (2, 1, 'ebook', 'b', 'b', 6, 6)`,
		`INSERT INTO book (id, library_id, kind, title, sort_title, added_at, updated_at, deleted_at) VALUES (3, 1, 'ebook', 'c', 'c', 7, 7, 8)`,
		`DELETE FROM schema_migrations WHERE name = '0007_multiuser.sql'`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := db.Migrate(ctx, d); err != nil {
		t.Fatal(err)
	}
	var n int
	d.QueryRow(`SELECT COUNT(*) FROM user_book`).Scan(&n)
	if n != 4 {
		t.Fatalf("memberships: %d, want 4 (2 users × 2 live books)", n)
	}
	var adminQ, readerQ sql.NullInt64
	d.QueryRow(`SELECT book_quota FROM user WHERE id = 1`).Scan(&adminQ)
	d.QueryRow(`SELECT book_quota FROM user WHERE id = 2`).Scan(&readerQ)
	if adminQ.Valid || !readerQ.Valid || readerQ.Int64 != 200 {
		t.Fatalf("quotas: admin %v reader %v", adminQ, readerQ)
	}
}
