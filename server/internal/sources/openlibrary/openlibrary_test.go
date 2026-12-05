package openlibrary

import (
	"os"
	"testing"
)

// Fixtures: live answers captured 2026-12-05 (3 works each, long lists cut to 5 entries).

func read(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseTrending(t *testing.T) {
	p, err := parseTrending(read(t, "trending.json"), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 3 || p.HasMore { // 3 < perPage: last page
		t.Fatalf("page %+v", p)
	}
	it := p.Items[0]
	if it.ID != "OL17930368W" || it.Title != "Atomic Habits" || it.Authors[0] != "James Clear" || *it.Rank != 21 ||
		*it.CoverURL != "https://covers.openlibrary.org/b/id/12539702-M.jpg" || *it.Year != 2016 {
		t.Errorf("item %+v", it)
	}
}

func TestParseSearch(t *testing.T) {
	p, err := parseSearch(read(t, "search.json"), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 3 || !p.HasMore || *p.Total < 1000 {
		t.Fatalf("page %+v", p)
	}
	it := p.Items[0]
	if it.ID != "OL893414W" || it.Title != "Dune" || it.Rating == nil || it.Rating.Text != "★ 4.3" || it.Rating.Max != 5 || it.Rank != nil {
		t.Errorf("item %+v rating %+v", it, it.Rating)
	}
}

func TestParseDetail(t *testing.T) {
	d, err := parseDetail(read(t, "work_search.json"), read(t, "work.json"), "OL17930368W")
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "Atomic Habits" || d.Authors[0] != "James Clear" || d.Description == nil || len(*d.Description) < 50 || d.ISBN != "9798545118748" ||
		*d.CoverURL != "https://covers.openlibrary.org/b/id/12539702-L.jpg" || len(d.Tags) == 0 || d.Rating == nil {
		t.Errorf("detail %+v", d)
	}
}
