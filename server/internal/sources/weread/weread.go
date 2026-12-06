// Package weread is the WeChat Read recommendation index (no downloads): the site's rankings, search and details,
// all from endpoints its web reader uses without login.
//
//	rankings  GET weread.qq.com/web/bookListInCategory/{category}?maxIndex={offset}&rank=1 (JSON, 20 per page;
//	          without rank=1 the list comes back empty)
//	search    GET weread.qq.com/web/search/global?keyword=&maxIdx={offset}&count=20 (JSON)
//	detail    GET weread.qq.com/web/bookDetail/{readerKey} (HTML; the book is in window.__INITIAL_STATE__.reader.bookInfo)
//
// Item ids are the reader keys from readerLink (/web/reader/{key}); /web/book/info?bookId= needs a login.
package weread

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"bookhub/internal/config"
	"bookhub/internal/model"
	"bookhub/internal/sources/httpx"
	"bookhub/internal/sources/srcutil"
)

const (
	ID      = "weread"
	name    = "微信读书"
	base    = "https://weread.qq.com"
	perPage = 20
	ua      = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Safari/605.1.15"
)

type Deps struct {
	Config *config.Config
	Log    *slog.Logger
}

type Source struct {
	d       Deps
	c       *http.Client
	pace    srcutil.Pacer
	lists   *srcutil.Memo[*model.SourcePage]
	details *srcutil.Memo[*model.SourceDetail]
}

func New(d Deps) *Source {
	return &Source{d: d, c: httpx.Plain(d.Config, ID, 30*time.Second), pace: srcutil.Pacer{Interval: 700 * time.Millisecond},
		lists: srcutil.NewMemo[*model.SourcePage](30*time.Minute, 200), details: srcutil.NewMemo[*model.SourceDetail](6*time.Hour, 500)}
}

func (s *Source) Info() model.SourceInfo {
	return model.SourceInfo{ID: ID, Name: name, Kind: model.KindEbook, Version: "1",
		Hosts: []string{"weread.qq.com", "cdn.weread.qq.com"}, Caps: model.SourceCaps{Search: true, Index: true}}
}

// sections = the site's ranking categories, in its order; ids are the category ids.
var sections = []model.ExploreSection{
	{ID: "rising", Title: "飙升榜"},
	{ID: "hot_search", Title: "热搜榜"},
	{ID: "newbook", Title: "新书榜"},
	{ID: "general_novel_rising", Title: "小说榜"},
	{ID: "all", Title: "总榜"},
	{ID: "newrating_publish", Title: "神作榜"},
	{ID: "newrating_potential_publish", Title: "神作潜力榜"},
}

func (s *Source) Sections(ctx context.Context) ([]model.ExploreSection, error) {
	return append([]model.ExploreSection(nil), sections...), nil
}

func (s *Source) Explore(ctx context.Context, sectionID string, page int) (*model.SourcePage, error) {
	known := false
	for _, sec := range sections {
		known = known || sec.ID == sectionID
	}
	if !known {
		return nil, model.Errorf(model.CodeNotFound, "微信读书没有这个榜单")
	}
	page = max(page, 1)
	p, err := s.lists.Do(fmt.Sprintf("x|%s|%d", sectionID, page), func() (*model.SourcePage, error) {
		b, err := s.get(ctx, fmt.Sprintf("%s/web/bookListInCategory/%s?maxIndex=%d&rank=1", base, sectionID, (page-1)*perPage))
		if err != nil {
			return nil, err
		}
		return parseList(b, page, true)
	})
	if err != nil {
		return nil, s.fail("explore", err)
	}
	return copyPage(p), nil
}

func (s *Source) Search(ctx context.Context, q model.Query) (*model.SourcePage, error) {
	term := strings.TrimSpace(q.Q)
	if term == "" {
		return nil, model.Errorf(model.CodeBadRequest, "请输入关键词")
	}
	page := max(q.Page, 1)
	p, err := s.lists.Do(fmt.Sprintf("s|%s|%d", term, page), func() (*model.SourcePage, error) {
		b, err := s.get(ctx, fmt.Sprintf("%s/web/search/global?keyword=%s&maxIdx=%d&count=%d", base, url.QueryEscape(term), (page-1)*perPage, perPage))
		if err != nil {
			return nil, err
		}
		return parseList(b, page, false)
	})
	if err != nil {
		return nil, s.fail("search", err)
	}
	return copyPage(p), nil
}

