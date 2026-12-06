package library

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"bookhub/internal/config"
	"bookhub/internal/covers"
	"bookhub/internal/db"
	"bookhub/internal/logx"
	"bookhub/internal/metadata"
	"bookhub/internal/model"
	"bookhub/internal/sources"
	"bookhub/internal/store"
	"bookhub/internal/tasks"
	"bookhub/internal/testutil"
)

type env struct {
	m    *Manager
	tm   *tasks.Manager
	cfg  *config.Config
	ctx  context.Context
	root string
	uid  int64
}

func setup(t *testing.T) *env { return setupWith(t, nil) }

// setupWith lets a test set configuration before the sources and tasks are built.
func setupWith(t *testing.T, conf func(*config.Config)) *env {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{DataDir: dir}
	if conf != nil {
		conf(cfg)
	}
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
	res, err := d.Exec(`INSERT INTO user (name, password_hash, role, created_at) VALUES ('u', 'x', 'admin', 0)`)
	if err != nil {
		t.Fatal(err)
	}
	uid, _ := res.LastInsertId()
	hub := tasks.NewHub("test")
	src := sources.New(sources.Deps{Config: cfg, Store: store.NewSourceStore(d),
		DataDir:  func(id string) string { p := cfg.Path("sources", id); os.MkdirAll(p, 0o700); return p },
		OnStatus: func(string, model.SourceStatus) {}, Log: logx.Logger("test")})
	tm := tasks.NewManager(cfg, d, hub, src)
	m := NewManager(cfg, d, hub, tm, metadata.NewRegistry(cfg, d), covers.New(cfg.Path("covers"), d), src)
	if err := tm.Start(ctx); err != nil {
		t.Fatal(err)
	}
	m.ctx = ctx
	root := filepath.Join(dir, "books")
	os.MkdirAll(root, 0o755)
	return &env{m: m, tm: tm, cfg: cfg, ctx: ctx, root: root, uid: uid}
}

