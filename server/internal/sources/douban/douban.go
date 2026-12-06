// Package douban is the Douban Books recommendation index (no downloads): rankings, new books, search and details.
//
//	Top 250   GET m.douban.com/rexxar/api/v2/subject_collection/book_top250/items?start=&count=20 (JSON, Referer m.douban.com)
//	monthly   GET book.douban.com/chart?subcat=all|novel|literary&p=N (HTML, 20 per page; all ≈ 60 books, the
//	          subcats filter that list: novel/literary ≈ 20, history/social/art/comics ≈ 5, so those are left out)
//	new books GET book.douban.com/latest?p=N (HTML, same list markup)
//	search    GET m.douban.com/rexxar/api/v2/search/book?q=&start=&count=20 (JSON)
//	detail    GET book.douban.com/subject/{id}/ (HTML, parsed by metadata.ParseDoubanSubject)
//
// The rexxar collections book_fiction / book_nonfiction / book_latest still answer but stopped updating in 2021,
// and the weekly fiction/non-fiction lists are gone from the site; the monthly chart replaced them.
package douban

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"

	"bookhub/internal/config"
	"bookhub/internal/metadata"
	"bookhub/internal/model"
	"bookhub/internal/sources/httpx"
	"bookhub/internal/sources/srcutil"
)

const (
	ID      = "douban"
	name    = "豆瓣读书"
	perPage = 20
	rexxar  = "https://m.douban.com/rexxar/api/v2"
	web     = "https://book.douban.com"
	// a Safari UA: book.douban.com and m.douban.com answer non-browser agents with a 403 / login page
	desktopUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Safari/605.1.15"
	mobileUA  = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1"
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
	return &Source{d: d, c: httpx.Plain(d.Config, ID, 30*time.Second), pace: srcutil.Pacer{Interval: time.Second},
		lists: srcutil.NewMemo[*model.SourcePage](30*time.Minute, 200), details: srcutil.NewMemo[*model.SourceDetail](6*time.Hour, 500)}
}

func (s *Source) Info() model.SourceInfo {
	return model.SourceInfo{ID: ID, Name: name, Kind: model.KindEbook, Version: "1",
		Hosts: []string{"book.douban.com", "m.douban.com", "img*.doubanio.com"},
		Caps:  model.SourceCaps{Search: true, Index: true}}
}

type section struct {
	id, title, chart string // chart = book.douban.com/chart subcat ("" = not a chart)
}

// sections in display order; ids are stable (clients remember them).
var sections = []section{
	{id: "top250", title: "Top 250"},
	{id: "chart", title: "月度热门", chart: "all"},
	{id: "chart_novel", title: "热门小说", chart: "novel"},
	{id: "chart_literary", title: "热门文学", chart: "literary"},
	{id: "latest", title: "新书速递"},
}

func (s *Source) Sections(ctx context.Context) ([]model.ExploreSection, error) {
	out := make([]model.ExploreSection, 0, len(sections))
	for _, sec := range sections {
		out = append(out, model.ExploreSection{ID: sec.id, Title: sec.title})
	}
	return out, nil
}

func (s *Source) Explore(ctx context.Context, sectionID string, page int) (*model.SourcePage, error) {
	page = max(page, 1)
	var sec *section
	for i := range sections {
		if sections[i].id == sectionID {
			sec = &sections[i]
		}
	}
	if sec == nil {
		return nil, model.Errorf(model.CodeNotFound, "豆瓣读书没有这个榜单")
	}
	p, err := s.lists.Do(fmt.Sprintf("x|%s|%d", sectionID, page), func() (*model.SourcePage, error) {
		switch {
		case sec.id == "top250":
			b, err := s.get(ctx, fmt.Sprintf("%s/subject_collection/book_top250/items?start=%d&count=%d", rexxar, (page-1)*perPage, perPage), true)
			if err != nil {
				return nil, err
			}
			return parseCollection(b, page)
		case sec.chart != "":
			b, err := s.get(ctx, fmt.Sprintf("%s/chart?subcat=%s&p=%d", web, sec.chart, page), false)
			if err != nil {
				return nil, err
			}
			return parseList(b, page, true)
		default:
			b, err := s.get(ctx, fmt.Sprintf("%s/latest?p=%d", web, page), false)
			if err != nil {
				return nil, err
			}
			return parseList(b, page, false)
		}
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
		b, err := s.get(ctx, fmt.Sprintf("%s/search/book?q=%s&start=%d&count=%d", rexxar, url.QueryEscape(term), (page-1)*perPage, perPage), true)
		if err != nil {
			return nil, err
		}
		return parseSearch(b, page)
	})
	if err != nil {
		return nil, s.fail("search", err)
	}
	return copyPage(p), nil
}

