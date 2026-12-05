// Package opds is a remote OPDS 1.x catalog source (Calibre-Web, Komga, Kavita, COPS, Gutenberg, …).
// The catalog URL and optional HTTP Basic credentials are source settings.
//
//	search   OpenSearch: root feed link rel="search" → OpenSearch description (or a direct atom template)
//	         → template with {searchTerms}
//	explore  navigation entries of the root feed are the sections; a section's page N follows rel="next"
//	detail   item id = base64url(feed URL + "\n" + entry id); the feed is fetched again and the entry found
//	fetch    acquisition links (rel http://opds-spec.org/acquisition*) are the variants; Range resume
//	pages    OPDS-PSE streaming link (rel http://vaemendis.net/opds-pse/stream, {pageNumber}) → one chapter
//
// Every link is resolved against the catalog and must stay on the catalog's host (credentials are only
// ever sent there).
package opds

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"path"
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
	ID   = "opds"
	name = "OPDS 书库"

	relAcquisition = "http://opds-spec.org/acquisition"
	relImage       = "http://opds-spec.org/image"
	relThumbnail   = "http://opds-spec.org/image/thumbnail"
	relPSE         = "http://vaemendis.net/opds-pse/stream"
)

type Deps struct {
	Config   *config.Config
	Store    model.SourceStore
	OnStatus func(model.SourceStatus)
	Log      *slog.Logger
}

type Source struct {
	d        Deps
	settings *srcutil.Settings
	client   *http.Client
	dl       *http.Client
	checked  *time.Time
	checkMsg string
	// book feed URL → its cover URL (bookFeedImage)
	feedCovers sync.Map
}

func New(d Deps) *Source {
	return &Source{d: d, settings: srcutil.LoadSettings(context.Background(), d.Store, ID),
		client: httpx.Plain(d.Config, ID, 30*time.Second), dl: httpx.Plain(d.Config, ID, 0)}
}

func (s *Source) root() string { return s.settings.Get("url") }

func (s *Source) Info() model.SourceInfo {
	hosts := []string{}
	if u, err := url.Parse(s.root()); err == nil && u.Host != "" {
		hosts = append(hosts, u.Host)
	}
	title := name
	if t := s.settings.Get("title"); t != "" {
		title = t
	}
	return model.SourceInfo{ID: ID, Name: title, Kind: model.KindEbook, Version: "1", Hosts: hosts,
		Caps: model.SourceCaps{Search: true, Download: true, Pages: true}, Filters: []model.SourceFilter{}}
}

func (s *Source) Status(ctx context.Context) model.SourceStatus {
	if s.root() == "" {
		return srcutil.Status(model.SourceNeedsSetup, "未设置 OPDS 地址", nil)
	}
	details := []model.LabelValue{{Label: "地址", Value: s.root()}}
	if s.settings.Get("username") != "" {
		details = append(details, model.LabelValue{Label: "用户", Value: s.settings.Get("username")})
	}
	if s.checkMsg != "" {
		details = append(details, model.LabelValue{Label: "检测结果", Value: s.checkMsg})
	}
	st := srcutil.Status(model.SourceOK, "", details, srcutil.ActCheck)
	st.CheckedAt = s.checked
	return st
}

func (s *Source) Settings() []model.SourceSetting {
	v := func(k string) *string {
		x := s.settings.Get(k)
		return &x
	}
	return []model.SourceSetting{
		{Key: "url", Label: "OPDS 地址", Type: "text", Value: v("url"), Help: "目录根地址，如 https://calibre.example.com/opds"},
		{Key: "search", Label: "搜索地址", Type: "text", Value: v("search"),
			Help: "可选。书库自带的搜索描述失效时填写，用 {searchTerms} 代表关键词，如 https://www.gutenberg.org/ebooks/search.opds/?query={searchTerms}"},
		{Key: "title", Label: "显示名称", Type: "text", Value: v("title")},
		{Key: "username", Label: "用户名", Type: "text", Value: v("username")},
		{Key: "password", Label: "密码", Type: "password", Value: nil, Set: s.settings.Get("password") != ""},
	}
}

