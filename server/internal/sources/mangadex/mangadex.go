// Package mangadex is the MangaDex comic source (public JSON API, no login).
//
//	search   GET /manga?title=…&limit=20&offset=…&includes[]=cover_art&includes[]=author
//	detail   GET /manga/{id}?includes[]=…  +  GET /manga/{id}/feed (all pages of 500, oldest first)
//	pages    GET /at-home/server/{chapterId} → baseUrl + hash + file names (baseUrl valid ~15 min)
//	explore  sections "Latest updates" / "Most popular" (titled in Chinese) (GET /manga with order[…])
//
// MangaDex asks for an honest User-Agent; a fake browser UA gets an edge challenge (302). Page refs
// store chapter + hash + file name; the at-home base URL is resolved per chapter and cached 10 min.
package mangadex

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
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"bookhub/internal/config"
	"bookhub/internal/model"
	"bookhub/internal/sources/httpx"
	"bookhub/internal/sources/srcutil"
)

const (
	ID      = "mangadex"
	name    = "MangaDex"
	api     = "https://api.mangadex.org"
	uploads = "https://uploads.mangadex.org"
	perPage = 20
)

type Deps struct {
	Config *config.Config
	Store  model.SourceStore
	Log    *slog.Logger
}

type Source struct {
	d        Deps
	settings *srcutil.Settings
	client   *http.Client
	img      *http.Client

	mu     sync.Mutex
	atHome map[string]atHomeEntry // chapterID → base URL
}

type atHomeEntry struct {
	base string
	at   time.Time
}

func New(d Deps) *Source {
	return &Source{d: d, settings: srcutil.LoadSettings(context.Background(), d.Store, ID),
		client: httpx.Plain(d.Config, ID, 30*time.Second), img: httpx.Plain(d.Config, ID, 60*time.Second),
		atHome: map[string]atHomeEntry{}}
}

func (s *Source) Info() model.SourceInfo {
	return model.SourceInfo{
		ID: ID, Name: name, Kind: model.KindComic, Version: "1",
		Hosts: []string{"api.mangadex.org", "uploads.mangadex.org", "*.mangadex.network"},
		Caps:  model.SourceCaps{Search: true, Download: true, Pages: true},
		Filters: []model.SourceFilter{
			{Key: "contentRating", Label: "分级", Type: "multi", Options: []model.Option{{Value: "safe", Label: "全年龄"},
				{Value: "suggestive", Label: "轻度"}, {Value: "erotica", Label: "成人"}}},
			{Key: "status", Label: "状态", Type: "select", Options: []model.Option{{Value: "", Label: "全部"}, {Value: "ongoing", Label: "连载中"},
				{Value: "completed", Label: "已完结"}}},
		},
	}
}

