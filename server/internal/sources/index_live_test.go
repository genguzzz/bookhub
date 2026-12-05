//go:build live

package sources

// Live checks of the recommendation indexes (Caps.Index), one subtest per provider:
//   go test -tags live -run TestLiveIndexes -v ./internal/sources/
// LIVE_SOURCES=douban,weread limits the set. Every section's first page, one search and the first item's detail.

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"bookhub/internal/config"
	"bookhub/internal/logx"
	"bookhub/internal/model"
)

var indexQueries = map[string]string{"douban": "三体", "weread": "三体", "openlibrary": "dune", "bangumi": "进击的巨人", "anilist": "Shingeki no Kyojin"}

func TestLiveIndexes(t *testing.T) {
	logx.Setup("info")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir = t.TempDir()
	r := New(Deps{Config: cfg, Store: newMemStore(), Log: logx.Logger("live")})
	only := os.Getenv("LIVE_SOURCES")
	for id, q := range indexQueries {
		if only != "" && !strings.Contains(","+only+",", ","+id+",") {
			continue
		}
		t.Run(id, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
			defer cancel()
			inf, _ := r.Info(ctx, id)
			if !inf.Caps.Index || inf.Caps.Download {
				t.Fatalf("caps %+v", inf.Caps)
			}
			secs, err := r.Sections(ctx, id)
			if err != nil || len(secs) == 0 {
				t.Fatalf("sections: %v %v", secs, err)
			}
			for _, sec := range secs {
				p, err := r.Explore(ctx, id, sec.ID, 1)
				if err != nil {
					t.Fatalf("explore %s: %v", sec.ID, err)
				}
				t.Logf("explore %s (%s): %d items, hasMore=%v", sec.Title, sec.ID, len(p.Items), p.HasMore)
				if len(p.Items) < 5 {
					t.Errorf("explore %s: only %d items", sec.ID, len(p.Items))
				}
				for _, it := range p.Items[:min(2, len(p.Items))] {
					t.Logf("  #%v %s | %v | %s | cover=%v", deref(it.Rank), it.Title, it.Authors, ratingText(it.Rating), it.CoverURL != nil)
				}
			}
			p, err := r.Search(ctx, id, model.Query{Q: q, Page: 1})
			if err != nil {
				t.Fatalf("search: %v", err)
			}
			t.Logf("search %q: %d items, hasMore=%v", q, len(p.Items), p.HasMore)
			if len(p.Items) == 0 {
				t.Fatal("no search results")
			}
			d, err := r.Detail(ctx, id, p.Items[0].ID)
			if err != nil {
				t.Fatalf("detail: %v", err)
			}
			desc := ""
			if d.Description != nil {
				desc = *d.Description
			}
			t.Logf("detail %s | %s | %v | %s | isbn=%q | alt=%v | extra=%v | desc %d chars", d.ID, d.Title, d.Authors, ratingText(d.Rating), d.ISBN, d.AltTitles, d.Extra, len(desc))
		})
	}
}

func deref(p *int) any {
	if p == nil {
		return "-"
	}
	return *p
}

func ratingText(r *model.Rating) string {
	if r == nil {
		return "未评分"
	}
	return r.Text
}