func (s *Source) ApplySettings(values map[string]*string) error {
	for k, v := range values {
		switch k {
		case "url":
			if v != nil && *v != "" {
				u, err := url.Parse(strings.TrimSpace(*v))
				if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
					return model.Errorf(model.CodeBadRequest, "OPDS 地址必须是 http(s) 网址")
				}
			}
		case "search":
			if v != nil && *v != "" && !strings.Contains(*v, "{searchTerms}") {
				return model.Errorf(model.CodeBadRequest, "搜索地址里要有 {searchTerms}")
			}
		case "title", "username", "password":
		default:
			return model.Errorf(model.CodeBadRequest, "不能修改设置：%s", k)
		}
	}
	if err := s.settings.Apply(context.Background(), values); err != nil {
		return err
	}
	s.checkMsg, s.checked = "", nil
	if s.d.OnStatus != nil {
		s.d.OnStatus(s.Status(context.Background()))
	}
	return nil
}

func (s *Source) RunAction(ctx context.Context, action string) (model.SourceStatus, error) {
	if action != "check" {
		return model.SourceStatus{}, srcutil.UnknownAction(action)
	}
	f, err := s.feed(ctx, "")
	now := time.Now().UTC()
	s.checked = &now
	if err != nil {
		s.checkMsg = "失败"
		return model.SourceStatus{}, s.fail("check", err)
	}
	s.checkMsg = fmt.Sprintf("正常（%s，%d 个条目）", f.Title, len(f.Entries))
	if s.d.OnStatus != nil {
		s.d.OnStatus(s.Status(ctx))
	}
	return s.Status(ctx), nil
}

func (s *Source) fail(op string, err error) error {
	ue := httpx.NetError(name, err)
	s.d.Log.Warn("opds failed", "op", op, "code", ue.Code, "err", err)
	return ue
}

// ---------- feed model ----------

type Link struct {
	Rel   string `xml:"rel,attr"`
	Href  string `xml:"href,attr"`
	Type  string `xml:"type,attr"`
	Title string `xml:"title,attr"`
	Count string `xml:"http://vaemendis.net/opds-pse/ns count,attr"`
}

type Entry struct {
	ID      string `xml:"id"`
	Title   string `xml:"title"`
	Updated string `xml:"updated"`
	Authors []struct {
		Name string `xml:"name"`
	} `xml:"author"`
	Summary    string `xml:"summary"`
	Content    string `xml:"content"`
	Language   string `xml:"http://purl.org/dc/terms/ language"`
	Issued     string `xml:"http://purl.org/dc/terms/ issued"`
	Publisher  string `xml:"http://purl.org/dc/terms/ publisher"`
	Identifier string `xml:"http://purl.org/dc/terms/ identifier"`
	Categories []struct {
		Term  string `xml:"term,attr"`
		Label string `xml:"label,attr"`
	} `xml:"category"`
	Links []Link `xml:"link"`
}

type Feed struct {
	Title   string  `xml:"title"`
	Links   []Link  `xml:"link"`
	Entries []Entry `xml:"entry"`
	URL     *url.URL
}

func (f *Feed) link(rel string) *Link {
	for i := range f.Links {
		if f.Links[i].Rel == rel {
			return &f.Links[i]
		}
	}
	return nil
}

// ParseFeed parses an OPDS Atom feed fetched from u.
func ParseFeed(b []byte, u *url.URL) (*Feed, error) {
	var f Feed
	if err := xml.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("not an OPDS feed: %w", err)
	}
	f.URL = u
	return &f, nil
}

func isAcquisition(l Link) bool { return strings.HasPrefix(l.Rel, relAcquisition) }

func isNavigation(e Entry) bool {
	for _, l := range e.Links {
		if isAcquisition(l) || l.Rel == relPSE {
			return false
		}
	}
	for _, l := range e.Links {
		if strings.Contains(l.Type, "application/atom+xml") && (l.Rel == "" || l.Rel == "subsection" || l.Rel == "alternate" || strings.HasPrefix(l.Rel, "http://opds-spec.org/sort") || l.Rel == "http://opds-spec.org/featured") {
			return true
		}
	}
	return false
}

