// Package baozi is the Baozi Manhua comic source (Chinese; plain HTML, no login, no JS needed).
//
//	search   GET {mirror}/search?q=…                         → comics-card list (one page)
//	detail   GET {mirror}/comic/{slug}                       → title, author, tags, chapter links
//	                                                           /user/page_direct?comic_id=&section_slot=&chapter_slot=
//	pages    GET {mirror}/user/page_direct?…  (302 to the reader host, e.g. www.twbzmg.com/comic/chapter/{slug}/{s}_{c}.html)
//	         → <amp-img id="chapter-img-…" data-src="https://s1.bzcdn.net/scomic/…">; long chapters continue
//	         on {s}_{c}_2.html, … (followed as part of the same chapter)
//	images   plain GET, no Referer needed (2026-12)
//
// www.baozimh.com answers 403 from some exits (seen from a proxied dev machine); the mirror is a setting.
// Item id = comic slug; chapter id = "{section}_{chapter}" slots.
package baozi

import (
	"context"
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

	"golang.org/x/net/html"

	"bookhub/internal/config"
	"bookhub/internal/model"
	"bookhub/internal/sources/httpx"
	"bookhub/internal/sources/srcutil"
)

const (
	ID   = "baozi"
	name = "包子漫画"
)

var defaultMirrors = []string{"https://www.twmanga.com", "https://www.baozimh.com", "https://cn.baozimh.com"}

// imageHosts are the hosts page images may come from (page refs are checked against them).
var imageHosts = []string{"bzcdn.net", "baozimh.com", "twmanga.com", "baozicdn.com", "twbzmg.com"}

type Deps struct {
	Config   *config.Config
	Store    model.SourceStore
	OnStatus func(model.SourceStatus)
	Log      *slog.Logger
}

type Source struct {
	d       Deps
	mirrors *srcutil.Mirrors
	client  *http.Client
	img     *http.Client

	homeMu sync.Mutex
	home   []HomeSection // the front page's sections (explore), kept for homeTTL
	homeAt time.Time
}

const homeTTL = 10 * time.Minute

func New(d Deps) *Source {
	st := srcutil.LoadSettings(context.Background(), d.Store, ID)
	return &Source{d: d, mirrors: srcutil.NewMirrors(nil, defaultMirrors, st),
		client: httpx.Plain(d.Config, ID, 30*time.Second), img: httpx.Plain(d.Config, ID, 60*time.Second)}
}

func (s *Source) Info() model.SourceInfo {
	hosts := []string{}
	for _, m := range s.mirrors.List() {
		hosts = append(hosts, strings.TrimPrefix(m, "https://"))
	}
	hosts = append(hosts, "*.twbzmg.com", "*.bzcdn.net", "static-tw.baozimh.com")
	return model.SourceInfo{ID: ID, Name: name, Kind: model.KindComic, Version: "1", Hosts: hosts,
		Caps: model.SourceCaps{Search: true, Download: true, Pages: true}, Filters: []model.SourceFilter{}}
}

func (s *Source) Status(ctx context.Context) model.SourceStatus {
	st := srcutil.Status(model.SourceOK, "", s.mirrors.Details(), srcutil.ActCheck)
	st.CheckedAt = s.mirrors.CheckedAt()
	return st
}

func (s *Source) Settings() []model.SourceSetting { return []model.SourceSetting{s.mirrors.Setting()} }

func (s *Source) ApplySettings(values map[string]*string) error {
	for k := range values {
		if k != "mirror" {
			return model.Errorf(model.CodeBadRequest, "不能修改设置：%s", k)
		}
	}
	if err := s.mirrors.Settings().Apply(context.Background(), values); err != nil {
		return err
	}
	if s.d.OnStatus != nil {
		s.d.OnStatus(s.Status(context.Background()))
	}
	return nil
}

