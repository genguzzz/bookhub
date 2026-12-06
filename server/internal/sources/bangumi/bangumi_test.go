package bangumi

import (
	"os"
	"testing"

	"bookhub/internal/model"
)

// Fixtures: live answers captured 2026-12-05 (comic ranking first 3, subject 8491 Attack on Titan; tags cut to 5).

func read(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseRanking(t *testing.T) {
	p, err := parseList(read(t, "manga_rank.json"), 1, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 3 || !p.HasMore || *p.Total < 1000 {
		t.Fatalf("page %+v", p)
	}
	it := p.Items[0]
	if it.ID != "18462" || it.Title != "灌篮高手 完全版" || it.Kind != model.KindComic || *it.Rank != 1 || it.Rating.Text != "Bangumi ★ 9.4" ||
		it.Authors[0] != "井上雄彦" || *it.Publisher != "集英社" || *it.Year != 2001 || it.CoverURL == nil {
		t.Errorf("item %+v", it)
	}
	if *p.Items[2].Rank != 3 {
		t.Errorf("rank %d", *p.Items[2].Rank)
	}
}

func TestParseDetail(t *testing.T) {
	d, err := parseDetail(read(t, "subject.json"))
	if err != nil {
		t.Fatal(err)
	}
	if d.ID != "8491" || d.Title != "进击的巨人" || d.Kind != model.KindComic || d.Authors[0] != "諫山創" || len(d.AltTitles) == 0 || d.AltTitles[0] != "進撃の巨人" ||
		d.Description == nil || d.Rating == nil {
		t.Errorf("detail %+v", d)
	}
}

func TestNovelKind(t *testing.T) {
	if (subject{Platform: "小说"}).kind() != model.KindEbook || (subject{Platform: "漫画"}).kind() != model.KindComic {
		t.Error("kind by platform")
	}
}
