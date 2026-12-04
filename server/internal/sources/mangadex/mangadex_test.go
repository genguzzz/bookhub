package mangadex

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"bookhub/internal/config"
	"bookhub/internal/logx"
	"bookhub/internal/model"
)

func newTest(t *testing.T) *Source {
	return New(Deps{Config: &config.Config{}, Log: logx.Logger("test")})
}

func TestToItem(t *testing.T) {
	b, err := os.ReadFile("testdata/search.json")
	if err != nil {
		t.Fatal(err)
	}
	var ml mangaList
	if err := json.Unmarshal(b, &ml); err != nil {
		t.Fatal(err)
	}
	s := newTest(t)
	it := s.toItem(ml.Data[0])
	// zh alt title preferred over ja-ro main title
	if it.Title != "恋人手中四叶草" || it.CoverURL == nil || len(it.Authors) == 0 || it.Year == nil {
		t.Errorf("item = %+v", it)
	}
}

func TestBuildChapters(t *testing.T) {
	b, err := os.ReadFile("testdata/feed.json")
	if err != nil {
		t.Fatal(err)
	}
	var f feed
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	cs := BuildChapters(f.Data, []string{"zh", "en"})
	if len(cs) == 0 || cs[0].Number == nil || *cs[0].Number != 1 || cs[0].Pages == nil || cs[0].Group == nil {
		t.Fatalf("chapters = %+v", cs)
	}
	for i := 1; i < len(cs); i++ {
		if num(cs[i].Number) < num(cs[i-1].Number) {
			t.Errorf("not sorted at %d", i)
		}
	}
}

func TestPageRefRoundTrip(t *testing.T) {
	var r atHomeResp
	b, _ := os.ReadFile("testdata/athome.json")
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	ref := "ff4f79de-6102-4610-8327-539904cfe549/data/" + r.Chapter.Hash + "/" + r.Chapter.Data[0]
	if !pageRefRE.MatchString(ref) {
		t.Errorf("ref %q does not match", ref)
	}
	if _, _, err := newTest(t).FetchPage(context.Background(), model.PageRef{Index: 0, Ref: "../etc/passwd"}); err == nil {
		t.Error("bad ref accepted")
	}
}
