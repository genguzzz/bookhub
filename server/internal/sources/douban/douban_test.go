package douban

import (
	"os"
	"testing"
)

// Fixtures: live answers captured 2026-12-05 (lists cut to 3 items, scripts/comments removed from pages).

func read(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseTop250(t *testing.T) {
	p, err := parseCollection(read(t, "top250.json"), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 3 || !p.HasMore || p.Total == nil || *p.Total != 250 {
		t.Fatalf("page %+v", p)
	}
	it := p.Items[0]
	if it.ID != "1007305" || it.Title != "红楼梦" || it.Rank == nil || *it.Rank != 1 || it.Rating == nil || it.Rating.Text != "豆瓣 ★ 9.7" ||
		it.Rating.Count == nil || *it.Rating.Count < 1000 || it.CoverURL == nil || it.Year == nil || *it.Year != 1982 || it.Publisher == nil {
		t.Errorf("item %+v", it)
	}
	if len(it.Authors) != 1 || it.Authors[0] != "(清)曹雪芹 (清)无名氏" {
		t.Errorf("authors %q", it.Authors)
	}
}

func TestParseSearch(t *testing.T) {
	p, err := parseSearch(read(t, "search.json"), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 3 || !p.HasMore {
		t.Fatalf("page %+v", p)
	}
	it := p.Items[1]
	if it.ID != "2567698" || it.Title != "三体" || len(it.Authors) != 1 || it.Authors[0] != "刘慈欣" || *it.Year != 2008 || *it.Publisher != "重庆出版社" || it.Rank != nil {
		t.Errorf("item %+v", it)
	}
	if it.CoverURL == nil || *it.CoverURL == "" {
		t.Error("no cover")
	}
}

func TestParseChartAndLatest(t *testing.T) {
	p, err := parseList(read(t, "chart.html"), 1, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 3 || !p.HasMore {
		t.Fatalf("chart %d items, hasMore %v", len(p.Items), p.HasMore)
	}
	it := p.Items[0]
	if it.ID != "38461487" || it.Title != "落在我身上的雨" || *it.Rank != 1 || it.Rating == nil || it.Rating.Value != 9.1 || *it.Rating.Count != 4143 ||
		*it.Year != 2026 || *it.Publisher != "新星出版社" || it.Authors[0] != "陆庆屹" || *it.CoverURL != "https://img3.doubanio.com/view/subject/l/public/s35577760.jpg" {
		t.Errorf("chart item %+v", it)
	}
	if p.Items[2].Rank == nil || *p.Items[2].Rank != 3 {
		t.Errorf("rank of item 3: %v", p.Items[2].Rank)
	}
	l, err := parseList(read(t, "latest.html"), 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Items) != 3 || l.Items[0].Rank != nil || l.Items[0].Title != "个体生活：一项哲学挑战" || l.Items[0].Authors[0] != "[德] 吕迪格尔·萨弗兰斯基" {
		t.Errorf("latest %+v", l.Items[0])
	}
	if _, err := parseList([]byte("<html><title>登录豆瓣</title></html>"), 1, true); err == nil {
		t.Error("login page accepted")
	}
}

func TestParseDetail(t *testing.T) {
	d, err := parseDetail(read(t, "subject.html"), "3066477")
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "三体Ⅱ" || d.Authors[0] != "刘慈欣" || d.ISBN != "9787536693968" || d.Rating == nil || d.Rating.Text != "豆瓣 ★ 9.3" ||
		d.Description == nil || len(*d.Description) < 100 || d.Year == nil || *d.Year != 2008 || d.CoverURL == nil {
		t.Errorf("detail %+v", d)
	}
	found := false
	for _, e := range d.Extra {
		found = found || (e.Label == "ISBN" && e.Value == "9787536693968")
	}
	if !found {
		t.Errorf("extra %v", d.Extra)
	}
}

func TestSplitMeta(t *testing.T) {
	m := splitMeta("[美] 洛莉·戈特利布 / 张含笑 译 / 2021-7-28 / 上海文化出版社 / 68.00元 / 平装")
	if len(m.authors) != 1 || m.authors[0] != "[美] 洛莉·戈特利布" || *m.year != 2021 || *m.publisher != "上海文化出版社" {
		t.Errorf("%+v", m)
	}
}
