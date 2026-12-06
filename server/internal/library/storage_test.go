package library

import (
	"context"
	"image/color"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bookhub/internal/filecache"
	"bookhub/internal/model"
	"bookhub/internal/openlist"
	"bookhub/internal/openlist/openlisttest"
	"bookhub/internal/tasks"
	"bookhub/internal/testutil"
)

// remoteEnv: a manager wired to a fake OpenList whose /115 folder is backed by a temp dir.
func remoteEnv(t *testing.T) (*env, *openlisttest.Server) {
	e := setup(t)
	fake := openlisttest.New(t.TempDir())
	t.Cleanup(fake.Close)
	os.MkdirAll(filepath.Join(fake.Root, "115"), 0o755)
	e.cfg.OpenListURL, e.cfg.OpenListToken = fake.URL, openlisttest.Token
	e.cfg.OpenListPublicURL = "https://files.example.com"
	e.cfg.BaseURL = "https://books.example.com"
	e.m.ol = openlist.New(openlist.Options{URL: fake.URL, PublicURL: e.cfg.OpenListPublicURL, Token: openlisttest.Token})
	return e, fake
}

func (e *env) remoteLibrary(t *testing.T, kind model.Kind, root string) *model.Library {
	t.Helper()
	name, storage := "远程", StorageOpenList
	l, err := e.m.CreateLibrary(e.ctx, LibraryInput{Name: &name, Kind: &kind, RootPath: &root, Storage: &storage}, e.uid)
	if err != nil {
		t.Fatal(err)
	}
	if l.Storage != StorageOpenList || l.Watch {
		t.Fatalf("library: %+v", l)
	}
	tks, _ := e.tm.List(e.ctx, 0, "recent", "scan", 1)
	if tk := e.wait(t, tks[0].ID); tk.Status != model.TaskDone {
		t.Fatalf("scan task: %+v", tk)
	}
	return l
}