// formatOf maps an acquisition MIME type to a format id.
func formatOf(typ, href string) string {
	mt, _, _ := mime.ParseMediaType(typ)
	switch mt {
	case "application/epub+zip":
		return "epub"
	case "application/pdf":
		return "pdf"
	case "application/x-mobipocket-ebook":
		return "mobi"
	case "application/vnd.amazon.ebook", "application/x-mobi8-ebook", "application/azw3":
		return "azw3"
	case "application/x-cbz", "application/vnd.comicbook+zip":
		return "cbz"
	case "application/x-cbr", "application/vnd.comicbook-rar":
		return "cbr"
	case "application/x-fictionbook+xml", "application/fb2+zip":
		return "fb2"
	case "text/plain":
		return "txt"
	}
	if ext := strings.TrimPrefix(path.Ext(strings.SplitN(href, "?", 2)[0]), "."); ext != "" && len(ext) <= 5 {
		return strings.ToLower(ext)
	}
	return strings.TrimPrefix(mt, "application/")
}

// ---------- HTTP ----------

func (s *Source) resolve(base *url.URL, href string) (*url.URL, error) {
	root, err := url.Parse(s.root())
	if err != nil || root.Host == "" {
		return nil, model.Errorf(model.CodeUnavailable, "未设置 OPDS 地址").WithAction(model.ActionSettings, "打开设置")
	}
	if base == nil {
		base = root
	}
	u, err := base.Parse(href)
	if err != nil {
		return nil, srcutil.BadID()
	}
	if u.Host != root.Host || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, model.Errorf(model.CodeBadRequest, "链接不在 OPDS 书库的主机上：%s", u.Host)
	}
	return u, nil
}

func (s *Source) request(ctx context.Context, u *url.URL, offset int64) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", httpx.UA)
	req.Header.Set("Accept", "application/atom+xml, application/xml;q=0.9, */*;q=0.5")
	if user := s.settings.Get("username"); user != "" {
		req.SetBasicAuth(user, s.settings.Get("password"))
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	return req, nil
}

func (s *Source) getBytes(ctx context.Context, u *url.URL) ([]byte, error) {
	req, err := s.request(ctx, u, 0)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := httpx.ReadAll(resp.Body, httpx.MaxPage)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, model.Errorf(model.CodeSourceLogin, "OPDS 书库需要正确的用户名和密码").WithAction(model.ActionSettings, "打开设置")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &httpx.StatusError{URL: u.Redacted(), Status: resp.StatusCode, Snippet: httpx.Snippet(b)}
	}
	return b, nil
}

// feed fetches and parses a feed; href "" = the root.
func (s *Source) feed(ctx context.Context, href string) (*Feed, error) {
	u, err := s.resolve(nil, href)
	if err != nil {
		return nil, err
	}
	b, err := s.getBytes(ctx, u)
	if err != nil {
		return nil, err
	}
	return ParseFeed(b, u)
}

// ---------- items ----------

func itemID(feedURL, entryID string) string { return srcutil.EncodeID(feedURL + "\n" + entryID) }

func (s *Source) toItem(f *Feed, e Entry) model.SourceItem {
	it := model.SourceItem{ID: itemID(f.URL.String(), e.ID), Kind: model.KindEbook, Title: strings.TrimSpace(e.Title),
		Authors: []string{}, Formats: []string{}, Tags: []string{}, Language: srcutil.Str(e.Language), Publisher: srcutil.Str(e.Publisher)}
	for _, a := range e.Authors {
		if n := strings.TrimSpace(a.Name); n != "" {
			it.Authors = append(it.Authors, n)
		}
	}
	desc := strings.TrimSpace(e.Summary)
	if desc == "" {
		desc = strings.TrimSpace(e.Content)
	}
	it.Description = srcutil.Str(desc)
	if len(e.Issued) >= 4 {
		it.Year = srcutil.Int(e.Issued[:4])
	}
	for _, c := range e.Categories {
		if l := firstNonEmpty(c.Label, c.Term); l != "" {
			it.Tags = append(it.Tags, l)
		}
	}
	seenFmt := map[string]bool{}
	var cover, thumb string
	for _, l := range e.Links {
		switch {
		case isAcquisition(l):
			if f := formatOf(l.Type, l.Href); f != "" && !seenFmt[f] {
				seenFmt[f] = true
				it.Formats = append(it.Formats, f)
				if f == "cbz" || f == "cbr" {
					it.Kind = model.KindComic
				}
			}
		case l.Rel == relPSE:
			it.Kind = model.KindComic
		case l.Rel == relImage:
			cover = l.Href
		case l.Rel == relThumbnail:
			thumb = l.Href
		}
	}
	if c := firstNonEmpty(cover, thumb); c != "" && !strings.HasPrefix(c, "data:") {
		if u, err := f.URL.Parse(c); err == nil {
			cu := u.String()
			it.CoverURL = &cu // proxied by the registry (CoverFetcher) so credentials stay server-side
		}
	}
	if strings.HasPrefix(e.Identifier, "urn:isbn:") {
		it.ISBN = strings.TrimPrefix(e.Identifier, "urn:isbn:")
	}
	return it
}