func (e *env) wait(t *testing.T, id int64) *model.Task {
	t.Helper()
	for i := 0; i < 200; i++ {
		tk, err := e.tm.Get(e.ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if tk.Status == model.TaskDone || tk.Status == model.TaskFailed || tk.Status == model.TaskCanceled {
			return tk
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("task %d did not finish", id)
	return nil
}

func (e *env) library(t *testing.T, kind model.Kind) *model.Library {
	t.Helper()
	name, watch := "书", false
	l, err := e.m.CreateLibrary(e.ctx, LibraryInput{Name: &name, Kind: &kind, RootPath: &e.root, Watch: &watch}, e.uid)
	if err != nil {
		t.Fatal(err)
	}
	tasks, _ := e.tm.List(e.ctx, 0, "recent", "scan", 1)
	e.wait(t, tasks[0].ID)
	return l
}

func (e *env) search(t *testing.T, q string) []string {
	t.Helper()
	res, err := e.m.Search(e.ctx, e.uid, q, "", "", 20)
	if err != nil {
		t.Fatalf("search %q: %v", q, err)
	}
	var out []string
	for _, b := range res.Books {
		out = append(out, b.Title)
	}
	return out
}

func TestScanSearchMoveMissing(t *testing.T) {
	e := setup(t)
	testutil.EPUB(filepath.Join(e.root, "刘慈欣", "三体.epub"), "三体", "刘慈欣", "zh", "地球往事", 1)
	testutil.EPUB(filepath.Join(e.root, "刘慈欣", "三体II 黑暗森林.epub"), "三体II·黑暗森林", "刘慈欣", "zh", "地球往事", 2)
	testutil.EPUB(filepath.Join(e.root, "Other", "Book Two.epub"), "The Second Book", "Jane Doe", "en", "", 0)
	l := e.library(t, model.KindEbook)

	page, err := e.m.Books(e.ctx, e.uid, BookQuery{Library: "1", Sort: "title"})
	if err != nil || page.Total != 3 {
		t.Fatalf("books: %v %+v", err, page)
	}
	if page.Items[0].Title != "三体" || page.Items[0].Cover == nil || page.Items[0].Series == nil || page.Items[0].Series.Name != "地球往事" {
		t.Fatalf("first by pinyin sort: %+v", page.Items[0])
	}
	for q, want := range map[string]int{
		"三体": 2, "黑暗森林": 1, "santi": 2, "st": 2, "liucixin": 2, "地球往事": 2, "second": 1, "jane": 1, "科幻": 3, "不存在的书": 0,
	} {
		if got := e.search(t, q); len(got) != want {
			t.Errorf("search %q: got %v, want %d results", q, got, want)
		}
	}
	lib, _ := e.m.Library(e.ctx, l.ID)
	if lib.BookCount != 3 || lib.SeriesCount != 1 {
		t.Fatalf("counts: %+v", lib)
	}

	// edit + lock survives a full rescan
	title := "三体（典藏版）"
	if _, err := e.m.UpdateBook(e.ctx, e.uid, page.Items[0].ID, BookPatch{Title: &title}, map[string]json.RawMessage{"title": nil}); err != nil {
		t.Fatal(err)
	}
	tk, _ := e.m.Scan(e.ctx, l.ID, true, e.uid)
	e.wait(t, tk.ID)
	b, _ := e.m.Book(e.ctx, e.uid, page.Items[0].ID)
	if b.Title != title || len(b.LockedFields) != 1 {
		t.Fatalf("locked title lost: %q %v", b.Title, b.LockedFields)
	}

	// move: same book row, new path
	id := page.Items[0].ID
	os.MkdirAll(filepath.Join(e.root, "科幻"), 0o755)
	if err := os.Rename(filepath.Join(e.root, "刘慈欣", "三体.epub"), filepath.Join(e.root, "科幻", "三体.epub")); err != nil {
		t.Fatal(err)
	}
	res, err := e.m.scanDir(e.ctx, mustLib(t, e, l.ID), "", false, false, nil)
	if err != nil || res.moved != 1 || len(res.removed) != 0 {
		t.Fatalf("move: %v %+v", err, res)
	}
	b, _ = e.m.Book(e.ctx, e.uid, id)
	if b.Files[0].Path != filepath.Join("科幻", "三体.epub") || b.Status != "ok" {
		t.Fatalf("moved file: %+v", b.Files[0])
	}

	// missing: book goes to the trash
	os.Remove(filepath.Join(e.root, "Other", "Book Two.epub"))
	res, _ = e.m.scanDir(e.ctx, mustLib(t, e, l.ID), filepath.Join(e.root, "Other"), false, false, nil)
	if len(res.removed) != 1 {
		t.Fatalf("missing: %+v", res)
	}
	trash, _ := e.m.Trash(e.ctx, e.uid, 0, 10)
	if trash.Total != 1 || trash.Items[0].Status != "missing" {
		t.Fatalf("trash: %+v", trash)
	}
	if got := e.search(t, "second"); len(got) != 0 {
		t.Fatalf("trashed book still searchable: %v", got)
	}
}

func mustLib(t *testing.T, e *env, id int64) *libRow {
	l, err := e.m.libraryRow(e.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestComicSeriesAndPages(t *testing.T) {
	e := setup(t)
	testutil.CBZ(filepath.Join(e.root, "示例", "示例 - 2.cbz"), "示例", 2, 3)
	testutil.CBZ(filepath.Join(e.root, "示例", "示例 - 1.cbz"), "示例", 1, 12)
	l := e.library(t, model.KindComic)
	sl, err := e.m.SeriesList(e.ctx, e.uid, SeriesQuery{Library: "1"})
	if err != nil || sl.Total != 1 {
		t.Fatalf("series: %v %+v", err, sl)
	}
	s, _ := e.m.Series(e.ctx, e.uid, sl.Items[0].ID)
	if len(s.Books) != 2 || *s.Books[0].Series.Index != 1 || s.Cover == nil {
		t.Fatalf("series books: %+v", s)
	}
	b, _ := e.m.Book(e.ctx, e.uid, s.Books[0].ID)
	if b.ReadingDirection != "rtl" || b.Files[0].Engine != "comic" {
		t.Fatalf("comic book: %+v", b)
	}
	p, err := e.m.Pages(e.ctx, b.Files[0].ID)
	if err != nil || p.Count != 12 || p.Pages[0].Width != 31 || p.Pages[11].Name != "p12.png" {
		t.Fatalf("pages: %v %+v", err, p)
	}
	img, mt, err := e.m.Page(e.ctx, b.Files[0].ID, 11, 20)
	if err != nil || mt != "image/jpeg" || len(img) == 0 {
		t.Fatalf("resized page: %v %s", err, mt)
	}
	_ = l
}

func TestIngestApproveDuplicate(t *testing.T) {
	e := setup(t)
	l := e.library(t, model.KindEbook)
	stage := func(name string) string {
		d := e.cfg.Path("staging", name)
		p := filepath.Join(d, "dl.epub")
		testutil.EPUB(p, "桃花源记", "陶渊明", "zh", "", 0)
		return p
	}
	p := stage("t1")
	id, err := e.m.CreateIngestItem(e.ctx, tasks.IngestInput{Origin: "download", StagingPath: p, FormatID: "epub",
		Source: &model.SourceRef{SourceID: "sample", ItemID: "abc", Title: "桃花源记"}})
	if err != nil {
		t.Fatal(err)
	}
	it, _ := e.m.IngestItem(e.ctx, id)
	if it.TargetPath == nil || *it.TargetPath != filepath.Join("陶渊明", "桃花源记.epub") || it.DuplicateOf != nil {
		t.Fatalf("proposal: %+v", it)
	}
	title := "桃花源记（注释本）"
	if _, err := e.m.UpdateIngest(e.ctx, id, IngestPatch{Title: &title}, map[string]json.RawMessage{"title": nil}); err != nil {
		t.Fatal(err)
	}
	ids, err := e.m.Approve(e.ctx, e.uid, id, &l.ID, nil)
	if err != nil || len(ids) != 1 {
		t.Fatalf("approve: %v %v", err, ids)
	}
	b, _ := e.m.Book(e.ctx, e.uid, ids[0])
	if b.Title != title || len(b.SourceLinks) != 1 || b.SourceLinks[0].ItemID != "abc" || !exists(filepath.Join(e.root, "陶渊明", "桃花源记（注释本）.epub")) {
		t.Fatalf("imported: %+v", b)
	}
	in := e.m.StoreMatch(e.ctx, &model.SourceItem{SourceID: "sample", ID: "abc"})
	if in == nil || *in.BookID != ids[0] {
		t.Fatalf("inLibrary: %+v", in)
	}
	// the same file again is flagged as a duplicate
	id2, _ := e.m.CreateIngestItem(e.ctx, tasks.IngestInput{Origin: "upload", StagingPath: stage("t2"), FormatID: "epub"})
	it2, _ := e.m.IngestItem(e.ctx, id2)
	if it2.DuplicateOf == nil || it2.DuplicateOf.BookID != ids[0] {
		t.Fatalf("duplicate not detected: %+v", it2)
	}
	if err := e.m.RejectIngest(e.ctx, id2); err != nil || exists(e.cfg.Path("staging", "t2")) {
		t.Fatalf("reject: %v", err)
	}
}

func TestProgressLastWriterWins(t *testing.T) {
	e := setup(t)
	testutil.EPUB(filepath.Join(e.root, "a.epub"), "A", "X", "en", "", 0)
	e.library(t, model.KindEbook)
	b, _ := e.m.Book(e.ctx, e.uid, 1)
	loc := json.RawMessage(`{"type":"cfi","cfi":"epubcfi(/6/2)","fraction":0.5}`)
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	r, err := e.m.SaveProgress(e.ctx, e.uid, 1, ProgressPut{FileID: b.Files[0].ID, Locator: loc, Percentage: 0.5, Device: "web", UpdatedAt: t0.Add(time.Second)})
	if err != nil || !r.Accepted {
		t.Fatalf("first save: %v %+v", err, r)
	}
	r, _ = e.m.SaveProgress(e.ctx, e.uid, 1, ProgressPut{FileID: b.Files[0].ID, Locator: loc, Percentage: 0.2, Device: "ipad", UpdatedAt: t0.Add(500 * time.Millisecond)})
	if r.Accepted || r.Progress.Percentage != 0.5 || r.Progress.Device != "web" {
		t.Fatalf("older write must be rejected: %+v", r)
	}
	r, _ = e.m.SaveProgress(e.ctx, e.uid, 1, ProgressPut{FileID: b.Files[0].ID, Locator: loc, Percentage: 0.7, Device: "ipad", UpdatedAt: t0.Add(1500 * time.Millisecond)})
	if !r.Accepted || r.Progress.Percentage != 0.7 {
		t.Fatalf("newer write: %+v", r)
	}
	if _, err := e.m.SaveProgress(e.ctx, e.uid, 1, ProgressPut{FileID: b.Files[0].ID, Locator: json.RawMessage(`{"cfi":"x"}`), Percentage: 0.1}); err == nil {
		t.Fatal("invalid locator accepted")
	}
	h, _ := e.m.Home(e.ctx, e.uid)
	if len(h.ContinueReading) != 1 || h.ContinueReading[0].Progress.Percentage != 0.7 {
		t.Fatalf("home: %+v", h.ContinueReading)
	}
	a, err := e.m.CreateAnnotation(e.ctx, e.uid, 1, AnnotationInput{FileID: b.Files[0].ID, Kind: "bookmark", Locator: loc})
	if err != nil || a.Kind != "bookmark" {
		t.Fatalf("annotation: %v", err)
	}
}

func TestDownloadPipelineSampleSource(t *testing.T) {
	e := setup(t)
	e.library(t, model.KindEbook)
	testutil.EPUB(e.cfg.Path("sample", "books", "桃花源记.epub"), "桃花源记", "陶渊明", "zh", "", 0)
	os.WriteFile(e.cfg.Path("sample", "books", "bad.epub"), []byte("<html>limit reached</html>"), 0o644)
	src, ok := e.m.sources.Get("sample")
	if !ok {
		t.Skip("sample source not registered")
	}
	page, err := src.Search(e.ctx, model.Query{Q: "", Page: 1})
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, it := range page.Items {
		ids[it.Title] = it.ID
	}
	run := func(item string) *model.Task {
		d, err := src.Detail(e.ctx, item)
		if err != nil {
			t.Fatal(err)
		}
		tk, err := e.tm.SubmitDownload(e.ctx, e.uid, model.DownloadRequest{SourceID: "sample", ItemID: item, VariantID: d.Variants[0].ID})
		if err != nil {
			t.Fatal(err)
		}
		return e.wait(t, tk.ID)
	}
	ok1 := run(ids["桃花源记"])
	if ok1.Status != model.TaskDone || ok1.Result == nil || len(ok1.Result.BookIDs) != 1 || ok1.Title != "下载《桃花源记》" {
		t.Fatalf("download: %+v %+v", ok1, ok1.Error)
	}
	for _, s := range ok1.Steps {
		if s.State != "done" {
			t.Fatalf("step %s = %s", s.Key, s.State)
		}
	}
	bad := run(ids["bad"])
	if bad.Status != model.TaskFailed || bad.Error == nil || bad.Error.Code != model.CodeUnsupportedFormat || bad.Error.Action == nil {
		t.Fatalf("bad download must fail at verify: %+v", bad)
	}
}

// A download takes its title and authors from the picked source item, not from the file's own metadata
// (a scanned PDF's embedded Title is often "Cover").
func TestIngestDownloadUsesSourceTitle(t *testing.T) {
	e := setup(t)
	e.library(t, model.KindEbook)
	p := filepath.Join(e.cfg.Path("staging", "dl"), "dl.epub")
	testutil.EPUB(p, "封面", "", "zh", "", 0)
	id, err := e.m.CreateIngestItem(e.ctx, tasks.IngestInput{Origin: "download", StagingPath: p, FormatID: "epub",
		SourceItem: &model.SourceDetail{SourceItem: model.SourceItem{Title: "陶淵明詩文選譯", Authors: []string{"方重"}}}})
	if err != nil {
		t.Fatal(err)
	}
	it, _ := e.m.IngestItem(e.ctx, id)
	if it.Detected.Title == nil || *it.Detected.Title != "陶淵明詩文選譯" || len(it.Detected.Authors) != 1 || it.Detected.Authors[0] != "方重" ||
		it.TargetPath == nil || *it.TargetPath != filepath.Join("方重", "陶淵明詩文選譯.epub") {
		t.Fatalf("proposal: %+v", it)
	}
	l, _ := e.m.Libraries(e.ctx)
	ids, err := e.m.Approve(e.ctx, e.uid, id, &l[0].ID, nil)
	if err != nil || len(ids) != 1 {
		t.Fatalf("approve: %v %v", err, ids)
	}
	b, _ := e.m.Book(e.ctx, e.uid, ids[0])
	if b.Title != "陶淵明詩文選譯" || len(b.Authors) != 1 || b.Authors[0].Name != "方重" {
		t.Fatalf("imported: title %q authors %+v", b.Title, b.Authors)
	}
}

func TestSortKeyNatural(t *testing.T) {
	order := []string{"李白诗选 第一卷", "李白诗选 第二卷", "李白诗选 第十卷", "李白诗选 第十二卷", "Vol 2", "Vol 10"}
	k := func(i int) string { return sortKey(order[i]) }
	for _, pair := range [][2]int{{0, 1}, {1, 2}, {2, 3}, {4, 5}} {
		if !(k(pair[0]) < k(pair[1])) {
			t.Errorf("%q (%s) should sort before %q (%s)", order[pair[0]], k(pair[0]), order[pair[1]], k(pair[1]))
		}
	}
	if n, ok := cnNumber("一百零五"); !ok || n != 105 {
		t.Errorf("一百零五 = %d", n)
	}
}
