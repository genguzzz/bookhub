// Package anilist is the AniList recommendation index for manga and light novels (no downloads), from the public
// GraphQL API (POST https://graphql.anilist.co, no key).
//
//	lists   Page(page:, perPage:20) { media(type: MANGA, format_in:…, sort: TRENDING_DESC|POPULARITY_DESC|SCORE_DESC, isAdult: false) }
//	search  Page { media(type: MANGA, search:, sort: SEARCH_MATCH, isAdult: false) }
//	detail  Media(id:, type: MANGA)
//
// AniList allows 90 requests a minute (30 while degraded) and answers more with HTTP 429; calls are spaced 700 ms.
// Light novels (format NOVEL) are ebooks, everything else comics.
package anilist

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
	ID       = "anilist"
	name     = "AniList"
	endpoint = "https://graphql.anilist.co"
	perPage  = 20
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
	return model.SourceInfo{ID: ID, Name: name, Kind: model.KindComic, Version: "1",
		Hosts: []string{"graphql.anilist.co", "s4.anilist.co"}, Caps: model.SourceCaps{Search: true, Index: true}}
}

type section struct {
	id, title, sort string
	novel           bool
}

var sections = []section{
	{id: "trending", title: "正在流行", sort: "TRENDING_DESC"},
	{id: "popular", title: "最受欢迎", sort: "POPULARITY_DESC"},
	{id: "top", title: "评分最高", sort: "SCORE_DESC"},
	{id: "novel_trending", title: "轻小说流行", sort: "TRENDING_DESC", novel: true},
	{id: "novel_popular", title: "轻小说最受欢迎", sort: "POPULARITY_DESC", novel: true},
}

func (s *Source) Sections(ctx context.Context) ([]model.ExploreSection, error) {
	out := make([]model.ExploreSection, 0, len(sections))
	for _, sec := range sections {
		out = append(out, model.ExploreSection{ID: sec.id, Title: sec.title})
	}
	return out, nil
}

const fields = `id siteUrl format status title { romaji english native } synonyms description(asHtml: false)
startDate { year month day } chapters volumes averageScore popularity genres countryOfOrigin
coverImage { extraLarge large } staff(perPage: 4, sort: RELEVANCE) { edges { role node { name { full native } } } }`