// page lists a search result or section feed. Some catalogs (Project Gutenberg) list each book as a navigation
// entry pointing to the book's own feed, whose entries are its editions: such an entry is a book item (id = that
// feed, entry ""), recognised in search results, or by an author or a cover image elsewhere (a category entry has
// neither).
func (s *Source) page(f *Feed, page int, search bool) *model.SourcePage {
	out := &model.SourcePage{Items: []model.SourceItem{}, Page: page, HasMore: f.link("next") != nil}
	for _, e := range f.Entries {
		if !isNavigation(e) {
			out.Items = append(out.Items, s.toItem(f, e))
			continue
		}
		if !search && len(e.Authors) == 0 && !hasImage(e) {
			continue
		}
		if u := navTarget(f, e); u != "" {
			it := s.toItem(f, e)
			it.ID = itemID(u, "")
			if it.CoverURL == nil {
				// the list has no cover (Gutenberg: a generic data: icon); the book's own feed has it, read when shown
				c := bookFeedCover + u
				it.CoverURL = &c
			}
			if len(it.Authors) == 0 {
				// Gutenberg puts the author as the entry's plain-text content
				if c := strings.TrimSpace(e.Content); c != "" && len(c) < 80 && !strings.Contains(c, "\n") {
					it.Authors = []string{c}
					it.Description = nil
				}
			}
			out.Items = append(out.Items, it)
		}
	}
	return out
}

func hasImage(e Entry) bool {
	for _, l := range e.Links {
		if l.Rel == relImage || l.Rel == relThumbnail {
			return true
		}
	}
	return false
}

// navTarget is the absolute URL of a navigation entry's feed link.
func navTarget(f *Feed, e Entry) string {
	for _, l := range e.Links {
		if strings.Contains(l.Type, "application/atom+xml") {
			if u, err := f.URL.Parse(l.Href); err == nil {
				return u.String()
			}
		}
	}
	return ""
}

// follow walks rel="next" page-1 times from f.
func (s *Source) follow(ctx context.Context, f *Feed, page int) (*Feed, error) {
	for i := 1; i < page; i++ {
		next := f.link("next")
		if next == nil {
			return &Feed{URL: f.URL}, nil
		}
		u, err := s.resolve(f.URL, next.Href)
		if err != nil {
			return nil, err
		}
		if f, err = s.feed(ctx, u.String()); err != nil {
			return nil, err
		}
	}
	return f, nil
}

// ---------- search / explore ----------

func (s *Source) searchTemplate(ctx context.Context) (string, error) {
	if t := strings.TrimSpace(s.settings.Get("search")); t != "" {
		return t, nil
	}
	root, err := s.feed(ctx, "")
	if err != nil {
		return "", err
	}
	l := root.link("search")
	if l == nil {
		return "", model.Errorf(model.CodeSourceError, "这个 OPDS 书库不支持搜索")
	}
	u, err := s.resolve(root.URL, l.Href)
	if err != nil {
		return "", err
	}
	if strings.Contains(l.Type, "atom") || strings.Contains(u.String(), "searchTerms") || strings.Contains(l.Href, "{searchTerms}") {
		return strings.ReplaceAll(l.Href, "%7BsearchTerms%7D", "{searchTerms}"), nil
	}
	b, err := s.getBytes(ctx, u)
	if err != nil {
		return "", err
	}
	var osd struct {
		URLs []struct {
			Type     string `xml:"type,attr"`
			Template string `xml:"template,attr"`
		} `xml:"Url"`
	}
	if err := xml.Unmarshal(b, &osd); err != nil {
		return "", fmt.Errorf("opensearch description: %w", err)
	}
	for _, x := range osd.URLs {
		if strings.Contains(x.Type, "atom") {
			return x.Template, nil
		}
	}
	return "", model.Errorf(model.CodeSourceError, "这个 OPDS 书库的搜索不返回 OPDS 结果")
}

