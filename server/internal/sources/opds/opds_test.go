package opds

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"bookhub/internal/config"
	"bookhub/internal/logx"
	"bookhub/internal/model"
)

func server(t *testing.T) *httptest.Server {
	files := map[string]string{"/opds": "root.xml", "/opds/osd.xml": "osd.xml", "/opds/new": "new.xml", "/opds/search": "new.xml",
		"/opds/books": "books-nav.xml", "/opds/book/24264": "book-24264.xml"}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "reader" || p != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if f, ok := files[r.URL.Path]; ok {
			b, _ := os.ReadFile("testdata/" + f)
			w.Header().Set("Content-Type", "application/atom+xml")
			w.Write(b)
			return
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/opds/download/1/epub"):
			w.Header().Set("Content-Disposition", `attachment; filename="santi.epub"`)
			http.ServeContent(w, r, "santi.epub", timeZero, strings.NewReader("PK\x03\x04 fake epub body for range tests"))
		case r.URL.Path == "/opds/cover/24264.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write([]byte("cover-bytes"))
		case strings.HasPrefix(r.URL.Path, "/opds/pages/2"):
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write([]byte("page " + r.URL.Query().Get("page")))
		default:
			http.NotFound(w, r)
		}
	}))
}

func newSource(t *testing.T, base string) *Source {
	s := New(Deps{Config: &config.Config{SourceProxy: map[string]string{ID: "direct"}}, Log: logx.Logger("test")})
	for k, v := range map[string]string{"url": base + "/opds", "username": "reader", "password": "secret"} {
		v := v
		if err := s.ApplySettings(map[string]*string{k: &v}); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func TestOPDS(t *testing.T) {
	srv := server(t)
	defer srv.Close()
	s := newSource(t, srv.URL)
	ctx := context.Background()

	secs, err := s.Sections(ctx)
	if err != nil || len(secs) != 1 || secs[0].Title != "最新" {
		t.Fatalf("sections %+v %v", secs, err)
	}
	p, err := s.Explore(ctx, secs[0].ID, 1)
	if err != nil || len(p.Items) != 2 || !p.HasMore {
		t.Fatalf("explore %+v %v", p, err)
	}
	sp, err := s.Search(ctx, model.Query{Q: "三体", Page: 1})
	if err != nil || len(sp.Items) != 2 {
		t.Fatalf("search %+v %v", sp, err)
	}
	book := sp.Items[0]
	if book.Title != "三体" || book.Kind != model.KindEbook || book.ISBN != "9787536692930" || book.CoverURL == nil || book.Year == nil {
		t.Errorf("book = %+v", book)
	}
	if sp.Items[1].Kind != model.KindComic {
		t.Errorf("comic kind = %s", sp.Items[1].Kind)
	}
	d, err := s.Detail(ctx, book.ID)
	if err != nil || len(d.Variants) != 1 || d.Variants[0].Format != "epub" {
		t.Fatalf("detail %+v %v", d, err)
	}
	dl, err := s.Fetch(ctx, book.ID, d.Variants[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	rc, total, err := dl.Open(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if dl.Filename != "santi.epub" || int64(len(b)) != total {
		t.Errorf("download %s %d/%d", dl.Filename, len(b), total)
	}
	rc, total2, err := dl.Open(ctx, 4)
	if err != nil {
		t.Fatal(err)
	}
	rest, _ := io.ReadAll(rc)
	rc.Close()
	if string(rest) != string(b[4:]) || total2 != total {
		t.Errorf("resume got %q total %d", rest, total2)
	}

	cd, err := s.Detail(ctx, sp.Items[1].ID)
	if err != nil || len(cd.Chapters) != 1 || *cd.Chapters[0].Pages != 3 {
		t.Fatalf("comic detail %+v %v", cd, err)
	}
	pages, err := s.Pages(ctx, cd.ID, cd.Chapters[0].ID)
	if err != nil || len(pages) != 3 {
		t.Fatalf("pages %+v %v", pages, err)
	}
	img, _, err := s.FetchPage(ctx, pages[2])
	if err != nil {
		t.Fatal(err)
	}
	ib, _ := io.ReadAll(img)
	if string(ib) != "page 2" {
		t.Errorf("page body %q", ib)
	}
	// links off the catalog host are refused (credentials never leave the catalog)
	if _, _, err := s.FetchPage(ctx, model.PageRef{Ref: "https://evil.example.com/x"}); err == nil {
		t.Error("foreign host accepted")
	}
}

var timeZero = time.Time{}

// Project Gutenberg style: search results are navigation entries to each book's feed of editions.
func TestBookFeedEntries(t *testing.T) {
	srv := server(t)
	defer srv.Close()
	s := newSource(t, srv.URL)
	ctx := context.Background()
	f, err := s.feed(ctx, srv.URL+"/opds/books")
	if err != nil {
		t.Fatal(err)
	}
	p := s.page(f, 1, true)
	if len(p.Items) != 1 || p.Items[0].Title != "紅樓夢 (Chinese)" || len(p.Items[0].Authors) != 1 || p.Items[0].Authors[0] != "Xueqin Cao" ||
		p.Items[0].CoverURL == nil || !strings.HasPrefix(*p.Items[0].CoverURL, bookFeedCover) {
		t.Fatalf("items = %+v", p.Items)
	}
	// the list's cover is read from the book's own feed
	rc, _, err := s.FetchCover(ctx, *p.Items[0].CoverURL)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "cover-bytes" {
		t.Errorf("cover = %q", b)
	}
	if q := s.page(f, 1, false); len(q.Items) != 1 {
		t.Errorf("explore page: %d items (an entry with an image is a book)", len(q.Items))
	}
	d, err := s.Detail(ctx, p.Items[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.ID != p.Items[0].ID || len(d.Variants) != 2 || d.Variants[1].Note == nil || *d.Variants[1].Note != "EPUB (with images)" {
		t.Fatalf("detail = %+v variants %+v", d.SourceItem, d.Variants)
	}
	if _, err := s.Fetch(ctx, d.ID, d.Variants[0].ID); err != nil {
		t.Fatal(err)
	}
}
