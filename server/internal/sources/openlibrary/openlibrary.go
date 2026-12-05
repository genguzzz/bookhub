// Package openlibrary is the Open Library recommendation index (no downloads): trending lists, search and work
// details from the public JSON API.
//
//	trending  GET openlibrary.org/trending/{daily|weekly|monthly|yearly}.json?limit=20&page=N (forever.json answers
//	          HTTP 500; trending works carry no ratings)
//	search    GET openlibrary.org/search.json?q=&page=&limit=20&fields=…
//	detail    GET openlibrary.org/search.json?q=key:/works/{id}&fields=… (authors, ISBNs, ratings) +
//	          GET openlibrary.org/works/{id}.json (description, subjects)
//	covers    https://covers.openlibrary.org/b/id/{cover_i}-M.jpg (lists) / -L.jpg (detail), direct
//
// Open Library asks API users to identify themselves (User-Agent) and to stay around 1 request/s.
package openlibrary

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"bookhub/internal/config"
	"bookhub/internal/model"
	"bookhub/internal/sources/httpx"
	"bookhub/internal/sources/srcutil"
)

const (
	ID      = "openlibrary"
	name    = "Open Library"
	base    = "https://openlibrary.org"
	covers  = "https://covers.openlibrary.org"
	perPage = 20
	fields  = "key,title,subtitle,author_name,cover_i,first_publish_year,isbn,ratings_average,ratings_count,publisher,language,subject,number_of_pages_median,edition_count"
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
	return &Source{d: d, c: httpx.Plain(d.Config, ID, 40*time.Second), pace: srcutil.Pacer{Interval: time.Second},
		lists: srcutil.NewMemo[*model.SourcePage](30*time.Minute, 200), details: srcutil.NewMemo[*model.SourceDetail](6*time.Hour, 500)}
}

func (s *Source) Info() model.SourceInfo {
	return model.SourceInfo{ID: ID, Name: name, Kind: model.KindEbook, Version: "1",
		Hosts: []string{"openlibrary.org", "covers.openlibrary.org"}, Caps: model.SourceCaps{Search: true, Index: true}}
}