// languages returns the chapter languages in preference order (setting "languages", comma-separated).
func (s *Source) languages() []string {
	v := s.settings.Get("languages")
	if v == "" {
		v = "zh,zh-hk,en"
	}
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (s *Source) Settings() []model.SourceSetting {
	v := strings.Join(s.languages(), ",")
	dataSaver := s.settings.Get("dataSaver")
	if dataSaver == "" {
		dataSaver = "false"
	}
	return []model.SourceSetting{
		{Key: "languages", Label: "章节语言", Type: "text", Value: &v, Help: "按优先顺序，逗号分隔，如 zh,zh-hk,en"},
		{Key: "dataSaver", Label: "省流量图片", Type: "bool", Value: &dataSaver, Help: "使用压缩后的页面图片"},
	}
}

func (s *Source) ApplySettings(values map[string]*string) error {
	for k := range values {
		if k != "languages" && k != "dataSaver" {
			return model.Errorf(model.CodeBadRequest, "不能修改设置：%s", k)
		}
	}
	return s.settings.Apply(context.Background(), values)
}

func (s *Source) fail(op string, err error) error {
	ue := httpx.NetError(name, err)
	s.d.Log.Warn("mangadex failed", "op", op, "code", ue.Code, "err", err)
	return ue
}

func (s *Source) getJSON(ctx context.Context, path string, v url.Values, dst any) error {
	u := api + path
	if len(v) > 0 {
		u += "?" + v.Encode()
	}
	b, _, err := httpx.Get(ctx, s.client, u, nil)
	if err != nil {
		var se *httpx.StatusError
		if errors.As(err, &se) && se.Status == http.StatusNotFound {
			return model.Errorf(model.CodeNotFound, "MangaDex 上没有这部漫画")
		}
		return err
	}
	return json.Unmarshal(b, dst)
}

// ---------- API types ----------

type relationship struct {
	ID         string          `json:"id"`
	Type       string          `json:"type"`
	Attributes json.RawMessage `json:"attributes"`
}

type manga struct {
	ID         string `json:"id"`
	Attributes struct {
		Title                  map[string]string   `json:"title"`
		AltTitles              []map[string]string `json:"altTitles"`
		Description            map[string]string   `json:"description"`
		OriginalLanguage       string              `json:"originalLanguage"`
		LastChapter            string              `json:"lastChapter"`
		Status                 string              `json:"status"`
		Year                   int                 `json:"year"`
		ContentRating          string              `json:"contentRating"`
		AvailableTranslatedLan []string            `json:"availableTranslatedLanguages"`
		Tags                   []struct {
			Attributes struct {
				Name map[string]string `json:"name"`
			} `json:"attributes"`
		} `json:"tags"`
	} `json:"attributes"`
	Relationships []relationship `json:"relationships"`
}

type mangaList struct {
	Data   []manga `json:"data"`
	Total  int     `json:"total"`
	Offset int     `json:"offset"`
	Limit  int     `json:"limit"`
}

type chapter struct {
	ID         string `json:"id"`
	Attributes struct {
		Volume             *string   `json:"volume"`
		Chapter            *string   `json:"chapter"`
		Title              *string   `json:"title"`
		TranslatedLanguage string    `json:"translatedLanguage"`
		ExternalURL        *string   `json:"externalUrl"`
		IsUnavailable      bool      `json:"isUnavailable"`
		PublishAt          time.Time `json:"publishAt"`
		Pages              int       `json:"pages"`
	} `json:"attributes"`
	Relationships []relationship `json:"relationships"`
}

type feed struct {
	Data  []chapter `json:"data"`
	Total int       `json:"total"`
}

type atHomeResp struct {
	BaseURL string `json:"baseUrl"`
	Chapter struct {
		Hash      string   `json:"hash"`
		Data      []string `json:"data"`
		DataSaver []string `json:"dataSaver"`
	} `json:"chapter"`
}

// pick returns the preferred-language value of a localized map.
func pick(m map[string]string, langs ...string) string {
	for _, l := range append(langs, "zh", "zh-hk", "en", "ja-ro", "ja", "ko-ro") {
		if v := strings.TrimSpace(m[l]); v != "" {
			return v
		}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if v := strings.TrimSpace(m[k]); v != "" {
			return v
		}
	}
	return ""
}

func (s *Source) toItem(m manga) model.SourceItem {
	langs := s.languages()
	a := m.Attributes
	title := ""
	// Prefer a title in a preferred language (often in altTitles), then the main title.
	for _, l := range langs {
		if v := a.Title[l]; v != "" {
			title = v
			break
		}
		for _, alt := range a.AltTitles {
			if v := alt[l]; v != "" && title == "" {
				title = v
			}
		}
		if title != "" {
			break
		}
	}
	if title == "" {
		title = pick(a.Title)
	}
	it := model.SourceItem{ID: m.ID, Kind: model.KindComic, Title: title, Authors: []string{}, Formats: []string{}, Tags: []string{},
		URL: srcutil.Str("https://mangadex.org/title/" + m.ID), Description: srcutil.Str(pick(a.Description, langs...)),
		Language: srcutil.Str(a.OriginalLanguage), LatestChapter: srcutil.Str(a.LastChapter)}
	if a.Year > 0 {
		y := a.Year
		it.Year = &y
	}
	seen := map[string]bool{}
	for _, r := range m.Relationships {
		switch r.Type {
		case "author", "artist":
			var at struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(r.Attributes, &at) == nil && at.Name != "" && !seen[at.Name] {
				seen[at.Name] = true
				it.Authors = append(it.Authors, at.Name)
			}
		case "cover_art":
			var at struct {
				FileName string `json:"fileName"`
			}
			if json.Unmarshal(r.Attributes, &at) == nil && at.FileName != "" {
				u := fmt.Sprintf("%s/covers/%s/%s.512.jpg", uploads, m.ID, at.FileName)
				it.CoverURL = &u
			}
		}
	}
	for _, t := range a.Tags {
		if n := pick(t.Attributes.Name, "zh", "en"); n != "" {
			it.Tags = append(it.Tags, n)
		}
	}
	return it
}

// ---------- search / explore ----------

var uuidRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func (s *Source) list(ctx context.Context, v url.Values, page int, filters map[string][]string) (*model.SourcePage, error) {
	page = max(page, 1)
	v.Set("limit", strconv.Itoa(perPage))
	v.Set("offset", strconv.Itoa((page-1)*perPage))
	v.Add("includes[]", "cover_art")
	v.Add("includes[]", "author")
	v.Add("includes[]", "artist")
	ratings := filters["contentRating"]
	if len(ratings) == 0 {
		ratings = []string{"safe", "suggestive"}
	}
	v["contentRating[]"] = ratings
	if st := filters["status"]; len(st) > 0 && st[0] != "" {
		v.Set("status[]", st[0])
	}
	var ml mangaList
	if err := s.getJSON(ctx, "/manga", v, &ml); err != nil {
		return nil, err
	}
	out := &model.SourcePage{Items: make([]model.SourceItem, 0, len(ml.Data)), Page: page,
		HasMore: ml.Offset+len(ml.Data) < ml.Total}
	total := ml.Total
	out.Total = &total
	for _, m := range ml.Data {
		out.Items = append(out.Items, s.toItem(m))
	}
	return out, nil
}

func (s *Source) Search(ctx context.Context, q model.Query) (*model.SourcePage, error) {
	if strings.TrimSpace(q.Q) == "" {
		return nil, model.Errorf(model.CodeBadRequest, "请输入关键词")
	}
	// only titles with chapters in the reading languages: licensed titles whose chapters were removed and titles
	// translated only into other languages would open to an empty chapter list
	v := url.Values{"title": {strings.TrimSpace(q.Q)}, "order[relevance]": {"desc"}, "hasAvailableChapters": {"true"}}
	v["availableTranslatedLanguage[]"] = s.languages()
	p, err := s.list(ctx, v, q.Page, q.Filters)
	if err != nil {
		return nil, s.fail("search", err)
	}
	return p, nil
}

func (s *Source) Sections(ctx context.Context) ([]model.ExploreSection, error) {
	return []model.ExploreSection{{ID: "latest", Title: "最近更新"}, {ID: "popular", Title: "最受欢迎"}, {ID: "new", Title: "新作"}}, nil
}

func (s *Source) Explore(ctx context.Context, sectionID string, page int) (*model.SourcePage, error) {
	v := url.Values{}
	for _, l := range s.languages() {
		v.Add("availableTranslatedLanguage[]", l)
	}
	switch sectionID {
	case "latest":
		v.Set("order[latestUploadedChapter]", "desc")
	case "popular":
		v.Set("order[followedCount]", "desc")
	case "new":
		v.Set("order[createdAt]", "desc")
	default:
		return nil, model.Errorf(model.CodeNotFound, "没有这个分区")
	}
	p, err := s.list(ctx, v, page, nil)
	if err != nil {
		return nil, s.fail("explore", err)
	}
	return p, nil
}

// ---------- detail ----------

func (s *Source) Detail(ctx context.Context, itemID string) (*model.SourceDetail, error) {
	if !uuidRE.MatchString(itemID) {
		return nil, srcutil.BadID()
	}
	var one struct {
		Data manga `json:"data"`
	}
	v := url.Values{"includes[]": {"cover_art", "author", "artist"}}
	if err := s.getJSON(ctx, "/manga/"+itemID, v, &one); err != nil {
		return nil, s.fail("detail", err)
	}
	it := s.toItem(one.Data)
	it.SourceID = ID
	chapters, err := s.chapters(ctx, itemID)
	if err != nil {
		return nil, s.fail("chapters", err)
	}
	extra := []model.LabelValue{}
	if st := one.Data.Attributes.Status; st != "" {
		extra = append(extra, model.LabelValue{Label: "状态", Value: map[string]string{"ongoing": "连载中", "completed": "已完结",
			"hiatus": "休刊", "cancelled": "已腰斩"}[st]})
	}
	extra = append(extra, model.LabelValue{Label: "章节语言", Value: strings.Join(s.languages(), ", ")})
	if len(chapters) > 0 {
		it.LatestChapter = &chapters[len(chapters)-1].Title
	}
	return &model.SourceDetail{SourceItem: it, Variants: []model.Variant{}, Chapters: chapters, Extra: extra}, nil
}

// chapters loads the whole feed (paged by 500) and keeps one chapter per number: the first in
// language preference order (then the earliest upload). Oldest first.
func (s *Source) chapters(ctx context.Context, mangaID string) ([]model.Chapter, error) {
	langs := s.languages()
	var all []chapter
	for offset := 0; ; offset += 500 {
		v := url.Values{"limit": {"500"}, "offset": {strconv.Itoa(offset)}, "order[volume]": {"asc"}, "order[chapter]": {"asc"},
			"includes[]": {"scanlation_group"}, "contentRating[]": {"safe", "suggestive", "erotica", "pornographic"}}
		v["translatedLanguage[]"] = langs
		var f feed
		if err := s.getJSON(ctx, "/manga/"+mangaID+"/feed", v, &f); err != nil {
			return nil, err
		}
		all = append(all, f.Data...)
		if offset+len(f.Data) >= f.Total || len(f.Data) == 0 || offset > 20000 {
			break
		}
	}
	return BuildChapters(all, langs), nil
}

// BuildChapters dedupes and orders feed chapters (exported for tests).
func BuildChapters(all []chapter, langs []string) []model.Chapter {
	rank := map[string]int{}
	for i, l := range langs {
		rank[l] = i
	}
	best := map[string]chapter{}
	var keys []string
	for _, c := range all {
		a := c.Attributes
		if a.ExternalURL != nil || a.IsUnavailable || a.Pages == 0 {
			continue
		}
		key := deref(a.Chapter)
		if key == "" {
			key = "id:" + c.ID // oneshots / unnumbered: keep each
		}
		prev, ok := best[key]
		if !ok {
			keys = append(keys, key)
			best[key] = c
			continue
		}
		pr, cr := rank[prev.Attributes.TranslatedLanguage], rank[c.Attributes.TranslatedLanguage]
		if cr < pr || cr == pr && c.Attributes.PublishAt.Before(prev.Attributes.PublishAt) {
			best[key] = c
		}
	}
	out := make([]model.Chapter, 0, len(keys))
	for _, k := range keys {
		c := best[k]
		a := c.Attributes
		ch := model.Chapter{ID: c.ID, Number: srcutil.Float(deref(a.Chapter)), Volume: srcutil.Float(deref(a.Volume))}
		parts := []string{}
		if v := deref(a.Volume); v != "" {
			parts = append(parts, "第"+v+"卷")
		}
		if n := deref(a.Chapter); n != "" {
			parts = append(parts, "第"+n+"话")
		}
		if t := deref(a.Title); t != "" {
			parts = append(parts, t)
		}
		if len(parts) == 0 {
			parts = append(parts, "单话")
		}
		ch.Title = strings.Join(parts, " ")
		if !a.PublishAt.IsZero() {
			t := a.PublishAt.UTC()
			ch.Date = &t
		}
		if a.Pages > 0 {
			p := a.Pages
			ch.Pages = &p
		}
		for _, r := range c.Relationships {
			if r.Type == "scanlation_group" {
				var g struct {
					Name string `json:"name"`
				}
				if json.Unmarshal(r.Attributes, &g) == nil && g.Name != "" {
					ch.Group = &g.Name
					break
				}
			}
		}
		out = append(out, ch)
	}
	// Oldest first: by chapter number; unnumbered chapters (oneshots) keep feed order at the end.
	sort.SliceStable(out, func(i, j int) bool { return num(out[i].Number) < num(out[j].Number) })
	return out
}

func num(f *float64) float64 {
	if f == nil {
		return 1e9
	}
	return *f
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(*s)
}

// ---------- pages ----------

func (s *Source) dataSaver() bool { return s.settings.Get("dataSaver") == "true" }

func (s *Source) resolveAtHome(ctx context.Context, chapterID string) (*atHomeResp, error) {
	var r atHomeResp
	if err := s.getJSON(ctx, "/at-home/server/"+chapterID, nil, &r); err != nil {
		return nil, err
	}
	if r.BaseURL == "" || r.Chapter.Hash == "" {
		return nil, fmt.Errorf("at-home: empty answer")
	}
	s.mu.Lock()
	s.atHome[chapterID] = atHomeEntry{base: r.BaseURL, at: time.Now()}
	s.mu.Unlock()
	return &r, nil
}

func (s *Source) Pages(ctx context.Context, itemID, chapterID string) ([]model.PageRef, error) {
	if !uuidRE.MatchString(chapterID) {
		return nil, srcutil.BadID()
	}
	r, err := s.resolveAtHome(ctx, chapterID)
	if err != nil {
		return nil, s.fail("pages", err)
	}
	files, mode := r.Chapter.Data, "data"
	if s.dataSaver() && len(r.Chapter.DataSaver) > 0 {
		files, mode = r.Chapter.DataSaver, "data-saver"
	}
	out := make([]model.PageRef, 0, len(files))
	for i, f := range files {
		out = append(out, model.PageRef{Index: i, Ref: strings.Join([]string{chapterID, mode, r.Chapter.Hash, f}, "/")})
	}
	return out, nil
}

var pageRefRE = regexp.MustCompile(`^([0-9a-f-]{36})/(data|data-saver)/([0-9a-f]+)/([A-Za-z0-9._-]+)$`)

func (s *Source) FetchPage(ctx context.Context, p model.PageRef) (io.ReadCloser, string, error) {
	m := pageRefRE.FindStringSubmatch(p.Ref)
	if m == nil {
		return nil, "", srcutil.BadID()
	}
	chapterID := m[1]
	s.mu.Lock()
	e, ok := s.atHome[chapterID]
	s.mu.Unlock()
	if !ok || time.Since(e.at) > 10*time.Minute {
		r, err := s.resolveAtHome(ctx, chapterID)
		if err != nil {
			return nil, "", s.fail("page server", err)
		}
		e.base = r.BaseURL
	}
	u := e.base + "/" + m[2] + "/" + m[3] + "/" + m[4]
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	req.Header.Set("User-Agent", httpx.UA)
	resp, err := s.img.Do(req)
	if err != nil {
		return nil, "", s.fail("page", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, "", s.fail("page", &httpx.StatusError{URL: u, Status: resp.StatusCode})
	}
	return resp.Body, resp.Header.Get("Content-Type"), nil
}

var (
	_ model.Source       = (*Source)(nil)
	_ model.ComicFetcher = (*Source)(nil)
	_ model.Explorer     = (*Source)(nil)
	_ model.Configurable = (*Source)(nil)
)