func TestOpenListLibrary(t *testing.T) {
	e, fake := remoteEnv(t)
	// a book already in the remote folder is found by the first scan
	if err := testutil.EPUB(filepath.Join(fake.Root, "115", "书库", "书籍", "刘慈欣", "三体.epub"), "三体", "刘慈欣", "zh", "地球往事", 1); err != nil {
		t.Fatal(err)
	}
	l := e.remoteLibrary(t, model.KindEbook, "/115/书库/书籍")
	page, err := e.m.Books(e.ctx, e.uid, BookQuery{Library: "1"})
	if err != nil || page.Total != 1 || page.Items[0].Title != "三体" || page.Items[0].Cover == nil {
		t.Fatalf("scanned books: %v %+v", err, page)
	}
	if fake.Downloads.Load() != 1 {
		t.Fatalf("analysis should fetch the file once, got %d", fake.Downloads.Load())
	}

	// ingest uploads to <root>/<pattern> and keeps the staging file as the cached copy
	stage := e.cfg.Path("staging", "t1", "dl.epub")
	testutil.EPUB(stage, "桃花源记", "陶渊明", "zh", "", 0)
	id, err := e.m.CreateIngestItem(e.ctx, tasks.IngestInput{Origin: "upload", StagingPath: stage, FormatID: "epub"})
	if err != nil {
		t.Fatal(err)
	}
	ids, err := e.m.Approve(e.ctx, e.uid, id, &l.ID, nil)
	if err != nil || len(ids) != 1 {
		t.Fatalf("approve: %v %v", err, ids)
	}
	remote := filepath.Join(fake.Root, "115", "书库", "书籍", "陶渊明", "桃花源记.epub")
	if !exists(remote) || exists(stage) || fake.Puts.Load() != 1 {
		t.Fatalf("upload: remote %v staging %v puts %d", exists(remote), exists(stage), fake.Puts.Load())
	}
	before := fake.Downloads.Load()
	b, _ := e.m.Book(e.ctx, e.uid, ids[0])
	if b.Title != "桃花源记" || len(b.Files) != 1 {
		t.Fatalf("imported book: %+v", b)
	}
	fid := b.Files[0].ID

	// /content comes from the cache (no download: the upload left the copy there)
	f, p, mt, err := e.m.ContentPath(e.ctx, fid)
	if err != nil || mt != "application/epub+zip" || !strings.HasPrefix(p, e.cfg.Path("cache", "files")) || fake.Downloads.Load() != before {
		t.Fatalf("content: %v %s %s downloads %d→%d", err, p, mt, before, fake.Downloads.Load())
	}

	// link: signed public /d/ URL, direct
	link, err := e.m.Link(e.ctx, fid)
	if err != nil {
		t.Fatal(err)
	}
	want := "https://files.example.com/d/115/" + strings.Join([]string{"%E4%B9%A6%E5%BA%93", "%E4%B9%A6%E7%B1%8D", "%E9%99%B6%E6%B8%8A%E6%98%8E", "%E6%A1%83%E8%8A%B1%E6%BA%90%E8%AE%B0.epub"}, "/") +
		"?sign=" + strings.ReplaceAll(openlisttest.Sign("/115/书库/书籍/陶渊明/桃花源记.epub"), ":", "%3A")
	if !link.Direct || link.URL != want || link.Size != f.Size || link.Format != "epub" || link.ETag == "" || link.ExpiresAt != nil {
		t.Fatalf("link: %+v\nwant %s", link, want)
	}
	// the same link on the fake's own host 302s to a UA-bound CDN URL that a client following it can fetch
	u := fake.URL + strings.TrimPrefix(link.URL, "https://files.example.com")
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("User-Agent", "phone/1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("follow link: %v %v", err, resp)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if int64(len(body)) != f.Size {
		t.Fatalf("link body %d bytes, want %d", len(body), f.Size)
	}

	// a cache miss is filled from OpenList
	e.m.dropCached(*f)
	if _, _, _, err := e.m.ContentPath(e.ctx, fid); err != nil || fake.Downloads.Load() != before+2 {
		t.Fatalf("refill: %v downloads %d", err, fake.Downloads.Load())
	}

	// scheduled/manual scan: a vanished remote file is reported missing, a new one imported
	os.Remove(filepath.Join(fake.Root, "115", "书库", "书籍", "刘慈欣", "三体.epub"))
	testutil.EPUB(filepath.Join(fake.Root, "115", "书库", "书籍", "Other", "Book.epub"), "Book", "Jane Doe", "en", "", 0)
	tk, _ := e.m.Scan(e.ctx, l.ID, false, e.uid)
	if tk = e.wait(t, tk.ID); tk.Status != model.TaskDone || !strings.Contains(*tk.Message, "新增 1") || !strings.Contains(*tk.Message, "缺失 1") {
		t.Fatalf("rescan: %+v %v", tk, *tk.Message)
	}

	// delete with files removes the remote file and the cached copy
	if err := e.m.DeleteBook(e.ctx, ids[0], true); err != nil {
		t.Fatal(err)
	}
	if exists(remote) || exists(p) {
		t.Fatalf("delete: remote %v cache %v", exists(remote), exists(p))
	}

	// folder picker lists OpenList folders
	d, err := e.m.Dirs(e.ctx, StorageOpenList, "/115/书库/书籍")
	if err != nil || len(d["dirs"].([]string)) != 3 {
		t.Fatalf("dirs: %v %+v", err, d)
	}
}

func TestLocalLink(t *testing.T) {
	e := setup(t)
	e.cfg.BaseURL = "https://books.example.com"
	testutil.EPUB(filepath.Join(e.root, "a", "A.epub"), "A", "X", "en", "", 0)
	e.library(t, model.KindEbook)
	var fid int64
	e.m.db.QueryRow(`SELECT id FROM book_file`).Scan(&fid)
	link, err := e.m.Link(e.ctx, fid)
	if err != nil || link.Direct || link.URL != "https://books.example.com/api/files/1/content" || link.Format != "epub" || link.ETag == "" {
		t.Fatalf("local link: %v %+v", err, link)
	}
}

