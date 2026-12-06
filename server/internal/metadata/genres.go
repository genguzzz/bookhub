package metadata

import (
	"strings"

	"bookhub/internal/model"
)

// Genre is one entry of THE genre list (docs/DESIGN.md §8 "Index"): the Category filter of bookhub. A book's genres are
// derived from its tags (Douban member tags, Open Library subjects, source tags), so they follow every tag change;
// they are never edited directly. A tag matches when it contains a keyword (case-insensitive).
type Genre struct {
	Name     string
	Kinds    []model.Kind
	Keywords []string
	// Not: a tag containing one of these never counts for this genre (web fiction is not literature)
	Not []string
}

var (
	ebook = []model.Kind{model.KindEbook}
	comic = []model.Kind{model.KindComic}
	both  = []model.Kind{model.KindEbook, model.KindComic}
)

// Genres in display order.
var Genres = []Genre{
	{"科幻", both, []string{"科幻", "science fiction", "sci-fi", "scifi", "赛博朋克", "賽博朋克", "cyberpunk", "太空歌剧", "space opera", "机甲", "機甲", "mecha"}, nil},
	{"奇幻", both, []string{"奇幻", "魔幻", "fantasy", "玄幻", "仙侠", "仙俠", "修真", "修仙", "異世界", "异世界", "isekai", "魔法"}, nil},
	{"武侠", ebook, []string{"武侠", "武俠", "江湖", "金庸", "古龙"}, nil},
	{"推理", both, []string{"推理", "悬疑", "懸疑", "侦探", "偵探", "mystery", "detective", "犯罪", "crime", "惊悚", "驚悚", "thriller"}, nil},
	{"恐怖", both, []string{"恐怖", "灵异", "靈異", "horror", "怪谈", "怪談"}, nil},
	{"言情", ebook, []string{"言情", "爱情", "愛情", "romance", "恋爱", "戀愛"}, nil},
	{"文学", ebook, []string{"文学", "文學", "literature", "名著", "经典", "經典", "classic", "散文", "随笔", "隨筆", "诗歌", "詩歌", "诗词", "poetry", "短篇"}, []string{"网络", "網絡", "轻小说", "輕小說", "儿童", "兒童"}},
	{"网络文学", ebook, []string{"网络小说", "網絡小說", "网络文学", "网文", "起点", "爽文", "穿越", "重生", "系统流", "都市"}, nil},
	{"轻小说", ebook, []string{"轻小说", "輕小說", "light novel", "ライトノベル"}, nil},
	{"历史", both, []string{"历史", "歷史", "history", "史学", "古代", "明朝", "清朝", "三国", "二战"}, nil},
	{"传记", ebook, []string{"传记", "傳記", "biography", "回忆录", "回憶錄", "memoir", "自传", "自傳"}, nil},
	{"哲学", ebook, []string{"哲学", "哲學", "philosophy", "思想"}, nil},
	{"心理", ebook, []string{"心理", "psychology"}, nil},
	{"社会", ebook, []string{"社会", "社會", "sociology", "人类学", "anthropology", "女性主义", "文化"}, nil},
	{"政治", ebook, []string{"政治", "politics", "国际关系", "國際關係", "军事", "軍事"}, nil},
	{"经济", ebook, []string{"经济", "經濟", "economics", "金融", "finance", "投资", "投資", "investing", "商业", "商業", "business", "管理", "management", "营销"}, nil},
	{"成长", ebook, []string{"自我提升", "成长", "成長", "励志", "勵志", "self-help", "效率", "习惯", "習慣", "沟通", "溝通", "思维", "思維", "认知"}, nil},
	{"科普", ebook, []string{"科普", "popular science", "科学", "科學", "物理", "数学", "數學", "生物", "宇宙", "天文", "physics", "mathematics"}, nil},
	{"技术", ebook, []string{"编程", "programming", "计算机", "計算機", "computer", "python", "算法", "algorithm", "软件", "software", "互联网", "人工智能", "machine learning"}, nil},
	{"艺术", ebook, []string{"艺术", "藝術", "art", "设计", "設計", "design", "摄影", "攝影", "音乐", "音樂", "电影", "電影"}, nil},
	{"童书", ebook, []string{"童书", "童書", "儿童", "兒童", "绘本", "繪本", "children"}, nil},
	{"热血", comic, []string{"热血", "熱血", "action", "战斗", "戰鬥", "格斗", "格鬥", "冒险", "冒險", "adventure", "少年"}, nil},
	{"恋爱", comic, []string{"恋爱", "戀愛", "romance", "爱情", "愛情", "少女", "后宫", "後宮", "harem"}, nil},
	{"搞笑", comic, []string{"搞笑", "comedy", "喜剧", "喜劇", "爆笑"}, nil},
	{"校园", comic, []string{"校园", "校園", "school"}, nil},
	{"日常", comic, []string{"日常", "slice of life", "治愈", "治癒", "美食"}, nil},
	{"运动", comic, []string{"运动", "運動", "sports", "体育", "體育", "竞技", "競技"}, nil},
	{"百合", comic, []string{"百合", "yuri", "girls' love"}, nil},
	{"耽美", comic, []string{"耽美", "boys' love", "bl"}, nil},
}

// Classify returns the genres of a book of `kind` with these tags, in list order.
func Classify(kind model.Kind, tags []string) []string {
	low := make([]string, 0, len(tags))
	for _, t := range tags {
		if t = strings.ToLower(strings.TrimSpace(t)); t != "" {
			low = append(low, t)
		}
	}
	out := []string{}
	for _, g := range Genres {
		if !hasKind(g.Kinds, kind) {
			continue
		}
	match:
		for _, t := range low {
			if excluded(t, g.Not) {
				continue
			}
			for _, k := range g.Keywords {
				if matchTag(t, k) {
					out = append(out, g.Name)
					break match
				}
			}
		}
	}
	return out
}

// matchTag: Chinese keywords match inside a tag ("hard SF" ⊃ "SF"); Latin ones as whole words (art ∌ smart).
func matchTag(tag, kw string) bool {
	if kw[0] >= 0x80 {
		return strings.Contains(tag, kw)
	}
	i := strings.Index(tag, kw)
	for i >= 0 {
		before := i == 0 || !isWordByte(tag[i-1])
		end := i + len(kw)
		after := end == len(tag) || !isWordByte(tag[end])
		if before && after {
			return true
		}
		next := strings.Index(tag[i+1:], kw)
		if next < 0 {
			break
		}
		i += 1 + next
	}
	return false
}

func excluded(tag string, not []string) bool {
	for _, n := range not {
		if strings.Contains(tag, n) {
			return true
		}
	}
	return false
}

func isWordByte(b byte) bool { return b >= 'a' && b <= 'z' || b >= '0' && b <= '9' }

// GenreNames lists the genre names for a kind ("" = all), in order.
func GenreNames(kind model.Kind) []string {
	out := []string{}
	for _, g := range Genres {
		if kind == "" || hasKind(g.Kinds, kind) {
			out = append(out, g.Name)
		}
	}
	return out
}