// keys are mostly hex, but newer books carry a "g" as a separator (cc932860813ab67c2g014597)
var keyRE = regexp.MustCompile(`^[0-9a-z]{8,40}$`)

func (s *Source) Detail(ctx context.Context, itemID string) (*model.SourceDetail, error) {
	if !keyRE.MatchString(itemID) {
		return nil, srcutil.BadID()
	}
	d, err := s.details.Do(itemID, func() (*model.SourceDetail, error) {
		b, err := s.get(ctx, base+"/web/bookDetail/"+itemID)
		if err != nil {
			return nil, err
		}
		return parseDetail(b, itemID)
	})
	if err != nil {
		return nil, s.fail("detail", err)
	}
	cp := *d
	return &cp, nil
}

func (s *Source) get(ctx context.Context, u string) ([]byte, error) {
	if err := s.pace.Wait(ctx); err != nil {
		return nil, err
	}
	b, _, err := httpx.Get(ctx, s.c, u, map[string]string{"User-Agent": ua, "Referer": base + "/", "Accept-Language": "zh-CN,zh;q=0.9"})
	var se *httpx.StatusError
	if errors.As(err, &se) && se.Status == http.StatusNotFound {
		return nil, model.Errorf(model.CodeNotFound, "微信读书上没有这本书").Wrap(err)
	}
	return b, err
}

func (s *Source) fail(op string, err error) error {
	var ue *model.UserError
	if !errors.As(err, &ue) {
		ue = httpx.NetError(name, err)
	}
	s.d.Log.Warn("weread failed", "op", op, "code", ue.Code, "err", err)
	return ue
}

func changed(what string, err error) error {
	return model.Errorf(model.CodeSourceError, "微信读书返回的%s无法识别，可能被拦截或改版", what).WithAction(model.ActionRetry, "重试").Wrap(err)
}

func copyPage(p *model.SourcePage) *model.SourcePage {
	cp := *p
	cp.Items = append([]model.SourceItem(nil), p.Items...)
	return &cp
}

// ---------- parsing ----------

type bookInfo struct {
	BookID          string `json:"bookId"`
	Title           string `json:"title"`
	Author          string `json:"author"`
	Translator      string `json:"translator"`
	Cover           string `json:"cover"`
	Intro           string `json:"intro"`
	Publisher       string `json:"publisher"`
	PublishTime     string `json:"publishTime"`
	ISBN            string `json:"isbn"`
	Category        string `json:"category"`
	ReaderLink      string `json:"readerLink"`
	NewRating       int    `json:"newRating"`
	NewRatingCount  int    `json:"newRatingCount"`
	NewRatingDetail struct {
		Title string `json:"title"`
	} `json:"newRatingDetail"`
	TotalWords int `json:"totalWords"`
	Finished   int `json:"finished"`
	IsPub      int `json:"ispub"`
}

var readerRE = regexp.MustCompile(`/web/reader/([0-9a-z]+)`)

func (b bookInfo) item() (model.SourceItem, bool) {
	m := readerRE.FindStringSubmatch(b.ReaderLink)
	if m == nil || strings.TrimSpace(b.Title) == "" {
		return model.SourceItem{}, false
	}
	it := model.SourceItem{SourceID: ID, ID: m[1], Kind: model.KindEbook, Title: strings.TrimSpace(b.Title), Authors: splitAuthors(b.Author),
		Formats: []string{}, Tags: []string{}, Publisher: srcutil.Str(b.Publisher),
		Description: srcutil.Str(b.Intro), CoverURL: srcutil.Str(largeCover(b.Cover)), URL: srcutil.Str(base + "/web/bookDetail/" + m[1])}
	if len(b.PublishTime) >= 4 {
		it.Year = srcutil.Int(b.PublishTime[:4])
	}
	// newRating is the recommendation score in per mille (930 = 93.0%)
	it.Rating = srcutil.Rating("推荐值", float64(b.NewRating)/10, 100, b.NewRatingCount)
	if c := strings.TrimSpace(b.Category); c != "" {
		it.Tags = append(it.Tags, c)
	}
	return it, true
}

// largeCover: list covers come as s_… (~12 KB, too small for a card); t6_ is the detail size (~120 KB; t9_ is ~330 KB).
func largeCover(u string) string {
	u = strings.Replace(u, "http://", "https://", 1)
	i := strings.LastIndex(u, "/")
	if i < 0 {
		return u
	}
	file := u[i+1:]
	for _, p := range []string{"s_", "t7_", "t9_"} {
		if strings.HasPrefix(file, p) {
			return u[:i+1] + "t6_" + strings.TrimPrefix(file, p)
		}
	}
	return u
}