func TestMigrateToOpenList(t *testing.T) {
	e, fake := remoteEnv(t)
	testutil.EPUB(filepath.Join(e.root, "刘慈欣", "三体.epub"), "三体", "刘慈欣", "zh", "", 0)
	testutil.CBZ(filepath.Join(e.root, "c", "c - 1.cbz"), "c", 1, 2)
	l := e.library(t, model.KindEbook)
	var bookID int64
	e.m.db.QueryRow(`SELECT book_id FROM book_file WHERE path LIKE '%三体.epub'`).Scan(&bookID)
	if _, err := e.m.db.Exec(`INSERT INTO read_progress (user_id, book_id, book_file_id, locator, percentage, finished, device, updated_at)
		SELECT ?, book_id, id, '{}', 0.5, 0, 't', 0 FROM book_file WHERE book_id = ?`, e.uid, bookID); err != nil {
		t.Fatal(err)
	}
	e.m.Stop()
	var logs []string
	err := MigrateToOpenList(context.Background(), e.cfg, e.m.db, l.ID, "/115/书库/书籍", func(f string, a ...any) { logs = append(logs, f) })
	if err != nil {
		t.Fatal(err)
	}
	if !exists(filepath.Join(fake.Root, "115", "书库", "书籍", "刘慈欣", "三体.epub")) || exists(filepath.Join(e.root, "刘慈欣", "三体.epub")) || exists(filepath.Join(e.root, "刘慈欣")) {
		t.Fatal("files not moved")
	}
	var storage, root, path string
	e.m.db.QueryRow(`SELECT storage, root_path FROM library WHERE id = ?`, l.ID).Scan(&storage, &root)
	e.m.db.QueryRow(`SELECT path FROM book_file WHERE book_id = ?`, bookID).Scan(&path)
	if storage != StorageOpenList || root != "/115/书库/书籍" || path != "/115/书库/书籍/刘慈欣/三体.epub" {
		t.Fatalf("db: %s %s %s", storage, root, path)
	}
	var pct float64
	e.m.db.QueryRow(`SELECT percentage FROM read_progress WHERE book_id = ?`, bookID).Scan(&pct)
	if pct != 0.5 {
		t.Fatalf("progress lost: %v", pct)
	}
	// a rescan of the migrated library keeps the same books (no duplicates, nothing missing)
	tk, _ := e.m.Scan(e.ctx, l.ID, false, e.uid)
	if tk = e.wait(t, tk.ID); tk.Status != model.TaskDone || *tk.Message != "已扫描，没有变化" {
		t.Fatalf("rescan after migrate: %+v %v", tk, *tk.Message)
	}
	// running it again refuses (already remote)
	if err := MigrateToOpenList(context.Background(), e.cfg, e.m.db, l.ID, "/115/x", func(string, ...any) {}); err == nil {
		t.Fatal("second migrate should fail")
	}
}

func TestFileCacheEviction(t *testing.T) {
	c := filecache.New(t.TempDir(), 250)
	fill := func(key string) string {
		p, err := c.Fill(context.Background(), key, key+".epub", 100, func(_ context.Context, w io.Writer) (int64, error) {
			n, err := w.Write(make([]byte, 100))
			return int64(n), err
		})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	a := fill("a")
	fill("b")
	c.Get("a", "a.epub") // a used more recently than b
	fill("c")
	if _, ok := c.Get("b", "b.epub"); ok {
		t.Fatal("b should be evicted")
	}
	if !exists(a) {
		t.Fatal("a evicted although recently used")
	}
	// wrong size fails the fill
	if _, err := c.Fill(context.Background(), "d", "d.epub", 50, func(_ context.Context, w io.Writer) (int64, error) {
		n, err := w.Write(make([]byte, 10))
		return int64(n), err
	}); err == nil {
		t.Fatal("size mismatch accepted")
	}
}

func TestOpenListComicPages(t *testing.T) {
	e, fake := remoteEnv(t)
	testutil.CBZ(filepath.Join(fake.Root, "115", "书库", "漫画", "示例", "示例 - 1.cbz"), "示例", 1, 3)
	os.MkdirAll(filepath.Join(fake.Root, "115", "书库", "漫画", "散页"), 0o755)
	os.WriteFile(filepath.Join(fake.Root, "115", "书库", "漫画", "散页", "001.png"), testutil.PNG(4, 4, color.RGBA{1, 2, 3, 255}), 0o644)
	e.remoteLibrary(t, model.KindComic, "/115/书库/漫画")
	var fid int64
	var n int
	e.m.db.QueryRow(`SELECT COUNT(*), MAX(id) FROM book_file`).Scan(&n, &fid)
	if n != 1 { // the loose image folder is skipped in remote storage
		t.Fatalf("files: %d", n)
	}
	ps, err := e.m.Pages(e.ctx, fid)
	if err != nil || ps.Count != 3 {
		t.Fatalf("pages: %v %+v", err, ps)
	}
	if data, _, err := e.m.Page(e.ctx, fid, 2, 0); err != nil || len(data) == 0 {
		t.Fatalf("page: %v", err)
	}
	if fake.Downloads.Load() != 1 {
		t.Fatalf("pages should read the cached copy, downloads %d", fake.Downloads.Load())
	}
}
