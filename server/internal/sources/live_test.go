//go:build live

package sources

// Live checks against the real sites (through the configured proxy):
//   go test -tags live -run TestLiveSources -v ./internal/sources/
// LIVE_SOURCES=annas,libgen limits the set. Downloads read only the first 64 KB.

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"bookhub/internal/config"
	"bookhub/internal/logx"
	"bookhub/internal/model"
)

var liveQueries = map[string]string{"annas": "三体", "libgen": "三体", "mangadex": "yotsuba", "baozi": "海贼王"}

func TestLiveSources(t *testing.T) {
	logx.Setup("info")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir = t.TempDir()
	r := New(Deps{Config: cfg, Store: newMemStore(), Log: logx.Logger("live")})
	only := os.Getenv("LIVE_SOURCES")
	for id, q := range liveQueries {
		if only != "" && !strings.Contains(","+only+",", ","+id+",") {
			continue
		}
		t.Run(id, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			start := time.Now()
			p, err := r.Search(ctx, id, model.Query{Q: q, Page: 1})
			if err != nil {
				t.Fatalf("search: %v", err)
			}
			t.Logf("search %q: %d items, hasMore=%v (%s)", q, len(p.Items), p.HasMore, time.Since(start).Round(time.Millisecond))
			if len(p.Items) == 0 {
				t.Fatal("no results")
			}
			pick := p.Items[0]
			if id == "baozi" {
				for _, it := range p.Items {
					if strings.Contains(it.Title, "艾斯") {
						pick = it
					}
				}
			}
			d, err := r.Detail(ctx, id, pick.ID)
			if err != nil {
				t.Fatalf("detail: %v", err)
			}
			// comics: use the first result that has chapters in the configured languages
			for i := 1; i < min(6, len(p.Items)) && len(d.Variants) == 0 && len(d.Chapters) == 0; i++ {
				if d, err = r.Detail(ctx, id, p.Items[i].ID); err != nil {
					t.Fatalf("detail: %v", err)
				}
			}
			t.Logf("detail %s | %s | %v | variants=%d chapters=%d", d.ID, d.Title, d.Authors, len(d.Variants), len(d.Chapters))
			if len(d.Variants) > 0 {
				f, err := r.Ebook(id)
				if err != nil {
					t.Fatal(err)
				}
				dl, err := f.Fetch(ctx, d.ID, d.Variants[0].ID)
				if err != nil {
					t.Fatalf("fetch: %v", err)
				}
				rc, total, err := dl.Open(ctx, 0)
				if err != nil {
					t.Fatalf("open: %v", err)
				}
				head := make([]byte, 64<<10)
				n, _ := io.ReadFull(rc, head)
				rc.Close()
				t.Logf("download %q format=%s total=%d first=%x", dl.Filename, dl.Format, total, head[:min(n, 4)])
				if total > 2048 {
					rc, t2, err := dl.Open(ctx, total-1024)
					if err != nil {
						t.Fatalf("resume: %v", err)
					}
					m, _ := io.Copy(io.Discard, rc)
					rc.Close()
					t.Logf("resume: total=%d got=%d", t2, m)
				}
			}
			if len(d.Chapters) > 0 {
				ch := d.Chapters[0]
				pages, err := r.PageURLs(ctx, id, d.ID, ch.ID)
				if err != nil {
					t.Fatalf("pages: %v", err)
				}
				ref := pages[0].URL[strings.Index(pages[0].URL, "ref=")+4:]
				rc, ct, err := r.FetchPage(ctx, id, ref)
				if err != nil {
					t.Fatalf("page: %v", err)
				}
				b, _ := io.ReadAll(rc)
				rc.Close()
				t.Logf("chapter %q: %d pages; page 1 %s %d bytes", ch.Title, len(pages), ct, len(b))
			}
			if secs, err := r.Sections(ctx, id); err == nil && len(secs) > 0 {
				ep, err := r.Explore(ctx, id, secs[0].ID, 1)
				if err != nil {
					t.Fatalf("explore: %v", err)
				}
				t.Logf("explore %s: %d items", secs[0].Title, len(ep.Items))
			}
		})
	}
}