func (s *Source) Search(ctx context.Context, q model.Query) (*model.SourcePage, error) {
	if strings.TrimSpace(q.Q) == "" {
		return nil, model.Errorf(model.CodeBadRequest, "请输入关键词")
	}
	tpl, err := s.searchTemplate(ctx)
	if err != nil {
		return nil, s.fail("search", err)
	}
	href := strings.ReplaceAll(tpl, "{searchTerms}", url.QueryEscape(strings.TrimSpace(q.Q)))
	for _, opt := range []string{"{startPage?}", "{startIndex?}", "{count?}", "{language?}"} {
		href = strings.ReplaceAll(href, opt, "")
	}
	f, err := s.feed(ctx, href)
	if err != nil {
		return nil, s.fail("search", err)
	}
	page := max(q.Page, 1)
	if f, err = s.follow(ctx, f, page); err != nil {
		return nil, s.fail("search", err)
	}
	return s.page(f, page, true), nil
}

func (s *Source) Sections(ctx context.Context) ([]model.ExploreSection, error) {
	root, err := s.feed(ctx, "")
	if err != nil {
		return nil, s.fail("sections", err)
	}
	out := []model.ExploreSection{}
	for _, e := range root.Entries {
		if !isNavigation(e) {
			continue
		}
		for _, l := range e.Links {
			if strings.Contains(l.Type, "atom+xml") {
				if u, err := root.URL.Parse(l.Href); err == nil {
					out = append(out, model.ExploreSection{ID: srcutil.EncodeID(u.String()), Title: strings.TrimSpace(e.Title)})
				}
				break
			}
		}
	}
	return out, nil
}

func (s *Source) Explore(ctx context.Context, sectionID string, page int) (*model.SourcePage, error) {
	href, err := srcutil.DecodeID(sectionID)
	if err != nil {
		return nil, err
	}
	f, err := s.feed(ctx, href)
	if err != nil {
		return nil, s.fail("explore", err)
	}
	page = max(page, 1)
	if f, err = s.follow(ctx, f, page); err != nil {
		return nil, s.fail("explore", err)
	}
	return s.page(f, page, false), nil
}

// ---------- detail / fetch / pages ----------

func (s *Source) entry(ctx context.Context, itemID string) (*Feed, *Entry, error) {
	raw, err := srcutil.DecodeID(itemID)
	if err != nil {
		return nil, nil, err
	}
	feedURL, entryID, ok := strings.Cut(raw, "\n")
	if !ok {
		return nil, nil, srcutil.BadID()
	}
	f, err := s.feed(ctx, feedURL)
	if err != nil {
		return nil, nil, err
	}
	if entryID == "" {
		return f, bookOfFeed(f), nil
	}
	for i := range f.Entries {
		if f.Entries[i].ID == entryID {
			return f, &f.Entries[i], nil
		}
	}
	return nil, nil, model.Errorf(model.CodeNotFound, "OPDS 书库里已经没有这个条目")
}

// bookOfFeed merges a book's own feed (one entry per edition) into one entry: the metadata of the first edition
// with acquisition links, the links of all editions in feed order (variant ids are indexes into them).
func bookOfFeed(f *Feed) *Entry {
	var base *Entry
	links := []Link{}
	for i := range f.Entries {
		e := &f.Entries[i]
		if isNavigation(*e) {
			continue
		}
		if base == nil {
			base = e
		}
		links = append(links, e.Links...)
	}
	if base == nil {
		return &Entry{Title: f.Title}
	}
	m := *base
	if m.Title == "" {
		m.Title = f.Title
	}
	m.Links = links
	return &m
}

