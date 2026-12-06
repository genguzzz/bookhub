// Package bangumi is the Bangumi (bgm.tv) recommendation index for comics and novels (no downloads).
//
//	lists   POST api.bgm.tv/v0/search/subjects?limit=20&offset=  {"keyword":"","sort":"rank"|"heat",
//	        "filter":{"type":[1],"meta_tags":[<comic tag>|<novel tag>],"rank":[">0"],"nsfw":false}}  (type 1 = books; meta_tags holds the Chinese tag for comic or novel)
//	search  the same endpoint with the keyword and sort "match"
//	detail  GET api.bgm.tv/v0/subjects/{id}
//
// Without the rank filter the ranking lists start with unranked single volumes (rank 0). Items of novel subjects are
// ebooks, everything else comics, so Find downloads asks the right kind of download source.
package bangumi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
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
	ID      = "bangumi"
	name    = "Bangumi"
	api     = "https://api.bgm.tv/v0"
	perPage = 20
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
	return &Source{d: d, c: httpx.Plain(d.Config, ID, 30*time.Second), pace: srcutil.Pacer{Interval: 500 * time.Millisecond},
		lists: srcutil.NewMemo[*model.SourcePage](30*time.Minute, 200), details: srcutil.NewMemo[*model.SourceDetail](6*time.Hour, 500)}
}

func (s *Source) Info() model.SourceInfo {
	return model.SourceInfo{ID: ID, Name: name, Kind: model.KindComic, Version: "1",
		Hosts: []string{"api.bgm.tv", "lain.bgm.tv"}, Caps: model.SourceCaps{Search: true, Index: true}}
}

type section struct {
	id, title, tag, sort string
}

var sections = []section{
	{id: "manga_rank", title: "漫画排行", tag: "漫画", sort: "rank"},
	{id: "manga_heat", title: "漫画热门", tag: "漫画", sort: "heat"},
	{id: "novel_rank", title: "小说排行", tag: "小说", sort: "rank"},
	{id: "novel_heat", title: "小说热门", tag: "小说", sort: "heat"},
}

func (s *Source) Sections(ctx context.Context) ([]model.ExploreSection, error) {
	out := make([]model.ExploreSection, 0, len(sections))
	for _, sec := range sections {
		out = append(out, model.ExploreSection{ID: sec.id, Title: sec.title})
	}
	return out, nil
}