func (s *Source) RunAction(ctx context.Context, action string) (model.SourceStatus, error) {
	if action != "check" {
		return model.SourceStatus{}, srcutil.UnknownAction(action)
	}
	err := s.mirrors.Check(ctx, func(ctx context.Context, base string) error {
		_, err := s.get(ctx, base+"/search?q="+url.QueryEscape("海贼王"))
		return err
	})
	if s.d.OnStatus != nil {
		s.d.OnStatus(s.Status(ctx))
	}
	if err != nil {
		return model.SourceStatus{}, s.fail("check", err)
	}
	return s.Status(ctx), nil
}

func (s *Source) fail(op string, err error) error {
	ue := httpx.NetError(name, err)
	s.d.Log.Warn("baozi failed", "op", op, "mirror", s.mirrors.Current(), "code", ue.Code, "err", err)
	return ue
}

func (s *Source) get(ctx context.Context, rawURL string) ([]byte, error) {
	b, _, err := httpx.Get(ctx, s.client, rawURL, map[string]string{"User-Agent": httpx.BrowserUA, "Accept-Language": "zh-CN,zh;q=0.9"})
	return b, err
}

var (
	slugRE    = regexp.MustCompile(`^/comic/([A-Za-z0-9_-]+)$`)
	chapterRE = regexp.MustCompile(`^(\d+)_(\d+)$`)
	slotRE    = regexp.MustCompile(`section_slot=(\d+)&(?:amp;)?chapter_slot=(\d+)`)
	numRE     = regexp.MustCompile(`(\d+(?:\.\d+)?)\s*[話话回章]`)
)

// ---------- search ----------

func (s *Source) Search(ctx context.Context, q model.Query) (*model.SourcePage, error) {
	if strings.TrimSpace(q.Q) == "" {
		return nil, model.Errorf(model.CodeBadRequest, "请输入关键词")
	}
	page := max(q.Page, 1)
	if page > 1 { // the site returns one page of results
		return &model.SourcePage{Items: []model.SourceItem{}, Page: page}, nil
	}
	base := s.mirrors.Current()
	b, err := s.get(ctx, base+"/search?q="+url.QueryEscape(strings.TrimSpace(q.Q)))
	if err != nil {
		return nil, s.fail("search", err)
	}
	items, err := ParseSearch(b, base)
	if err != nil {
		return nil, s.fail("search parse", err)
	}
	return &model.SourcePage{Items: items, Page: 1}, nil
}

// ParseSearch parses the comics-card list of /search and section pages.
func ParseSearch(b []byte, base string) ([]model.SourceItem, error) {
	doc, err := srcutil.Parse(b)
	if err != nil {
		return nil, err
	}
	items := []model.SourceItem{}
	seen := map[string]bool{}
	for _, card := range srcutil.FindAll(doc, srcutil.TagClass("div", "comics-card")) {
		info := srcutil.Find(card, srcutil.TagClass("a", "comics-card__info"))
		if info == nil {
			continue
		}
		m := slugRE.FindStringSubmatch(srcutil.Attr(info, "href"))
		if m == nil || seen[m[1]] {
			continue
		}
		seen[m[1]] = true
		it := model.SourceItem{ID: m[1], Kind: model.KindComic, Authors: []string{}, Formats: []string{}, Tags: []string{},
			Title: srcutil.Text(srcutil.Find(info, srcutil.Tag("h3"))), URL: srcutil.Str(base + "/comic/" + m[1])}
		// the small line is the authors, except on "Latest updates" cards where it is the latest chapter ("Updated to chapter 332 …")
		if a := srcutil.Text(srcutil.Find(info, srcutil.TagClass("small", "tags"))); a != "" {
			if latest, ok := strings.CutPrefix(a, "更新至"); ok {
				if latest = strings.Join(strings.Fields(latest), " "); latest != "" {
					it.LatestChapter = &latest
				}
			} else {
				it.Authors = splitAuthors(a)
			}
		}
		if img := srcutil.Find(card, srcutil.Tag("amp-img")); img != nil {
			if src := srcutil.Attr(img, "src"); strings.HasPrefix(src, "https://") && !strings.Contains(src, "default_cover") {
				it.CoverURL = &src
			}
		}
		for _, t := range srcutil.FindAll(card, srcutil.TagClass("span", "tab")) {
			if v := srcutil.Text(t); v != "" {
				it.Tags = append(it.Tags, v)
			}
		}
		if it.Title != "" {
			items = append(items, it)
		}
	}
	return items, nil
}

