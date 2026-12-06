package weread

import (
	"os"
	"testing"
)

// Fixtures: live answers captured 2026-12-05 (lists cut to 3 books; detail.html keeps only reader.bookInfo of the
// page's __INITIAL_STATE__).

func read(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseRanking(t *testing.T) {
	p, err := parseList(read(t, "rising.json"), 1, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 3 || !p.HasMore {
		t.Fatalf("page %+v", p)
	}
	it := p.Items[0]
	if it.ID != "0ef32320543c290efcb91aa" || it.Title != "巴菲特传（纪念版）" || *it.Rank != 1 || it.Rating == nil || it.Rating.Text != "推荐值 87%" ||
		it.Authors[0] != "罗杰·洛温斯坦" || it.Year == nil || *it.Year != 2013 || it.Description == nil {
		t.Errorf("item %+v rating %+v", it, it.Rating)
	}
	if it.CoverURL == nil || *it.CoverURL != "https://cdn.weread.qq.com/weread/cover/88/yuewen_277545/t6_yuewen_2775451694773325.jpg" {
		t.Errorf("cover %v", *it.CoverURL)
	}
	if r := p.Items[1].Rating; r == nil || r.Text != "推荐值 88.3%" {
		t.Errorf("rating %+v", r)
	}
}

func TestParseSearch(t *testing.T) {
	p, err := parseList(read(t, "search.json"), 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 3 || p.Items[0].Title != "三体全集（全三册）" || p.Items[0].Rank != nil || *p.Items[0].Publisher != "重庆出版社" {
		t.Fatalf("search %+v", p.Items)
	}
	if p.Items[1].Rating != nil {
		t.Errorf("unrated book got %+v", p.Items[1].Rating)
	}
	if _, err := parseList([]byte(`{"errCode":-2010,"errMsg":"用户不存在"}`), 1, false); err == nil {
		t.Error("error answer accepted")
	}
}

func TestParseDetail(t *testing.T) {
	d, err := parseDetail(read(t, "detail.html"), "ce032b305a9bc1ce0b0dd2a")
	if err != nil {
		t.Fatal(err)
	}
	if d.ID != "ce032b305a9bc1ce0b0dd2a" || d.Title != "三体全集（全三册）" || d.Authors[0] != "刘慈欣" || *d.Publisher != "重庆出版社" ||
		d.Rating == nil || d.Rating.Text != "推荐值 93%" || *d.Rating.Count < 1000 || len(d.Extra) < 2 {
		t.Errorf("detail %+v extra %v", d, d.Extra)
	}
	if _, err := parseDetail([]byte("<html>login</html>"), "ab12cd34"); err == nil {
		t.Error("page without state accepted")
	}
}

func TestLargeCover(t *testing.T) {
	if got := largeCover("http://cdn.weread.qq.com/weread/cover/80/x/s_y.jpg"); got != "https://cdn.weread.qq.com/weread/cover/80/x/t6_y.jpg" {
		t.Error(got)
	}
}

// Newer books have a "g" in the reader key; cutting the key at it gave a 404 ("this book is not on WeChat Read").
func TestReaderKeyWithG(t *testing.T) {
	it, ok := bookInfo{Title: "长安的荔枝", ReaderLink: "https://weread.qq.com/web/reader/cc932860813ab67c2g014597"}.item()
	if !ok || it.ID != "cc932860813ab67c2g014597" {
		t.Fatalf("id %q ok %v", it.ID, ok)
	}
	if !keyRE.MatchString(it.ID) {
		t.Errorf("keyRE rejects %q", it.ID)
	}
}
