package metadata

import (
	"reflect"
	"testing"

	"bookhub/internal/model"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		kind model.Kind
		tags []string
		want []string
	}{
		{model.KindEbook, []string{"科幻", "刘慈欣", "硬科幻", "中国科幻", "小说"}, []string{"科幻"}},
		{model.KindEbook, []string{"心理学", "自我提升", "阿德勒"}, []string{"心理", "成长"}},
		{model.KindEbook, []string{"Science Fiction", "Smart phones"}, []string{"科幻"}},
		{model.KindEbook, []string{"smartness", "artistic"}, []string{}},
		{model.KindComic, []string{"日本", "熱血"}, []string{"热血"}},
		{model.KindEbook, []string{"熱血"}, []string{}},
		{model.KindEbook, []string{"历史", "明朝", "通俗历史"}, []string{"历史"}},
		{model.KindEbook, []string{"玄幻", "网络文学", "网络小说"}, []string{"奇幻", "网络文学"}},
	}
	for _, c := range cases {
		if got := Classify(c.kind, c.tags); !reflect.DeepEqual(got, c.want) {
			t.Errorf("Classify(%s, %v) = %v, want %v", c.kind, c.tags, got, c.want)
		}
	}
}
