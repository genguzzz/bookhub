package tasks

import (
	"testing"

	"bookhub/internal/model"
)

func TestSeriesName(t *testing.T) {
	for in, want := range map[string]string{
		"[Group] 进击的巨人 第01-34卷 (Digital)":                             "进击的巨人",
		"棋魂漫画.英文版.Hikaru no Go manhua (2009) (Digital) (Rillant).cbz": "棋魂漫画 英文版 Hikaru no Go manhua",
		"Berserk v01-41 (Digital) [CBZ]":                              "Berserk",
		"【漫画】海贼王 全100卷 完结":                                            "海贼王",
		"[x]":                                                         "[x]",
	} {
		if got := seriesName(in); got != want {
			t.Errorf("seriesName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestVolumeOf(t *testing.T) {
	n := 7.0
	d := &model.SourceDetail{Chapters: []model.Chapter{{ID: "f3", Number: &n}}}
	if v := volumeOf(d, torrentFile{Index: 3, Name: "x/a.cbz"}, 0); *v != 7 {
		t.Fatalf("from detail: %v", *v)
	}
	if v := volumeOf(d, torrentFile{Index: 1, Name: "x/Berserk 012.cbz"}, 0); *v != 12 {
		t.Fatalf("from name: %v", *v)
	}
	if v := volumeOf(d, torrentFile{Index: 2, Name: "x/extra.cbz"}, 4); *v != 5 {
		t.Fatalf("position: %v", *v)
	}
}
