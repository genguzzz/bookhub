package library

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bookhub/internal/config"
	"bookhub/internal/model"
	"bookhub/internal/openlist/openlisttest"
	"bookhub/internal/qbit/qbittest"
	"bookhub/internal/tasks"
	"bookhub/internal/testutil"
)

const (
	tHashOK    = "389f70745f9cb0f5caafc2d78fd30929686a8222"
	tHashStall = "1111111111111111111111111111111111111111"
	tHashComic = "2222222222222222222222222222222222222222"
)

// fakeProwlarr answers the indexer list and a search with two magnet results.
func fakeProwlarr(t *testing.T) *httptest.Server {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/indexer":
			json.NewEncoder(w).Encode([]map[string]any{{"id": 1, "name": "Books", "enable": true, "protocol": "torrent",
				"capabilities": map[string]any{"categories": []map[string]any{{"id": 7000}}}}})
		case "/api/v1/search":
			json.NewEncoder(w).Encode([]map[string]any{
				{"guid": "magnet:?xt=urn:btih:" + tHashOK + "&dn=pack", "title": "Tao Yuanming Pack EPUB", "size": 4096, "seeders": 9, "indexer": "Books", "indexerId": 1,
					"categories": []map[string]any{{"id": 7020}}},
				{"guid": "magnet:?xt=urn:btih:" + tHashComic + "&dn=c", "title": "[Grp] Berserk v01-02 (Digital)", "size": 4096, "seeders": 4, "indexer": "Books", "indexerId": 1,
					"categories": []map[string]any{{"id": 7030}}},
				{"guid": "magnet:?xt=urn:btih:" + tHashStall + "&dn=slow", "title": "Tao Yuanming Slow", "size": 4096, "seeders": 1, "indexer": "Books", "indexerId": 1,
					"categories": []map[string]any{{"id": 7020}}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

// torrentRig: fake Prowlarr, qBittorrent and OpenList (qBittorrent "saves" into the OpenList fake's folder).
func torrentRig(t *testing.T, kind model.Kind) (*env, *qbittest.Server, string) {
	tasks.TorrentPoll, tasks.TorrentMinute = 5*time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() { tasks.TorrentPoll, tasks.TorrentMinute = 5*time.Second, time.Minute })
	pr := fakeProwlarr(t)
	olRoot := t.TempDir()
	ol := openlisttest.New(olRoot)
	t.Cleanup(ol.Close)
	qb := qbittest.New()
	t.Cleanup(qb.Close)
	qb.Dir = func(save string) string {
		return filepath.Join(olRoot, "nas", "dl", strings.TrimPrefix(save, "/downloads/bookhub"))
	}
	e := setupWith(t, func(c *config.Config) {
		c.ProwlarrURL, c.ProwlarrAPIKey = pr.URL, "k"
		c.QBURL, c.QBUser, c.QBPassword, c.QBCategory = qb.URL, qbittest.User, qbittest.Password, "bookhub"
		c.QBSavePath, c.QBOpenListPath = "/downloads/bookhub", "/nas/dl"
		c.QBOpenListURL, c.QBOpenListToken = ol.URL, openlisttest.Token
		c.QBStallMinutes, c.QBMetadataMinutes = 1, 1
		// metadata providers (元数据 step) go to a dead proxy: no network in tests; the fakes on 127.0.0.1 are direct
		c.Proxy, c.NoProxy = "http://127.0.0.1:9", "127.0.0.1"
	})
	e.library(t, kind)
	return e, qb, olRoot
}

func TestTorrentDownloadPipeline(t *testing.T) {
	e, qb, olRoot := torrentRig(t, model.KindEbook)
	tmp := t.TempDir()
	read := func(title, author string) []byte {
		p := filepath.Join(tmp, title+".epub")
		testutil.EPUB(p, title, author, "zh", "", 0)
		b, _ := os.ReadFile(p)
		return b
	}
	qb.Seed(tHashOK,
		qbittest.File{Name: "Pack/桃花源记.epub", Data: read("桃花源记", "陶渊明")},
		qbittest.File{Name: "Pack/sub/归去来兮辞.pdf", Data: []byte("%PDF-1.4\n1 0 obj << /Type /Catalog >> endobj\ntrailer << /Root 1 0 R >>\n%%EOF\n")}, // testutil EPUBs share one ISBN
		qbittest.File{Name: "Pack/broken.epub", Data: []byte("<html>not a book</html>")},
		qbittest.File{Name: "Pack/readme.txt", Data: []byte("downloaded from somewhere")},
		qbittest.File{Name: "Pack/cover.jpg", Data: []byte("jpg")})
	qb.Seed(tHashStall, qbittest.File{Name: "slow.epub", Data: read("slow", "x")})

	src, ok := e.m.sources.Get("prowlarr")
	if !ok {
		t.Fatal("prowlarr source not registered")
	}
	page, err := src.Search(e.ctx, model.Query{Q: "tao yuanming", Page: 1})
	if err != nil || len(page.Items) != 2 || page.Items[0].ID != tHashOK {
		t.Fatalf("search: %+v %v", page, err)
	}
	d, err := e.m.sources.Detail(e.ctx, "prowlarr", tHashOK)
	if err != nil || len(d.Variants) != 1 || d.Variants[0].ID != "all" {
		t.Fatalf("detail: %+v %v", d, err)
	}
	tk, err := e.tm.SubmitDownload(e.ctx, e.uid, model.DownloadRequest{SourceID: "prowlarr", ItemID: tHashOK, VariantID: "all", Title: d.Title})
	if err != nil {
		t.Fatal(err)
	}
	done := e.wait(t, tk.ID)
	if done.Status != model.TaskDone || done.Result == nil || len(done.Result.BookIDs) != 2 {
		t.Fatalf("task: %+v err %+v", done, done.Error)
	}
	var keys []string
	for _, s := range done.Steps {
		keys = append(keys, s.Key+"="+s.State)
	}
	if strings.Join(keys, ",") != "pick=done,queue=done,download=done,fetch=done,verify=done,import=done,metadata=done,index=done,cleanup=done" {
		t.Fatalf("steps: %v", keys)
	}
	if done.Message == nil || !strings.Contains(*done.Message, "已入库 2 本") || !strings.Contains(*done.Message, "broken.epub") {
		t.Fatalf("message: %v", done.Message)
	}
	if a := qb.Added[0]; a.Get("savepath") != "/downloads/bookhub" || a.Get("category") != "bookhub" {
		t.Fatalf("added: %v", a)
	}
	if qb.Has(tHashOK) {
		t.Fatal("torrent must be removed after import")
	}
	if _, err := os.Stat(filepath.Join(olRoot, "nas", "dl", "Pack")); !os.IsNotExist(err) {
		t.Fatalf("the torrent's files must be removed from the NAS: %v", err)
	}
	var titles []string
	for _, id := range done.Result.BookIDs {
		b, _ := e.m.Book(e.ctx, e.uid, id)
		titles = append(titles, b.Title)
	}
	if strings.Join(titles, ",") != "桃花源记,归去来兮辞" {
		t.Fatalf("imported: %v (the files' own titles, not the torrent's)", titles)
	}

	// a download without progress fails with the stall message and keeps the torrent; deleting the task drops it
	qb.Stall = true
	slow, err := e.tm.SubmitDownload(e.ctx, e.uid, model.DownloadRequest{SourceID: "prowlarr", ItemID: tHashStall, VariantID: "all"})
	if err != nil {
		t.Fatal(err)
	}
	failed := e.wait(t, slow.ID)
	if failed.Status != model.TaskFailed || failed.Error == nil || !strings.Contains(failed.Error.Message, "下载停滞") || failed.Error.Action == nil {
		t.Fatalf("stall: %+v %+v", failed, failed.Error)
	}
	if !qb.Has(tHashStall) {
		t.Fatal("a failed download keeps its torrent for 重试")
	}
	if err := e.tm.Delete(e.ctx, slow.ID); err != nil {
		t.Fatal(err)
	}
	if qb.Has(tHashStall) {
		t.Fatal("deleting the task must remove its torrent")
	}
}

// A comic pack: each archive becomes a volume of one series named after the release (group tag and range dropped).
func TestTorrentComicPack(t *testing.T) {
	e, qb, _ := torrentRig(t, model.KindComic)
	tmp := t.TempDir()
	cbz := func(n int) []byte {
		p := filepath.Join(tmp, "v.cbz")
		testutil.CBZ(p, "Berserk", n, 2)
		b, _ := os.ReadFile(p)
		return b
	}
	qb.Seed(tHashComic, qbittest.File{Name: "Berserk/Berserk v02.cbz", Data: cbz(2)}, qbittest.File{Name: "Berserk/Berserk v01.cbz", Data: cbz(1)},
		qbittest.File{Name: "Berserk/info.nfo", Data: []byte("x")})
	page, err := e.m.sources.Search(e.ctx, "prowlarr-comic", model.Query{Q: "berserk", Page: 1})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("search: %+v %v", page, err)
	}
	d, err := e.m.sources.Detail(e.ctx, "prowlarr-comic", tHashComic)
	if err != nil || len(d.Chapters) != 1 || d.Chapters[0].ID != "all" {
		t.Fatalf("detail: %+v %v", d, err)
	}
	tk, err := e.tm.SubmitDownload(e.ctx, e.uid, model.DownloadRequest{SourceID: "prowlarr-comic", ItemID: tHashComic, ChapterIDs: []string{"all"}})
	if err != nil {
		t.Fatal(err)
	}
	done := e.wait(t, tk.ID)
	if done.Status != model.TaskDone || done.Result == nil || len(done.Result.BookIDs) != 2 || !strings.Contains(*done.Message, "已入库 2 卷") {
		t.Fatalf("task: %+v err %+v msg %v", done, done.Error, done.Message)
	}
	for _, id := range done.Result.BookIDs {
		b, _ := e.m.Book(e.ctx, e.uid, id)
		if b.Series == nil || b.Series.Name != "Berserk" || b.Series.Index == nil {
			t.Fatalf("book %d: %+v series %+v", id, b, b.Series)
		}
	}
	if qb.Has(tHashComic) {
		t.Fatal("torrent must be removed")
	}
}