func (s *Source) Explore(ctx context.Context, sectionID string, page int) (*model.SourcePage, error) {
	var sec *section
	for i := range sections {
		if sections[i].id == sectionID {
			sec = &sections[i]
		}
	}
	if sec == nil {
		return nil, model.Errorf(model.CodeNotFound, "Bangumi 没有这个榜单")
	}
	page = max(page, 1)
	p, err := s.lists.Do(fmt.Sprintf("x|%s|%d", sectionID, page), func() (*model.SourcePage, error) {
		filter := map[string]any{"type": []int{1}, "meta_tags": []string{sec.tag}, "nsfw": false}
		if sec.sort == "rank" {
			filter["rank"] = []string{">0"}
		}
		b, err := s.post(ctx, page, map[string]any{"keyword": "", "sort": sec.sort, "filter": filter})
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
		b, err := s.post(ctx, page, map[string]any{"keyword": term, "sort": "match", "filter": map[string]any{"type": []int{1}, "nsfw": false}})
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

var idRE = regexp.MustCompile(`^\d{1,9}$`)

func (s *Source) Detail(ctx context.Context, itemID string) (*model.SourceDetail, error) {
	if !idRE.MatchString(itemID) {
		return nil, srcutil.BadID()
	}
	d, err := s.details.Do(itemID, func() (*model.SourceDetail, error) {
		if err := s.pace.Wait(ctx); err != nil {
			return nil, err
		}
		b, _, err := httpx.Get(ctx, s.c, api+"/subjects/"+itemID, map[string]string{"Accept": "application/json"})
		var se *httpx.StatusError
		if errors.As(err, &se) && se.Status == http.StatusNotFound {
			return nil, model.Errorf(model.CodeNotFound, "Bangumi 上没有这个条目").Wrap(err)
		}
		if err != nil {
			return nil, err
		}
		return parseDetail(b)
	})
	if err != nil {
		return nil, s.fail("detail", err)
	}
	cp := *d
	return &cp, nil
}

func (s *Source) post(ctx context.Context, page int, body any) ([]byte, error) {
	if err := s.pace.Wait(ctx); err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(body)
	u := fmt.Sprintf("%s/search/subjects?limit=%d&offset=%d", api, perPage, (page-1)*perPage)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", httpx.UA)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := s.c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := httpx.ReadAll(resp.Body, httpx.MaxPage)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		return nil, &httpx.StatusError{URL: u, Status: resp.StatusCode, Snippet: httpx.Snippet(b)}
	}
	return b, nil
}

func (s *Source) fail(op string, err error) error {
	var ue *model.UserError
	if !errors.As(err, &ue) {
		ue = httpx.NetError(name, err)
	}
	s.d.Log.Warn("bangumi failed", "op", op, "code", ue.Code, "err", err)
	return ue
}

func changed(what string, err error) error {
	return model.Errorf(model.CodeSourceError, "Bangumi 返回的%s无法识别", what).WithAction(model.ActionRetry, "重试").Wrap(err)
}

func copyPage(p *model.SourcePage) *model.SourcePage {
	cp := *p
	cp.Items = append([]model.SourceItem(nil), p.Items...)
	return &cp
}

// ---------- parsing ----------

type subject struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	NameCN   string `json:"name_cn"`
	Summary  string `json:"summary"`
	Date     string `json:"date"`
	Platform string `json:"platform"`
	Volumes  int    `json:"volumes"`
	Eps      int    `json:"eps"`
	Images   struct {
		Large  string `json:"large"`
		Common string `json:"common"`
	} `json:"images"`
	Rating struct {
		Rank  int     `json:"rank"`
		Total int     `json:"total"`
		Score float64 `json:"score"`
	} `json:"rating"`
	Tags []struct {
		Name string `json:"name"`
	} `json:"tags"`
	Infobox []struct {
		Key   string          `json:"key"`
		Value json.RawMessage `json:"value"`
	} `json:"infobox"`
}

// info returns an infobox value as strings: a plain string, or the v of each [{"v":…}] entry.
func (s subject) info(key string) []string {
	for _, ib := range s.Infobox {
		if ib.Key != key {
			continue
		}
		var str string
		if json.Unmarshal(ib.Value, &str) == nil {
			return []string{strings.TrimSpace(str)}
		}
		var list []struct {
			V string `json:"v"`
		}
		out := []string{}
		if json.Unmarshal(ib.Value, &list) == nil {
			for _, e := range list {
				if v := strings.TrimSpace(e.V); v != "" {
					out = append(out, v)
				}
			}
		}
		return out
	}
	return nil
}

func (s subject) kind() model.Kind {
	if s.Platform == "小说" {
		return model.KindEbook
	}
	return model.KindComic
}

var nameSplitRE = regexp.MustCompile(`\s*[/、,，;；]\s*`)

func (s subject) authors() []string {
	out := []string{}
	for _, key := range []string{"作者", "原作", "作画", "插图"} {
		for _, v := range s.info(key) {
			for _, p := range nameSplitRE.Split(v, -1) {
				if p = strings.TrimSpace(p); p != "" && !contains(out, p) {
					out = append(out, p)
				}
			}
		}
		if len(out) > 0 && key == "作者" {
			break
		}
	}
	if len(out) > 4 {
		out = out[:4]
	}
	return out
}

func (s subject) item(cover string) (model.SourceItem, bool) {
	title := strings.TrimSpace(s.NameCN)
	if title == "" {
		title = strings.TrimSpace(s.Name)
	}
	if s.ID == 0 || title == "" {
		return model.SourceItem{}, false
	}
	id := strconv.Itoa(s.ID)
	it := model.SourceItem{SourceID: ID, ID: id, Kind: s.kind(), Title: title, Authors: s.authors(), Formats: []string{}, Tags: []string{},
		Description: srcutil.Str(s.Summary), CoverURL: srcutil.Str(strings.Replace(cover, "http://", "https://", 1)),
		URL: srcutil.Str("https://bgm.tv/subject/" + id)}
	if len(s.Date) >= 4 {
		it.Year = srcutil.Int(s.Date[:4])
	}
	if p := s.info("出版社"); len(p) > 0 {
		it.Publisher = srcutil.Str(p[0])
	}
	it.Rating = srcutil.Rating("Bangumi", s.Rating.Score, 10, s.Rating.Total)
	for i, t := range s.Tags {
		if i >= 8 {
			break
		}
		it.Tags = append(it.Tags, t.Name)
	}
	return it, true
}

func parseList(b []byte, page int, ranked bool) (*model.SourcePage, error) {
	var r struct {
		Total  int       `json:"total"`
		Offset int       `json:"offset"`
		Data   []subject `json:"data"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, changed("列表", err)
	}
	out := &model.SourcePage{Items: []model.SourceItem{}, Page: page, HasMore: r.Offset+len(r.Data) < r.Total}
	out.Total = &r.Total
	for i, sub := range r.Data {
		it, ok := sub.item(sub.Images.Common)
		if !ok {
			continue
		}
		if ranked {
			it.Rank = srcutil.Rank(r.Offset + i + 1)
		}
		out.Items = append(out.Items, it)
	}
	return out, nil
}

func parseDetail(b []byte) (*model.SourceDetail, error) {
	var sub subject
	if err := json.Unmarshal(b, &sub); err != nil {
		return nil, changed("条目", err)
	}
	it, ok := sub.item(sub.Images.Large)
	if !ok {
		return nil, model.Errorf(model.CodeNotFound, "Bangumi 上没有这个条目")
	}
	d := &model.SourceDetail{SourceItem: it, Extra: []model.LabelValue{}, AltTitles: []string{}}
	if sub.Name != "" && sub.Name != it.Title {
		d.AltTitles = append(d.AltTitles, sub.Name)
	}
	for _, a := range sub.info("别名") {
		if a != it.Title && !contains(d.AltTitles, a) {
			d.AltTitles = append(d.AltTitles, a)
		}
	}
	if sub.Name != "" && sub.Name != it.Title {
		d.Extra = append(d.Extra, model.LabelValue{Label: "原名", Value: sub.Name})
	}
	if sub.Rating.Rank > 0 {
		d.Extra = append(d.Extra, model.LabelValue{Label: "Bangumi 排名", Value: "第 " + strconv.Itoa(sub.Rating.Rank) + " 名"})
	}
	if sub.Platform != "" {
		d.Extra = append(d.Extra, model.LabelValue{Label: "类型", Value: sub.Platform})
	}
	if sub.Date != "" {
		d.Extra = append(d.Extra, model.LabelValue{Label: "发售日", Value: sub.Date})
	}
	if sub.Volumes > 0 {
		d.Extra = append(d.Extra, model.LabelValue{Label: "册数", Value: strconv.Itoa(sub.Volumes)})
	}
	if v := sub.info("连载状态"); len(v) > 0 && v[0] != "" {
		d.Extra = append(d.Extra, model.LabelValue{Label: "状态", Value: v[0]})
	}
	if v := sub.info("ISBN"); len(v) > 0 && v[0] != "" {
		d.ISBN = v[0]
		d.Extra = append(d.Extra, model.LabelValue{Label: "ISBN", Value: v[0]})
	}
	return d, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

var (
	_ model.Source   = (*Source)(nil)
	_ model.Explorer = (*Source)(nil)
)