var idRE = regexp.MustCompile(`^\d{1,12}$`)

func (s *Source) Detail(ctx context.Context, itemID string) (*model.SourceDetail, error) {
	if !idRE.MatchString(itemID) {
		return nil, srcutil.BadID()
	}
	d, err := s.details.Do(itemID, func() (*model.SourceDetail, error) {
		b, err := s.get(ctx, web+"/subject/"+itemID+"/", false)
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

// get fetches one page after the pacer; api=true sends the rexxar headers (mobile UA + Referer).
func (s *Source) get(ctx context.Context, u string, api bool) ([]byte, error) {
	if err := s.pace.Wait(ctx); err != nil {
		return nil, err
	}
	hdr := map[string]string{"User-Agent": desktopUA, "Accept-Language": "zh-CN,zh;q=0.9", "Accept": "text/html"}
	if api {
		hdr = map[string]string{"User-Agent": mobileUA, "Referer": "https://m.douban.com/book/", "Accept": "application/json"}
	}
	b, _, err := httpx.Get(ctx, s.c, u, hdr)
	var se *httpx.StatusError
	if errors.As(err, &se) && se.Status == http.StatusNotFound {
		return nil, model.Errorf(model.CodeNotFound, "豆瓣读书上没有这本书").Wrap(err)
	}
	return b, err
}

func (s *Source) fail(op string, err error) error {
	var ue *model.UserError
	if !errors.As(err, &ue) {
		ue = httpx.NetError(name, err)
	}
	s.d.Log.Warn("douban failed", "op", op, "code", ue.Code, "err", err)
	return ue
}

// changed is the error for an answer the parser does not recognise (blocked, a login page, or a new layout).
func changed(what string, err error) error {
	return model.Errorf(model.CodeSourceError, "豆瓣读书返回的%s无法识别，可能被拦截或改版", what).WithAction(model.ActionRetry, "重试").Wrap(err)
}

func copyPage(p *model.SourcePage) *model.SourcePage {
	cp := *p
	cp.Items = append([]model.SourceItem(nil), p.Items...)
	return &cp
}

// ---------- parsing ----------

type rating struct {
	Value float64 `json:"value"`
	Count int     `json:"count"`
}

type subject struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	CardSubtitle string `json:"card_subtitle"`
	CoverURL     string `json:"cover_url"`
	Pic          struct {
		Large  string `json:"large"`
		Normal string `json:"normal"`
	} `json:"pic"`
	Rating      *rating `json:"rating"`
	RankValue   int     `json:"rank_value"`
	Description string  `json:"description"`
	Abstract    string  `json:"abstract"`
}

func (j subject) item() model.SourceItem {
	it := item(j.ID, j.Title)
	meta := splitMeta(j.CardSubtitle)
	it.Authors, it.Year, it.Publisher = meta.authors, meta.year, meta.publisher
	it.CoverURL = srcutil.Str(firstNonEmpty(j.Pic.Large, largeCover(j.CoverURL), j.Pic.Normal))
	if j.Rating != nil {
		it.Rating = ratingOf(j.Rating.Value, j.Rating.Count)
	}
	it.Rank = srcutil.Rank(j.RankValue)
	return it
}

func item(id, title string) model.SourceItem {
	return model.SourceItem{SourceID: ID, ID: id, Kind: model.KindEbook, Title: strings.TrimSpace(title), Authors: []string{},
		Formats: []string{}, Tags: []string{}, URL: srcutil.Str(web + "/subject/" + id + "/")}
}

func ratingOf(v float64, count int) *model.Rating { return srcutil.Rating("豆瓣", v, 10, count) }

// largeCover turns a list-size cover (/view/subject/s/ or /m/) into the large one.
func largeCover(u string) string {
	for _, sz := range []string{"/s/public/", "/m/public/"} {
		u = strings.Replace(u, sz, "/l/public/", 1)
	}
	return u
}

func parseCollection(b []byte, page int) (*model.SourcePage, error) {
	var r struct {
		Start int       `json:"start"`
		Total int       `json:"total"`
		Items []subject `json:"subject_collection_items"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, changed("榜单", err)
	}
	out := &model.SourcePage{Items: []model.SourceItem{}, Page: page, HasMore: r.Start+len(r.Items) < r.Total}
	out.Total = &r.Total
	for _, j := range r.Items {
		if j.ID == "" {
			continue
		}
		it := j.item()
		it.Description = srcutil.Str(j.Description)
		out.Items = append(out.Items, it)
	}
	return out, nil
}

func parseSearch(b []byte, page int) (*model.SourcePage, error) {
	var r struct {
		Start int `json:"start"`
		Total int `json:"total"`
		Items []struct {
			Layout string  `json:"layout"`
			Target subject `json:"target"`
		} `json:"items"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, changed("搜索结果", err)
	}
	out := &model.SourcePage{Items: []model.SourceItem{}, Page: page, HasMore: r.Start+len(r.Items) < r.Total}
	out.Total = &r.Total
	for _, x := range r.Items {
		if x.Layout != "subject" || !idRE.MatchString(x.Target.ID) {
			continue
		}
		out.Items = append(out.Items, x.Target.item())
	}
	return out, nil
}

var (
	subjectURLRE = regexp.MustCompile(`/subject/(\d+)/`)
	votesRE      = regexp.MustCompile(`(\d+)\s*人评价`)
	dateRE       = regexp.MustCompile(`^\d{4}(-\d{1,2}){0,2}$`)
)

// parseList reads the list markup shared by /chart and /latest: li.media with h2 > a (title, subject link),
// img.subject-cover, p.subject-abstract "author / 2026-8 / publisher / price / binding", the rating line, and on the chart
// strong.green-num-box (the rank).
func parseList(b []byte, page int, ranked bool) (*model.SourcePage, error) {
	doc, err := srcutil.Parse(b)
	if err != nil {
		return nil, changed("页面", err)
	}
	list := srcutil.Find(doc, srcutil.TagClass("ul", "chart-dashed-list"))
	if list == nil {
		return nil, changed("页面", fmt.Errorf("no chart-dashed-list (%s)", srcutil.Title(doc)))
	}
	out := &model.SourcePage{Items: []model.SourceItem{}, Page: page}
	for _, li := range srcutil.FindAll(list, srcutil.TagClass("li", "media")) {
		h2 := srcutil.Find(li, srcutil.Tag("h2"))
		a := srcutil.Find(h2, srcutil.Tag("a"))
		if a == nil {
			continue
		}
		m := subjectURLRE.FindStringSubmatch(srcutil.Attr(a, "href"))
		if m == nil {
			continue
		}
		it := item(m[1], srcutil.Text(a))
		if img := srcutil.Find(li, srcutil.TagClass("img", "subject-cover")); img != nil {
			it.CoverURL = srcutil.Str(largeCover(srcutil.Attr(img, "src")))
		}
		meta := splitMeta(srcutil.Text(srcutil.Find(li, srcutil.TagClass("p", "subject-abstract"))))
		it.Authors, it.Year, it.Publisher = meta.authors, meta.year, meta.publisher
		if r := srcutil.Find(li, srcutil.TagClass("p", "subject-rating")); r != nil {
			v, _ := strconv.ParseFloat(srcutil.Text(srcutil.Find(r, srcutil.TagClass("span", "font-small"))), 64)
			votes := 0
			if vm := votesRE.FindStringSubmatch(srcutil.Text(r)); vm != nil {
				votes, _ = strconv.Atoi(vm[1])
			}
			it.Rating = ratingOf(v, votes)
		}
		if ranked {
			if n := srcutil.Find(li, srcutil.TagClass("strong", "green-num-box")); n != nil {
				it.Rank = srcutil.Int(srcutil.Text(n))
			}
		}
		for _, t := range srcutil.FindAll(li, srcutil.TagClass("span", "tag")) {
			if v := srcutil.Text(t); v != "" {
				it.Tags = append(it.Tags, v)
			}
		}
		out.Items = append(out.Items, it)
	}
	out.HasMore = srcutil.Find(doc, func(n *html.Node) bool {
		return n.Type == html.ElementNode && n.Data == "link" && srcutil.Attr(n, "rel") == "next"
	}) != nil
	return out, nil
}

type meta struct {
	authors   []string
	year      *int
	publisher *string
}

// splitMeta reads "[US] author / translator <translated-by mark> / 2021-7 / publisher / 45.00 yuan / paperback" (pages) or "author / 2021 / publisher" (rexxar):
// the parts before the date are people (translators, marked with the "translated by" suffix, are left out), the part after it the publisher.
func splitMeta(s string) meta {
	var m meta
	m.authors = []string{}
	parts := strings.Split(s, " / ")
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if dateRE.MatchString(p) {
			m.year = srcutil.Int(p[:4])
			if i+1 < len(parts) {
				m.publisher = srcutil.Str(parts[i+1])
			}
			for _, a := range parts[:i] {
				if a = strings.TrimSpace(a); a != "" && !strings.HasSuffix(a, "译") {
					m.authors = append(m.authors, a)
				}
			}
			return m
		}
	}
	if len(parts) > 0 && strings.TrimSpace(parts[0]) != "" {
		m.authors = append(m.authors, strings.TrimSpace(parts[0]))
	}
	return m
}

var (
	votesPageRE = regexp.MustCompile(`property="v:votes">(\d+)<`)
	pagesRE     = regexp.MustCompile(`<span class="pl">页数:</span>\s*(\d+)`)
	transRE     = regexp.MustCompile(`(?s)<span class="pl">\s*译者</span>:?\s*(.*?)<br`)
	tagRE       = regexp.MustCompile(`<[^>]+>`)
)

func parseDetail(b []byte, id string) (*model.SourceDetail, error) {
	page := string(b)
	c, err := metadata.ParseDoubanSubject(page, id)
	if err != nil {
		return nil, changed("书籍页面", err)
	}
	it := item(id, c.Title)
	it.Authors = c.Authors
	it.Publisher = c.Publisher
	it.Description = c.Description
	it.CoverURL = c.CoverURL
	if c.CoverURL != nil {
		it.CoverURL = srcutil.Str(largeCover(*c.CoverURL))
	}
	it.Tags = c.Tags
	if c.PublishedDate != nil && len(*c.PublishedDate) >= 4 {
		it.Year = srcutil.Int((*c.PublishedDate)[:4])
	}
	if c.Rating != nil {
		votes := 0
		if m := votesPageRE.FindStringSubmatch(page); m != nil {
			votes, _ = strconv.Atoi(m[1])
		}
		it.Rating = ratingOf(*c.Rating, votes)
	}
	d := &model.SourceDetail{SourceItem: it, Extra: []model.LabelValue{}, AltTitles: []string{}}
	if c.Subtitle != nil {
		d.Extra = append(d.Extra, model.LabelValue{Label: "副标题", Value: *c.Subtitle})
	}
	if m := transRE.FindStringSubmatch(page); m != nil {
		if t := strings.Join(strings.Fields(html.UnescapeString(tagRE.ReplaceAllString(m[1], ""))), " "); t != "" {
			d.Extra = append(d.Extra, model.LabelValue{Label: "译者", Value: t})
		}
	}
	if c.PublishedDate != nil {
		d.Extra = append(d.Extra, model.LabelValue{Label: "出版时间", Value: *c.PublishedDate})
	}
	if m := pagesRE.FindStringSubmatch(page); m != nil {
		d.Extra = append(d.Extra, model.LabelValue{Label: "页数", Value: m[1]})
	}
	if c.Series != nil && c.Series.Name != "" {
		d.Extra = append(d.Extra, model.LabelValue{Label: "丛书", Value: c.Series.Name})
	}
	if c.ISBN != nil {
		d.ISBN = *c.ISBN
		d.Extra = append(d.Extra, model.LabelValue{Label: "ISBN", Value: *c.ISBN})
	}
	return d, nil
}

var coverHostRE = regexp.MustCompile(`^img\d*\.doubanio\.com$`)

// FetchCover serves covers through the registry's cover proxy: img*.doubanio.com answers 418 without a douban
// Referer (browsers send none to it, or another site's).
func (s *Source) FetchCover(ctx context.Context, ref string) (io.ReadCloser, string, error) {
	u, err := url.Parse(ref)
	if err != nil || u.Scheme != "https" || !coverHostRE.MatchString(u.Host) {
		return nil, "", model.Errorf(model.CodeBadRequest, "无效的封面地址")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ref, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", desktopUA)
	req.Header.Set("Referer", web+"/")
	resp, err := s.c.Do(req)
	if err != nil {
		return nil, "", s.fail("cover", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, "", s.fail("cover", &httpx.StatusError{URL: ref, Status: resp.StatusCode})
	}
	return resp.Body, resp.Header.Get("Content-Type"), nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

var (
	_ model.Source       = (*Source)(nil)
	_ model.Explorer     = (*Source)(nil)
	_ model.CoverFetcher = (*Source)(nil)
)
