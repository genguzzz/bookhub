package annas

import (
	"os"
	"testing"
)

func TestParseSearch(t *testing.T) {
	b, err := os.ReadFile("testdata/search.html")
	if err != nil {
		t.Fatal(err)
	}
	items, more, err := ParseSearch(b, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 6 || !more {
		t.Fatalf("items=%d more=%v", len(items), more)
	}
	it := items[0]
	if it.ID != "173eb3c049cbfeef976b75cc3a50f2db" || it.Title != "三体2: 黑暗森林" || len(it.Authors) != 1 || it.Authors[0] != "刘慈欣" {
		t.Errorf("item = %+v", it)
	}
	if len(it.Formats) != 1 || it.Formats[0] != "epub" || it.Size == nil || it.Year == nil || *it.Year != 2011 || it.Language == nil || *it.Language != "en" {
		t.Errorf("info = formats %v size %v year %v lang %v", it.Formats, it.Size, it.Year, it.Language)
	}
	if it.CoverURL == nil {
		t.Errorf("no cover")
	}
}

func TestParseMD5(t *testing.T) {
	b, err := os.ReadFile("testdata/md5.html")
	if err != nil {
		t.Fatal(err)
	}
	d, err := ParseMD5(b, "173eb3c049cbfeef976b75cc3a50f2db")
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "三体2: 黑暗森林" || len(d.Authors) != 1 || len(d.Variants) != 1 || d.Variants[0].Format != "epub" || d.CoverURL == nil {
		t.Errorf("detail = %+v", d)
	}
}

func TestParseInfo(t *testing.T) {
	in := parseInfo("Chinese [zh] · PDF · 31.2MB · 2022 · 📗 Book (unknown) · 🚀/lgli")
	if in.Lang != "zh" || in.Format != "pdf" || in.Size == 0 || in.Year == nil || *in.Year != 2022 {
		t.Errorf("%+v", in)
	}
}