func splitAuthors(s string) []string {
	out := []string{}
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '，' || r == '/' || r == '&' }) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ---------- explore: the front page's sections ----------

type HomeSection struct {
	Title string
	Items []model.SourceItem
}

var homeTitleRE = regexp.MustCompile(`<h2 class="catalog-title">\s*([^<]+?)\s*</h2>`)

// ParseHome splits the front page at its section titles ("Popular comics", "Recommended Chinese comics", …, "Latest updates") and parses each part's cards.
func ParseHome(b []byte, base string) ([]HomeSection, error) {
	ms := homeTitleRE.FindAllSubmatchIndex(b, -1)
	out := []HomeSection{}
	for i, m := range ms {
		end := len(b)
		if i+1 < len(ms) {
			end = ms[i+1][0]
		}
		items, err := ParseSearch(b[m[1]:end], base)
		if err != nil {
			return nil, err
		}
		if len(items) > 0 {
			out = append(out, HomeSection{Title: string(b[m[2]:m[3]]), Items: items})
		}
	}
	if len(out) == 0 {
		return nil, model.Errorf(model.CodeSourceError, "未能识别包子漫画的首页")
	}
	return out, nil
}

func (s *Source) homeSections(ctx context.Context) ([]HomeSection, error) {
	s.homeMu.Lock()
	defer s.homeMu.Unlock()
	if s.home != nil && time.Since(s.homeAt) < homeTTL {
		return s.home, nil
	}
	base := s.mirrors.Current()
	b, err := s.get(ctx, base+"/")
	if err != nil {
		return nil, s.fail("home", err)
	}
	h, err := ParseHome(b, base)
	if err != nil {
		return nil, s.fail("home parse", err)
	}
	s.home, s.homeAt = h, time.Now()
	return h, nil
}

func (s *Source) Sections(ctx context.Context) ([]model.ExploreSection, error) {
	h, err := s.homeSections(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]model.ExploreSection, 0, len(h))
	for i, x := range h {
		out = append(out, model.ExploreSection{ID: strconv.Itoa(i), Title: x.Title})
	}
	return out, nil
}

func (s *Source) Explore(ctx context.Context, sectionID string, page int) (*model.SourcePage, error) {
	h, err := s.homeSections(ctx)
	if err != nil {
		return nil, err
	}
	i, err := strconv.Atoi(sectionID)
	if err != nil || i < 0 || i >= len(h) {
		return nil, model.Errorf(model.CodeNotFound, "没有这个分区")
	}
	if page > 1 { // one page per section
		return &model.SourcePage{Items: []model.SourceItem{}, Page: page}, nil
	}
	items := make([]model.SourceItem, len(h[i].Items))
	copy(items, h[i].Items)
	return &model.SourcePage{Items: items, Page: 1}, nil
}

// ---------- detail ----------

func (s *Source) Detail(ctx context.Context, itemID string) (*model.SourceDetail, error) {
	if !srcutil.SafeID(itemID) {
		return nil, srcutil.BadID()
	}
	base := s.mirrors.Current()
	b, err := s.get(ctx, base+"/comic/"+itemID)
	if err != nil {
		var se *httpx.StatusError
		if asStatus(err, &se) && se.Status == http.StatusNotFound {
			return nil, model.Errorf(model.CodeNotFound, "包子漫画上没有这部漫画")
		}
		return nil, s.fail("detail", err)
	}
	d, err := ParseDetail(b, itemID, base)
	if err != nil {
		return nil, s.fail("detail parse", err)
	}
	d.SourceID = ID
	return d, nil
}