func (s *Source) Detail(ctx context.Context, itemID string) (*model.SourceDetail, error) {
	f, e, err := s.entry(ctx, itemID)
	if err != nil {
		return nil, s.fail("detail", err)
	}
	it := s.toItem(f, *e)
	it.ID, it.SourceID = itemID, ID
	d := &model.SourceDetail{SourceItem: it, Variants: []model.Variant{}, Chapters: []model.Chapter{}, Extra: []model.LabelValue{}}
	lang := ""
	if it.Language != nil {
		lang = *it.Language
	}
	for i, l := range e.Links {
		switch {
		case isAcquisition(l):
			if l.Rel != relAcquisition && l.Rel != relAcquisition+"/open-access" {
				continue // buy / borrow / subscribe links are not downloads
			}
			fmtID := formatOf(l.Type, l.Href)
			d.Variants = append(d.Variants, model.Variant{ID: strconv.Itoa(i), Format: fmtID, Language: it.Language,
				Label: srcutil.VariantLabel(fmtID, 0, lang), Note: srcutil.Str(l.Title)})
		case l.Rel == relPSE:
			n, _ := strconv.Atoi(l.Count)
			c := model.Chapter{ID: strconv.Itoa(i), Title: "全本"}
			if n > 0 {
				c.Pages = &n
			}
			d.Chapters = append(d.Chapters, c)
		}
	}
	return d, nil
}

func (s *Source) linkAt(ctx context.Context, itemID, idx string, want func(Link) bool) (*Feed, *Entry, Link, error) {
	f, e, err := s.entry(ctx, itemID)
	if err != nil {
		return nil, nil, Link{}, err
	}
	i, err := strconv.Atoi(idx)
	if err != nil || i < 0 || i >= len(e.Links) || !want(e.Links[i]) {
		return nil, nil, Link{}, srcutil.BadID()
	}
	return f, e, e.Links[i], nil
}

func (s *Source) Fetch(ctx context.Context, itemID, variantID string) (*model.Download, error) {
	f, e, l, err := s.linkAt(ctx, itemID, variantID, isAcquisition)
	if err != nil {
		return nil, s.fail("fetch", err)
	}
	u, err := s.resolve(f.URL, l.Href)
	if err != nil {
		return nil, s.fail("fetch", err)
	}
	open := func(ctx context.Context, offset int64) (io.ReadCloser, int64, *http.Response, error) {
		req, err := s.request(ctx, u, offset)
		if err != nil {
			return nil, -1, nil, err
		}
		resp, err := s.dl.Do(req)
		if err != nil {
			return nil, -1, nil, err
		}
		switch {
		case offset > 0 && resp.StatusCode == http.StatusPartialContent, offset == 0 && resp.StatusCode == http.StatusOK:
			total := resp.ContentLength
			if offset > 0 {
				total = -1
				var a, b, t int64
				if _, err := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/%d", &a, &b, &t); err == nil {
					total = t
				}
			}
			return resp.Body, total, resp, nil
		default:
			resp.Body.Close()
			return nil, -1, resp, &httpx.StatusError{URL: u.Redacted(), Status: resp.StatusCode}
		}
	}
	body, total, resp, err := open(ctx, 0)
	if err != nil {
		return nil, s.fail("fetch", err)
	}
	fn := ""
	if _, p, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); err == nil {
		fn = path.Base(p["filename"])
	}
	format := formatOf(l.Type, l.Href)
	if fn == "" || fn == "." {
		fn = sanitize(e.Title) + "." + format
	}
	first := make(chan io.ReadCloser, 1)
	first <- body
	return &model.Download{Filename: fn, Format: format, Size: total,
		Open: func(ctx context.Context, offset int64) (io.ReadCloser, int64, error) {
			select {
			case rc := <-first:
				if offset == 0 {
					return rc, total, nil
				}
				rc.Close()
			default:
			}
			rc, t, _, err := open(ctx, offset)
			if err != nil {
				return nil, -1, s.fail("fetch", err)
			}
			return rc, t, nil
		}}, nil
}