var authorSplitRE = regexp.MustCompile(`\s+|[、,，]`)

// splitAuthors: "Roger Lowenstein", "Liu Cixin et al.", "[US]A, B" (Chinese punctuation and markers).
func splitAuthors(s string) []string {
	out := []string{}
	for _, p := range authorSplitRE.Split(strings.TrimSpace(s), -1) {
		if p = strings.TrimSpace(p); p != "" && p != "等" && p != "著" {
			out = append(out, p)
		}
	}
	return out
}

// parseList reads a ranking (books[].bookInfo, searchIdx = rank) or a search answer (the same shape).
func parseList(b []byte, page int, ranked bool) (*model.SourcePage, error) {
	var r struct {
		Books []struct {
			SearchIdx int      `json:"searchIdx"`
			Type      int      `json:"type"`
			BookInfo  bookInfo `json:"bookInfo"`
		} `json:"books"`
		HasMore    int    `json:"hasMore"`
		TotalCount *int   `json:"totalCount"`
		ErrCode    int    `json:"errCode"`
		ErrMsg     string `json:"errMsg"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, changed("列表", err)
	}
	if r.ErrCode != 0 {
		return nil, model.Errorf(model.CodeSourceError, "微信读书返回错误：%s", r.ErrMsg).WithAction(model.ActionRetry, "重试")
	}
	out := &model.SourcePage{Items: []model.SourceItem{}, Page: page, HasMore: r.HasMore == 1, Total: r.TotalCount}
	for _, x := range r.Books {
		if x.Type != 0 { // 0 = book; others are albums, authors, articles
			continue
		}
		it, ok := x.BookInfo.item()
		if !ok {
			continue
		}
		if ranked {
			it.Rank = srcutil.Rank(x.SearchIdx)
		}
		out.Items = append(out.Items, it)
	}
	return out, nil
}

var stateRE = regexp.MustCompile(`(?s)window\.__INITIAL_STATE__\s*=\s*(\{.*?\});\s*\(function`)

func parseDetail(b []byte, key string) (*model.SourceDetail, error) {
	m := stateRE.FindSubmatch(b)
	if m == nil {
		return nil, changed("书籍页面", fmt.Errorf("no __INITIAL_STATE__ (%s)", httpx.Snippet(b)))
	}
	var st struct {
		Reader struct {
			BookInfo *bookInfo `json:"bookInfo"`
		} `json:"reader"`
	}
	if err := json.Unmarshal(m[1], &st); err != nil {
		return nil, changed("书籍页面", err)
	}
	bi := st.Reader.BookInfo
	if bi == nil || bi.Title == "" {
		return nil, model.Errorf(model.CodeNotFound, "微信读书上没有这本书")
	}
	if bi.ReaderLink == "" {
		bi.ReaderLink = base + "/web/reader/" + key
	}
	it, ok := bi.item()
	if !ok {
		return nil, changed("书籍页面", fmt.Errorf("book without reader link"))
	}
	d := &model.SourceDetail{SourceItem: it, Extra: []model.LabelValue{}, AltTitles: []string{}}
	if bi.Translator != "" {
		d.Extra = append(d.Extra, model.LabelValue{Label: "译者", Value: bi.Translator})
	}
	if len(bi.PublishTime) >= 10 {
		d.Extra = append(d.Extra, model.LabelValue{Label: "出版时间", Value: bi.PublishTime[:10]})
	}
	if bi.TotalWords > 0 {
		d.Extra = append(d.Extra, model.LabelValue{Label: "字数", Value: fmt.Sprintf("%.1f 万字", float64(bi.TotalWords)/10000)})
	}
	if bi.NewRatingDetail.Title != "" {
		d.Extra = append(d.Extra, model.LabelValue{Label: "评价", Value: bi.NewRatingDetail.Title})
	}
	if isbn := strings.TrimSpace(bi.ISBN); isbn != "" {
		d.ISBN = isbn
		d.Extra = append(d.Extra, model.LabelValue{Label: "ISBN", Value: isbn})
	}
	return d, nil
}

var (
	_ model.Source   = (*Source)(nil)
	_ model.Explorer = (*Source)(nil)
)