func (s *Source) Explore(ctx context.Context, sectionID string, page int) (*model.SourcePage, error) {
	var sec *section
	for i := range sections {
		if sections[i].id == sectionID {
			sec = &sections[i]
		}
	}
	if sec == nil {
		return nil, model.Errorf(model.CodeNotFound, "AniList 没有这个榜单")
	}
	page = max(page, 1)
	formats := []string{"MANGA", "ONE_SHOT"}
	if sec.novel {
		formats = []string{"NOVEL"}
	}
	p, err := s.lists.Do(fmt.Sprintf("x|%s|%d", sectionID, page), func() (*model.SourcePage, error) {
		q := `query ($p: Int, $n: Int, $sort: [MediaSort], $f: [MediaFormat]) { Page(page: $p, perPage: $n) { pageInfo { total hasNextPage }
media(type: MANGA, format_in: $f, sort: $sort, isAdult: false) { ` + fields + ` } } }`
		b, err := s.query(ctx, q, map[string]any{"p": page, "n": perPage, "sort": []string{sec.sort}, "f": formats})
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
		gq := `query ($p: Int, $n: Int, $s: String) { Page(page: $p, perPage: $n) { pageInfo { total hasNextPage }
media(type: MANGA, search: $s, sort: SEARCH_MATCH, isAdult: false) { ` + fields + ` } } }`
		b, err := s.query(ctx, gq, map[string]any{"p": page, "n": perPage, "s": term})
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
		n, _ := strconv.Atoi(itemID)
		b, err := s.query(ctx, `query ($id: Int) { Media(id: $id, type: MANGA) { `+fields+` } }`, map[string]any{"id": n})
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

// query posts one GraphQL request. AniList answers errors (unknown id → 404) with {"errors":[{"message","status"}]}.
func (s *Source) query(ctx context.Context, q string, vars map[string]any) ([]byte, error) {
	if err := s.pace.Wait(ctx); err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(map[string]any{"query": q, "variables": vars})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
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
	if resp.StatusCode == http.StatusNotFound {
		return nil, model.Errorf(model.CodeNotFound, "AniList 上没有这部作品")
	}
	if resp.StatusCode/100 != 2 {
		return nil, &httpx.StatusError{URL: endpoint, Status: resp.StatusCode, Snippet: httpx.Snippet(b)}
	}
	return b, nil
}

func (s *Source) fail(op string, err error) error {
	var ue *model.UserError
	if !errors.As(err, &ue) {
		ue = httpx.NetError(name, err)
	}
	s.d.Log.Warn("anilist failed", "op", op, "code", ue.Code, "err", err)
	return ue
}

func changed(what string, err error) error {
	return model.Errorf(model.CodeSourceError, "AniList 返回的%s无法识别", what).WithAction(model.ActionRetry, "重试").Wrap(err)
}

func copyPage(p *model.SourcePage) *model.SourcePage {
	cp := *p
	cp.Items = append([]model.SourceItem(nil), p.Items...)
	return &cp
}

// ---------- parsing ----------

type media struct {
	ID      int    `json:"id"`
	SiteURL string `json:"siteUrl"`
	Format  string `json:"format"`
	Status  string `json:"status"`
	Title   struct {
		Romaji  string `json:"romaji"`
		English string `json:"english"`
		Native  string `json:"native"`
	} `json:"title"`
	Synonyms    []string `json:"synonyms"`
	Description string   `json:"description"`
	StartDate   struct {
		Year  int `json:"year"`
		Month int `json:"month"`
		Day   int `json:"day"`
	} `json:"startDate"`
	Chapters     int      `json:"chapters"`
	Volumes      int      `json:"volumes"`
	AverageScore int      `json:"averageScore"`
	Popularity   int      `json:"popularity"`
	Genres       []string `json:"genres"`
	Country      string   `json:"countryOfOrigin"`
	CoverImage   struct {
		ExtraLarge string `json:"extraLarge"`
		Large      string `json:"large"`
	} `json:"coverImage"`
	Staff struct {
		Edges []struct {
			Role string `json:"role"`
			Node struct {
				Name struct {
					Full   string `json:"full"`
					Native string `json:"native"`
				} `json:"name"`
			} `json:"node"`
		} `json:"edges"`
	} `json:"staff"`
}

var (
	cjkRE  = regexp.MustCompile(`\p{Han}`)
	kanaRE = regexp.MustCompile(`[\p{Hiragana}\p{Katakana}\p{Hangul}]`)
)

// title: a Chinese synonym when AniList has one (most do not), else the native title, else romaji.
func (m media) title() string {
	for _, s := range m.Synonyms {
		if cjkRE.MatchString(s) && !kanaRE.MatchString(s) {
			return strings.TrimSpace(s)
		}
	}
	for _, s := range []string{m.Title.Native, m.Title.Romaji, m.Title.English} {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// kind: light novels are ebooks (Find downloads asks ebook sources for them), everything else a comic.
func (m media) kind() model.Kind {
	if m.Format == "NOVEL" {
		return model.KindEbook
	}
	return model.KindComic
}

var statusLabel = map[string]string{"FINISHED": "已完结", "RELEASING": "连载中", "NOT_YET_RELEASED": "未发行", "CANCELLED": "已腰斩", "HIATUS": "休刊中"}

func (m media) item(cover string) (model.SourceItem, bool) {
	title := m.title()
	if m.ID == 0 || title == "" {
		return model.SourceItem{}, false
	}
	it := model.SourceItem{SourceID: ID, ID: strconv.Itoa(m.ID), Kind: m.kind(), Title: title, Authors: []string{}, Formats: []string{},
		Tags: append([]string{}, m.Genres...), Description: srcutil.Str(m.Description), CoverURL: srcutil.Str(cover), URL: srcutil.Str(m.SiteURL)}
	if m.StartDate.Year > 0 {
		y := m.StartDate.Year
		it.Year = &y
	}
	for _, e := range m.Staff.Edges {
		if strings.Contains(e.Role, "Story") || strings.Contains(e.Role, "Art") || strings.Contains(e.Role, "Original") {
			n := strings.TrimSpace(e.Node.Name.Native)
			if n == "" {
				n = strings.TrimSpace(e.Node.Name.Full)
			}
			if n != "" && !contains(it.Authors, n) {
				it.Authors = append(it.Authors, n)
			}
		}
	}
	it.Rating = srcutil.Rating("AniList", float64(m.AverageScore), 100, 0)
	return it, true
}

func parseList(b []byte, page int, ranked bool) (*model.SourcePage, error) {
	var r struct {
		Data struct {
			Page struct {
				PageInfo struct {
					Total       int  `json:"total"`
					HasNextPage bool `json:"hasNextPage"`
				} `json:"pageInfo"`
				Media []media `json:"media"`
			} `json:"Page"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, changed("列表", err)
	}
	if len(r.Errors) > 0 {
		return nil, model.Errorf(model.CodeSourceError, "AniList 返回错误：%s", r.Errors[0].Message).WithAction(model.ActionRetry, "重试")
	}
	pg := r.Data.Page
	out := &model.SourcePage{Items: []model.SourceItem{}, Page: page, HasMore: pg.PageInfo.HasNextPage}
	for i, m := range pg.Media {
		it, ok := m.item(firstNonEmpty(m.CoverImage.Large, m.CoverImage.ExtraLarge))
		if !ok {
			continue
		}
		if ranked {
			it.Rank = srcutil.Rank((page-1)*perPage + i + 1)
		}
		out.Items = append(out.Items, it)
	}
	return out, nil
}

func parseDetail(b []byte) (*model.SourceDetail, error) {
	var r struct {
		Data struct {
			Media *media `json:"Media"`
		} `json:"data"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, changed("作品信息", err)
	}
	m := r.Data.Media
	if m == nil {
		return nil, model.Errorf(model.CodeNotFound, "AniList 上没有这部作品")
	}
	it, ok := m.item(firstNonEmpty(m.CoverImage.ExtraLarge, m.CoverImage.Large))
	if !ok {
		return nil, model.Errorf(model.CodeNotFound, "AniList 上没有这部作品")
	}
	d := &model.SourceDetail{SourceItem: it, Extra: []model.LabelValue{}, AltTitles: []string{}}
	for _, t := range append([]string{m.Title.Native, m.Title.Romaji, m.Title.English}, m.Synonyms...) {
		if t = strings.TrimSpace(t); t != "" && t != it.Title && !contains(d.AltTitles, t) {
			d.AltTitles = append(d.AltTitles, t)
		}
	}
	if m.Title.Native != "" && m.Title.Native != it.Title {
		d.Extra = append(d.Extra, model.LabelValue{Label: "原名", Value: m.Title.Native})
	}
	if m.Title.Romaji != "" && m.Title.Romaji != it.Title {
		d.Extra = append(d.Extra, model.LabelValue{Label: "罗马音", Value: m.Title.Romaji})
	}
	if m.Title.English != "" && m.Title.English != it.Title {
		d.Extra = append(d.Extra, model.LabelValue{Label: "英文名", Value: m.Title.English})
	}
	if v, ok := statusLabel[m.Status]; ok {
		d.Extra = append(d.Extra, model.LabelValue{Label: "状态", Value: v})
	}
	if m.Volumes > 0 {
		d.Extra = append(d.Extra, model.LabelValue{Label: "卷数", Value: strconv.Itoa(m.Volumes)})
	}
	if m.Chapters > 0 {
		d.Extra = append(d.Extra, model.LabelValue{Label: "话数", Value: strconv.Itoa(m.Chapters)})
	}
	if m.Popularity > 0 {
		d.Extra = append(d.Extra, model.LabelValue{Label: "收藏人数", Value: strconv.Itoa(m.Popularity)})
	}
	return d, nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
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