var sections = []model.ExploreSection{
	{ID: "daily", Title: "今日热门"},
	{ID: "weekly", Title: "本周热门"},
	{ID: "monthly", Title: "本月热门"},
	{ID: "yearly", Title: "年度热门"},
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
		return nil, model.Errorf(model.CodeNotFound, "Open Library 没有这个榜单")
	}
	page = max(page, 1)
	p, err := s.lists.Do(fmt.Sprintf("x|%s|%d", sectionID, page), func() (*model.SourcePage, error) {
		b, err := s.get(ctx, fmt.Sprintf("%s/trending/%s.json?limit=%d&page=%d", base, sectionID, perPage, page))
		if err != nil {
			return nil, err
		}
		return parseTrending(b, page)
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
		v := url.Values{"q": {term}, "page": {strconv.Itoa(page)}, "limit": {strconv.Itoa(perPage)}, "fields": {fields}}
		b, err := s.get(ctx, base+"/search.json?"+v.Encode())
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

var workRE = regexp.MustCompile(`^OL\d{1,12}W$`)

func (s *Source) Detail(ctx context.Context, itemID string) (*model.SourceDetail, error) {
	if !workRE.MatchString(itemID) {
		return nil, srcutil.BadID()
	}
	d, err := s.details.Do(itemID, func() (*model.SourceDetail, error) {
		v := url.Values{"q": {"key:/works/" + itemID}, "fields": {fields}}
		sb, err := s.get(ctx, base+"/search.json?"+v.Encode())
		if err != nil {
			return nil, err
		}
		wb, err := s.get(ctx, base+"/works/"+itemID+".json")
		if err != nil {
			return nil, err
		}
		return parseDetail(sb, wb, itemID)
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
	b, _, err := httpx.Get(ctx, s.c, u, map[string]string{"Accept": "application/json"})
	var se *httpx.StatusError
	if errors.As(err, &se) && se.Status == http.StatusNotFound {
		return nil, model.Errorf(model.CodeNotFound, "Open Library 上没有这本书").Wrap(err)
	}
	return b, err
}

func (s *Source) fail(op string, err error) error {
	var ue *model.UserError
	if !errors.As(err, &ue) {
		ue = httpx.NetError(name, err)
	}
	s.d.Log.Warn("openlibrary failed", "op", op, "code", ue.Code, "err", err)
	return ue
}

func changed(what string, err error) error {
	return model.Errorf(model.CodeSourceError, "Open Library 返回的%s无法识别", what).WithAction(model.ActionRetry, "重试").Wrap(err)
}

func copyPage(p *model.SourcePage) *model.SourcePage {
	cp := *p
	cp.Items = append([]model.SourceItem(nil), p.Items...)
	return &cp
}

// ---------- parsing ----------

type doc struct {
	Key            string   `json:"key"` // /works/OL…W
	Title          string   `json:"title"`
	Subtitle       string   `json:"subtitle"`
	AuthorName     []string `json:"author_name"`
	CoverI         int      `json:"cover_i"`
	FirstPublished int      `json:"first_publish_year"`
	ISBN           []string `json:"isbn"`
	RatingsAverage float64  `json:"ratings_average"`
	RatingsCount   int      `json:"ratings_count"`
	Publisher      []string `json:"publisher"`
	Language       []string `json:"language"`
	Subject        []string `json:"subject"`
	Pages          int      `json:"number_of_pages_median"`
	EditionCount   int      `json:"edition_count"`
}

func (d doc) item(size string) (model.SourceItem, bool) {
	id := strings.TrimPrefix(d.Key, "/works/")
	if !workRE.MatchString(id) || strings.TrimSpace(d.Title) == "" {
		return model.SourceItem{}, false
	}
	it := model.SourceItem{SourceID: ID, ID: id, Kind: model.KindEbook, Title: strings.TrimSpace(d.Title), Authors: firstN(d.AuthorName, 4),
		Formats: []string{}, Tags: []string{}, URL: srcutil.Str(base + "/works/" + id)}
	if d.CoverI > 0 {
		it.CoverURL = srcutil.Str(fmt.Sprintf("%s/b/id/%d-%s.jpg", covers, d.CoverI, size))
	}
	if d.FirstPublished > 0 {
		y := d.FirstPublished
		it.Year = &y
	}
	if len(d.Publisher) > 0 {
		it.Publisher = srcutil.Str(d.Publisher[0])
	}
	if len(d.Language) == 1 {
		it.Language = srcutil.Str(d.Language[0])
	}
	if d.RatingsCount >= 3 { // two votes say little
		it.Rating = srcutil.Rating("", d.RatingsAverage, 5, d.RatingsCount)
	}
	return it, true
}

func firstN(s []string, n int) []string {
	if len(s) > n {
		s = s[:n]
	}
	return append([]string{}, s...)
}

func parseTrending(b []byte, page int) (*model.SourcePage, error) {
	var r struct {
		Works []doc `json:"works"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, changed("热门列表", err)
	}
	out := &model.SourcePage{Items: []model.SourceItem{}, Page: page, HasMore: len(r.Works) >= perPage}
	for i, d := range r.Works {
		it, ok := d.item("M")
		if !ok {
			continue
		}
		it.Rank = srcutil.Rank((page-1)*perPage + i + 1)
		out.Items = append(out.Items, it)
	}
	return out, nil
}

func parseSearch(b []byte, page int) (*model.SourcePage, error) {
	var r struct {
		NumFound int   `json:"numFound"`
		Docs     []doc `json:"docs"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, changed("搜索结果", err)
	}
	out := &model.SourcePage{Items: []model.SourceItem{}, Page: page, HasMore: page*perPage < r.NumFound}
	out.Total = &r.NumFound
	for _, d := range r.Docs {
		if it, ok := d.item("M"); ok {
			out.Items = append(out.Items, it)
		}
	}
	return out, nil
}

func parseDetail(searchBody, workBody []byte, id string) (*model.SourceDetail, error) {
	var r struct {
		Docs []doc `json:"docs"`
	}
	if err := json.Unmarshal(searchBody, &r); err != nil {
		return nil, changed("书籍信息", err)
	}
	var w struct {
		Title       string          `json:"title"`
		Description json.RawMessage `json:"description"`
		Subjects    []string        `json:"subjects"`
	}
	if err := json.Unmarshal(workBody, &w); err != nil {
		return nil, changed("书籍信息", err)
	}
	var dc doc
	if len(r.Docs) > 0 {
		dc = r.Docs[0]
	} else {
		dc = doc{Key: "/works/" + id, Title: w.Title}
	}
	it, ok := dc.item("L")
	if !ok {
		return nil, model.Errorf(model.CodeNotFound, "Open Library 上没有这本书")
	}
	it.Description = srcutil.Str(textValue(w.Description))
	it.Tags = firstN(append(w.Subjects, dc.Subject...), 10)
	d := &model.SourceDetail{SourceItem: it, Extra: []model.LabelValue{}, AltTitles: []string{}}
	if dc.Subtitle != "" {
		d.Extra = append(d.Extra, model.LabelValue{Label: "副标题", Value: dc.Subtitle})
	}
	if dc.Pages > 0 {
		d.Extra = append(d.Extra, model.LabelValue{Label: "页数", Value: strconv.Itoa(dc.Pages)})
	}
	if dc.EditionCount > 0 {
		d.Extra = append(d.Extra, model.LabelValue{Label: "版本", Value: fmt.Sprintf("%d 个", dc.EditionCount)})
	}
	if isbn := pickISBN(dc.ISBN); isbn != "" {
		d.ISBN = isbn
		d.Extra = append(d.Extra, model.LabelValue{Label: "ISBN（其中一版）", Value: isbn})
	}
	return d, nil
}

// textValue: work descriptions are either a string or {"type":"/type/text","value":"…"}.
func textValue(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var t struct {
		Value string `json:"value"`
	}
	if json.Unmarshal(raw, &t) == nil {
		return t.Value
	}
	return ""
}

// pickISBN prefers an ISBN-13 (the library stores ISBN-13 when it has one).
func pickISBN(list []string) string {
	for _, s := range list {
		if len(s) == 13 {
			return s
		}
	}
	if len(list) > 0 {
		return list[0]
	}
	return ""
}

var (
	_ model.Source   = (*Source)(nil)
	_ model.Explorer = (*Source)(nil)
)