func sanitize(s string) string {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) || r < 32 {
			return '_'
		}
		return r
	}, strings.TrimSpace(s))
	if s == "" {
		return "book"
	}
	return s
}

// Pages lists an OPDS-PSE stream as pages (chapterID = the link index).
func (s *Source) Pages(ctx context.Context, itemID, chapterID string) ([]model.PageRef, error) {
	f, _, l, err := s.linkAt(ctx, itemID, chapterID, func(l Link) bool { return l.Rel == relPSE })
	if err != nil {
		return nil, s.fail("pages", err)
	}
	n, _ := strconv.Atoi(l.Count)
	if n <= 0 {
		return nil, s.fail("pages", model.Errorf(model.CodeSourceError, "OPDS 书库没有给出页数"))
	}
	tpl, err := s.resolve(f.URL, strings.ReplaceAll(l.Href, "{pageNumber}", "PAGENUMBER"))
	if err != nil {
		return nil, s.fail("pages", err)
	}
	out := make([]model.PageRef, n)
	for i := 0; i < n; i++ {
		out[i] = model.PageRef{Index: i, Ref: strings.ReplaceAll(strings.ReplaceAll(tpl.String(), "%7BmaxWidth%7D", "0"), "PAGENUMBER", strconv.Itoa(i))}
	}
	return out, nil
}

func (s *Source) fetchImage(ctx context.Context, raw string) (io.ReadCloser, string, error) {
	u, err := s.resolve(nil, raw)
	if err != nil {
		return nil, "", err
	}
	req, err := s.request(ctx, u, 0)
	if err != nil {
		return nil, "", err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, "", s.fail("image", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, "", s.fail("image", &httpx.StatusError{URL: u.Redacted(), Status: resp.StatusCode})
	}
	return resp.Body, resp.Header.Get("Content-Type"), nil
}

func (s *Source) FetchPage(ctx context.Context, p model.PageRef) (io.ReadCloser, string, error) {
	return s.fetchImage(ctx, p.Ref)
}

// bookFeedCover marks a cover ref that names a book's feed instead of an image: the cover is that feed's image link.
const bookFeedCover = "bookfeed:"

// FetchCover proxies covers: they may need the catalog's credentials.
func (s *Source) FetchCover(ctx context.Context, ref string) (io.ReadCloser, string, error) {
	if feedURL, ok := strings.CutPrefix(ref, bookFeedCover); ok {
		img, err := s.bookFeedImage(ctx, feedURL)
		if err != nil {
			return nil, "", err
		}
		ref = img
	}
	return s.fetchImage(ctx, ref)
}

// bookFeedImage finds the cover link of a book's own feed (cached: a list shows many covers, each is asked once).
func (s *Source) bookFeedImage(ctx context.Context, feedURL string) (string, error) {
	if v, ok := s.feedCovers.Load(feedURL); ok {
		return v.(string), nil
	}
	f, err := s.feed(ctx, feedURL)
	if err != nil {
		return "", s.fail("cover", err)
	}
	e := bookOfFeed(f)
	var cover, thumb string
	for _, l := range e.Links {
		switch {
		case l.Rel == relImage && !strings.HasPrefix(l.Href, "data:"):
			cover = l.Href
		case l.Rel == relThumbnail && !strings.HasPrefix(l.Href, "data:"):
			thumb = l.Href
		}
	}
	c := firstNonEmpty(cover, thumb)
	if c == "" {
		return "", model.Errorf(model.CodeNotFound, "这本书没有封面")
	}
	u, err := f.URL.Parse(c)
	if err != nil {
		return "", err
	}
	s.feedCovers.Store(feedURL, u.String())
	return u.String(), nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

var (
	_ model.Source         = (*Source)(nil)
	_ model.EbookFetcher   = (*Source)(nil)
	_ model.ComicFetcher   = (*Source)(nil)
	_ model.Explorer       = (*Source)(nil)
	_ model.StatusReporter = (*Source)(nil)
	_ model.Configurable   = (*Source)(nil)
	_ model.Actioner       = (*Source)(nil)
	_ model.CoverFetcher   = (*Source)(nil)
)
