package anilist

import (
	"os"
	"testing"

	"bookhub/internal/model"
)

// Fixtures: live answers captured 2026-12-05 (trending first 3, Media 53390 Attack on Titan).

func read(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseTrending(t *testing.T) {
	p, err := parseList(read(t, "trending.json"), 1, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 3 || !p.HasMore {
		t.Fatalf("page %+v", p)
	}
	it := p.Items[0]
	if it.ID != "191203" || it.Title != "おそらくカノジョは俺の兄貴を狙ってる" || it.Kind != model.KindComic || *it.Rank != 1 || it.Rating.Text != "AniList 78%" ||
		len(it.Authors) == 0 || it.CoverURL == nil {
		t.Errorf("item %+v", it)
	}
	if _, err := parseList([]byte(`{"errors":[{"message":"Too Many Requests.","status":429}],"data":null}`), 1, false); err == nil {
		t.Error("error answer accepted")
	}
}

func TestParseDetail(t *testing.T) {
	d, err := parseDetail(read(t, "media.json"))
	if err != nil {
		t.Fatal(err)
	}
	if d.ID != "53390" || d.Authors[0] != "諫山創" || len(d.AltTitles) < 3 || d.Description == nil || d.Rating == nil {
		t.Errorf("detail %+v", d)
	}
	t.Logf("title %q alt %v", d.Title, d.AltTitles[:3])
}

func TestTitlePrefersChinese(t *testing.T) {
	var m media
	m.Title.Native = "進撃の巨人"
	m.Synonyms = []string{"Attack on Titan", "进击的巨人"}
	if got := m.title(); got != "进击的巨人" {
		t.Error(got)
	}
	m.Synonyms = []string{"鬼滅の刃"}
	if got := m.title(); got != "進撃の巨人" {
		t.Error(got)
	}
	if (media{ID: 1, Format: "NOVEL", Title: m.Title}).kind() != model.KindEbook {
		t.Error("novel kind")
	}
}