// ParseDetail parses /comic/{slug}.
func ParseDetail(b []byte, slug, base string) (*model.SourceDetail, error) {
	doc, err := srcutil.Parse(b)
	if err != nil {
		return nil, err
	}
	title := srcutil.Text(srcutil.Find(doc, srcutil.TagClass("h1", "comics-detail__title")))
	if title == "" {
		return nil, model.Errorf(model.CodeSourceError, "未能识别包子漫画的漫画页面")
	}
	it := model.SourceItem{ID: slug, Kind: model.KindComic, Title: title, Formats: []string{}, Tags: []string{},
		Authors:     splitAuthors(srcutil.Text(srcutil.Find(doc, srcutil.TagClass("div", "comics-detail__author")))),
		Description: srcutil.Str(srcutil.Text(srcutil.Find(doc, srcutil.TagClass("p", "comics-detail__desc")))),
		URL:         srcutil.Str(base + "/comic/" + slug), Language: srcutil.Str("zh")}
	extra := []model.LabelValue{}
	if tl := srcutil.Find(doc, srcutil.TagClass("div", "tag-list")); tl != nil {
		for i, t := range srcutil.FindAll(tl, srcutil.TagClass("span", "tag")) {
			v := srcutil.Text(t)
			if i == 0 && (v == "連載中" || v == "连载中" || v == "已完結" || v == "已完结") {
				extra = append(extra, model.LabelValue{Label: "状态", Value: v})
				continue
			}
			if v != "" {
				it.Tags = append(it.Tags, v)
			}
		}
	}
	for _, img := range srcutil.FindAll(doc, srcutil.Tag("amp-img")) {
		src := srcutil.Attr(img, "src")
		if strings.Contains(src, "/cover/") && !strings.Contains(src, "default_cover") {
			it.CoverURL = &src
			break
		}
	}
	type ch struct {
		sec, num int
		title    string
	}
	seen := map[string]bool{}
	var chs []ch
	for _, a := range srcutil.FindAll(doc, srcutil.TagClass("a", "comics-chapters__item")) {
		m := slotRE.FindStringSubmatch(srcutil.Attr(a, "href"))
		if m == nil {
			continue
		}
		key := m[1] + "_" + m[2]
		if seen[key] {
			continue
		}
		seen[key] = true
		sec, _ := strconv.Atoi(m[1])
		n, _ := strconv.Atoi(m[2])
		chs = append(chs, ch{sec, n, srcutil.Text(a)})
	}
	sort.Slice(chs, func(i, j int) bool {
		if chs[i].sec != chs[j].sec {
			return chs[i].sec < chs[j].sec
		}
		return chs[i].num < chs[j].num
	})
	chapters := make([]model.Chapter, 0, len(chs))
	for _, c := range chs {
		mc := model.Chapter{ID: fmt.Sprintf("%d_%d", c.sec, c.num), Title: c.title}
		if m := numRE.FindStringSubmatch(c.title); m != nil {
			mc.Number = srcutil.Float(m[1])
		}
		chapters = append(chapters, mc)
	}
	if len(chapters) > 0 {
		it.LatestChapter = &chapters[len(chapters)-1].Title
	}
	return &model.SourceDetail{SourceItem: it, Variants: []model.Variant{}, Chapters: chapters, Extra: extra}, nil
}

// ---------- pages ----------

