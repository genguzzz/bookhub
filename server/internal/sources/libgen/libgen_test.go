package libgen

import (
	"os"
	"testing"
)

func TestParseSearch(t *testing.T) {
	b, err := os.ReadFile("testdata/search.html")
	if err != nil {
		t.Fatal(err)
	}
	items, pages, err := ParseSearch(b, "https://libgen.li")
	if err != nil {
		t.Fatal(err)
	}
	if pages != 23 {
		t.Errorf("pages = %d, want 23", pages)
	}
	if len(items) < 20 {
		t.Fatalf("got %d items", len(items))
	}
	it := items[0]
	if it.ID != "7bb85ad72dc753fce2af1e228d3b769d" || it.Title == "" || len(it.Formats) != 1 || it.Formats[0] != "pdf" || it.Size == nil {
		t.Errorf("first item = %+v", it)
	}
	for _, it := range items {
		if len(it.ID) != 32 {
			t.Errorf("bad id %q", it.ID)
		}
	}
}

func TestParseAds(t *testing.T) {
	b, err := os.ReadFile("testdata/ads.html")
	if err != nil {
		t.Fatal(err)
	}
	a, err := ParseAds(b, "https://libgen.li")
	if err != nil {
		t.Fatal(err)
	}
	if a.Title != "三体2: 黑暗森林" || len(a.Authors) != 1 || a.Authors[0] != "刘慈欣" || a.ISBN != "9787229042066" {
		t.Errorf("ads = %+v", a)
	}
	if a.Year == nil || *a.Year != 2011 {
		t.Errorf("year = %v", a.Year)
	}
	if a.GetURL == "" || a.Cover != "https://libgen.li/fictioncovers/10041000/173eb3c049cbfeef976b75cc3a50f2db.jpg" {
		t.Errorf("get=%q cover=%q", a.GetURL, a.Cover)
	}
}

func TestParseFileJSON(t *testing.T) {
	fi, err := parseFileJSON([]byte(`{"115537801":{"md5":"173eb3c049cbfeef976b75cc3a50f2db","filesize":"525409","extension":"epub"}}`))
	if err != nil || fi.Size != 525409 || fi.Ext != "epub" {
		t.Fatalf("%+v %v", fi, err)
	}
}
