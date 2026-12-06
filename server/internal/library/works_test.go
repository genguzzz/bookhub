package library

import (
	"fmt"
	"path/filepath"
	"testing"

	"bookhub/internal/model"
	"bookhub/internal/testutil"
)

// A comic imported with its chapters is one "Recently added" entry ("N new chapters"), its chapters are units of the series,
// and the whole series can be shared and related to another one.
func TestWorksShelfAndSeriesShare(t *testing.T) {
	e := setup(t)
	for i := 1; i <= 12; i++ {
		testutil.CBZ(filepath.Join(e.root, "海贼", fmt.Sprintf("ch%02d.cbz", i)), "海贼", i, 2)
	}
	for i := 1; i <= 2; i++ {
		testutil.CBZ(filepath.Join(e.root, "火影", fmt.Sprintf("v%d.cbz", i)), "火影", i, 2)
	}
	e.library(t, model.KindComic)

	h, err := e.m.Home(e.ctx, e.uid)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Recent) != 2 {
		t.Fatalf("recent: %d entries, want 2 series: %+v", len(h.Recent), h.Recent)
	}
	var onePiece *model.SeriesSummary
	for _, it := range h.Recent {
		if it.Series == nil || it.Book != nil {
			t.Fatalf("entry is not a series: %+v", it)
		}
		if it.Series.Name == "海贼" {
			onePiece = it.Series
			if it.NewCount != 12 || it.NewUnit != "chapter" {
				t.Errorf("海贼: new %d %s", it.NewCount, it.NewUnit)
			}
		}
	}
	if onePiece == nil {
		t.Fatal("海贼 missing")
	}
	if len(h.RecentlyAdded) != 0 {
		t.Errorf("legacy recentlyAdded lists comic chapters: %d", len(h.RecentlyAdded))
	}

	s, err := e.m.Series(e.ctx, e.uid, onePiece.ID)
	if err != nil || len(s.Books) != 12 || s.Books[0].Unit != "chapter" {
		t.Fatalf("series %+v %v", s, err)
	}

	sh, err := e.m.CreateShare(e.ctx, e.uid, ShareInput{Kind: "series", TargetID: onePiece.ID})
	if err != nil || sh.Title != "海贼" {
		t.Fatalf("share %+v %v", sh, err)
	}
	ps, err := e.m.PublicShare(e.ctx, sh.Token, "", "")
	if err != nil || ps.Series == nil || len(ps.Series.Books) != 12 || ps.Series.Books[0].Index == nil || *ps.Series.Books[0].Index != 1 {
		t.Fatalf("public series %+v %v", ps, err)
	}
	if _, err := e.m.PublicBook(e.ctx, sh.Token, "", "", ps.Series.Books[11].ID); err != nil {
		t.Errorf("chapter of a shared series: %v", err)
	}
	if title, desc, _, ok := e.m.ShareMeta(e.ctx, sh.Token); !ok || title != "海贼" || desc == "" {
		t.Errorf("meta %q %q", title, desc)
	}

	var naruto int64
	for _, it := range h.Recent {
		if it.Series.Name == "火影" {
			naruto = it.Series.ID
		}
	}
	s, err = e.m.SetSeriesRelation(e.ctx, e.uid, onePiece.ID, naruto, "sequel")
	if err != nil || len(s.Relations) != 1 || s.Relations[0].Kind != "sequel" {
		t.Fatalf("relation %+v %v", s, err)
	}
	if n, _ := e.m.Series(e.ctx, e.uid, naruto); len(n.Relations) != 1 || n.Relations[0].Kind != "prequel" {
		t.Errorf("inverse %+v", n.Relations)
	}
	if s, _ = e.m.DeleteSeriesRelation(e.ctx, e.uid, onePiece.ID, naruto); len(s.Relations) != 0 {
		t.Errorf("delete %+v", s.Relations)
	}
}

func TestUnitFromName(t *testing.T) {
	for name, want := range map[string]string{
		"海贼王 第12话": "chapter", "One Piece Ch.1045": "chapter", "第3卷": "volume", "Naruto Vol.03": "volume",
		"三体": "", "Berserk v12": "volume",
	} {
		if got := unitFromName(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}

// The works shelf lists a comic once as its series, a book without series as itself; filters and states per work.
func TestWorksShelf(t *testing.T) {
	e := setup(t)
	for i := 1; i <= 5; i++ {
		testutil.CBZ(filepath.Join(e.root, "海贼", fmt.Sprintf("ch%02d.cbz", i)), "海贼", i, 2)
	}
	testutil.CBZ(filepath.Join(e.root, "single.cbz"), "", 1, 2)
	e.library(t, model.KindComic)
	p, err := e.m.Works(e.ctx, e.uid, WorkQuery{Sort: "title"})
	if err != nil || p.Total != 2 || len(p.Items) != 2 {
		t.Fatalf("works %+v %v", p, err)
	}
	var ser *model.SeriesSummary
	books := 0
	for _, it := range p.Items {
		if it.Series != nil {
			ser = it.Series
		} else if it.Book != nil {
			books++
		}
	}
	if ser == nil || ser.BookCount != 5 || books != 1 {
		t.Fatalf("items %+v", p.Items)
	}
	if u, _ := e.m.Works(e.ctx, e.uid, WorkQuery{Status: "unread"}); u.Total != 2 {
		t.Errorf("unread %d", u.Total)
	}
	if r, _ := e.m.Works(e.ctx, e.uid, WorkQuery{Status: "reading"}); r.Total != 0 {
		t.Errorf("reading %d", r.Total)
	}
	if _, err := e.m.Works(e.ctx, e.uid, WorkQuery{Status: "x"}); err == nil {
		t.Error("bad status accepted")
	}
}