func (s *Source) Pages(ctx context.Context, itemID, chapterID string) ([]model.PageRef, error) {
	m := chapterRE.FindStringSubmatch(chapterID)
	if m == nil || !srcutil.SafeID(itemID) {
		return nil, srcutil.BadID()
	}
	start := fmt.Sprintf("%s/user/page_direct?comic_id=%s&section_slot=%s&chapter_slot=%s", s.mirrors.Current(), url.QueryEscape(itemID), m[1], m[2])
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, start, nil)
	req.Header.Set("User-Agent", httpx.BrowserUA)
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, s.fail("pages", err)
	}
	b, err := httpx.ReadAll(resp.Body, httpx.MaxPage)
	resp.Body.Close()
	if err != nil {
		return nil, s.fail("pages", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, s.fail("pages", &httpx.StatusError{URL: start, Status: resp.StatusCode, Snippet: httpx.Snippet(b)})
	}
	pageURL := resp.Request.URL
	var urls []string
	seen := map[string]bool{}
	for part := 1; part <= 30; part++ {
		imgs, next := ParseChapter(b, chapterID)
		for _, u := range imgs {
			if !seen[u] {
				seen[u] = true
				urls = append(urls, u)
			}
		}
		if next == "" {
			break
		}
		nu, err := pageURL.Parse(next)
		if err != nil {
			break
		}
		pageURL = nu
		if b, err = s.get(ctx, nu.String()); err != nil {
			return nil, s.fail("pages (part)", err)
		}
	}
	if len(urls) == 0 {
		return nil, s.fail("pages", model.Errorf(model.CodeSourceError, "这一话没有图片（可能需要在包子漫画网站上查看）"))
	}
	out := make([]model.PageRef, len(urls))
	for i, u := range urls {
		out[i] = model.PageRef{Index: i, Ref: u}
	}
	return out, nil
}

// ParseChapter returns the page image URLs of one chapter page and the link to the chapter's next
// part ({s}_{c}_N.html), if any.
func ParseChapter(b []byte, chapterID string) (imgs []string, next string) {
	doc, err := srcutil.Parse(b)
	if err != nil {
		return nil, ""
	}
	for _, n := range srcutil.FindAll(doc, func(n *html.Node) bool {
		return n.Data == "amp-img" && strings.HasPrefix(srcutil.Attr(n, "id"), "chapter-img-")
	}) {
		src := srcutil.Attr(n, "data-src")
		if src == "" {
			src = srcutil.Attr(n, "src")
		}
		if strings.HasPrefix(src, "https://") {
			imgs = append(imgs, src)
		}
	}
	partRE := regexp.MustCompile(`/` + regexp.QuoteMeta(chapterID) + `_(\d+)\.html$`)
	for _, a := range srcutil.FindAll(doc, srcutil.Tag("a")) {
		href := srcutil.Attr(a, "href")
		if partRE.MatchString(href) && strings.Contains(srcutil.Text(a), "下一") {
			return imgs, href
		}
	}
	return imgs, ""
}

func allowedImage(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return false
	}
	h := u.Hostname()
	for _, d := range imageHosts {
		if h == d || strings.HasSuffix(h, "."+d) {
			return true
		}
	}
	return false
}

func (s *Source) FetchPage(ctx context.Context, p model.PageRef) (io.ReadCloser, string, error) {
	if !allowedImage(p.Ref) {
		return nil, "", srcutil.BadID()
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, p.Ref, nil)
	req.Header.Set("User-Agent", httpx.BrowserUA)
	resp, err := s.img.Do(req)
	if err != nil {
		return nil, "", s.fail("page", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, "", s.fail("page", &httpx.StatusError{URL: p.Ref, Status: resp.StatusCode})
	}
	return resp.Body, resp.Header.Get("Content-Type"), nil
}

func asStatus(err error, se **httpx.StatusError) bool {
	e, ok := err.(*httpx.StatusError)
	if ok {
		*se = e
	}
	return ok
}

var (
	_ model.Source         = (*Source)(nil)
	_ model.ComicFetcher   = (*Source)(nil)
	_ model.StatusReporter = (*Source)(nil)
	_ model.Configurable   = (*Source)(nil)
	_ model.Actioner       = (*Source)(nil)
)
