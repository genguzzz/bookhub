package api

import (
	"reflect"
	"testing"

	"bookhub/internal/model"
)

func TestFindQueries(t *testing.T) {
	d := &model.SourceDetail{SourceItem: model.SourceItem{Kind: model.KindEbook, Title: "两京十五日（全集｜同名影视原著）", Authors: []string{"马伯庸"}, ISBN: "9787559455000"}}
	want := []string{"两京十五日 马伯庸", "两京十五日", "9787559455000"}
	if got := findQueries(d); !reflect.DeepEqual(got, want) {
		t.Errorf("ebook: %q", got)
	}
	c := &model.SourceDetail{SourceItem: model.SourceItem{Kind: model.KindComic, Title: "進擊的巨人", Authors: []string{"諫山創"}},
		AltTitles: []string{"進撃の巨人", "Shingeki no Kyojin", "進擊的巨人"}}
	want = []string{"進擊的巨人", "進撃の巨人", "Shingeki no Kyojin"}
	if got := findQueries(c); !reflect.DeepEqual(got, want) {
		t.Errorf("comic: %q", got)
	}
	if got := cleanTitle("[美] 洛莉·戈特利布"); got != "洛莉·戈特利布" {
		t.Errorf("clean author %q", got)
	}
	if got := cleanTitle("（全集）"); got != "（全集）" {
		t.Errorf("all-bracket title %q", got)
	}
}
