package baozi

import (
	"os"
	"testing"
)

func read(t *testing.T, f string) []byte {
	b, err := os.ReadFile("testdata/" + f)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseSearch(t *testing.T) {
	items, err := ParseSearch(read(t, "search.html"), "https://www.twmanga.com")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 10 {
		t.Fatalf("got %d items", len(items))
	}
	found := false
	for _, it := range items {
		if it.ID == "haizeiwang-weitianrongyilang" {
			found = true
			if it.Title != "海賊王" || len(it.Authors) != 1 || it.Authors[0] != "尾田榮一郎" || it.CoverURL == nil {
				t.Errorf("item = %+v", it)
			}
		}
	}
	if !found {
		t.Error("one piece not found")
	}
}

func TestParseDetail(t *testing.T) {
	d, err := ParseDetail(read(t, "comic.html"), "haizeiwangaisi-boichi", "https://www.twmanga.com")
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "海賊王 艾斯" || len(d.Authors) != 1 || d.Authors[0] != "Boichi" || d.CoverURL == nil || d.Description == nil {
		t.Errorf("detail = %+v", d.SourceItem)
	}
	if len(d.Chapters) != 4 || d.Chapters[0].ID != "0_0" || d.Chapters[3].ID != "0_3" {
		t.Fatalf("chapters = %+v", d.Chapters)
	}
	if d.Chapters[0].Number == nil || *d.Chapters[0].Number != 1 {
		t.Errorf("chapter number = %v (%s)", d.Chapters[0].Number, d.Chapters[0].Title)
	}
}

func TestParseChapter(t *testing.T) {
	imgs, next := ParseChapter(read(t, "chapter.html"), "0_0")
	if len(imgs) < 40 || next != "" {
		t.Fatalf("imgs=%d next=%q", len(imgs), next)
	}
	for _, u := range imgs {
		if !allowedImage(u) {
			t.Errorf("image host not allowed: %s", u)
		}
	}
	if allowedImage("https://evil.example.com/x.jpg") || allowedImage("http://s1.bzcdn.net/x.jpg") {
		t.Error("allowedImage too loose")
	}
}
