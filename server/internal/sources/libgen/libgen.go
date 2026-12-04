// Package libgen is the Library Genesis source (libgen.li family of mirrors).
//
//	search   GET {mirror}/index.php?req=…&res=25&page=N (files tab: libgen, fiction, comics) → HTML table
//	detail   GET {mirror}/ads.php?md5=…  (title, authors, ISBN, cover, one-time get.php key)
//	         GET {mirror}/json.php?object=f&md5=… (size, extension)
//	fetch    {mirror}/get.php?md5=…&key=… → 307 to a CDN (cdnN.booksdl.lc) → file, Range supported
//
// Item and variant ids are the file MD5 (one file per item). Plain net/http with the source's proxy;
// no fingerprinting is needed. Resolve() is also used by the annas source for MD5 → file.
package libgen

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"

	"bookhub/internal/config"
	"bookhub/internal/model"
	"bookhub/internal/sources/httpx"
	"bookhub/internal/sources/srcutil"
)

const (
	ID   = "libgen"
	name = "LibGen"
)

var defaultMirrors = []string{"https://libgen.li", "https://libgen.vg", "https://libgen.la", "https://libgen.bz"}

type Deps struct {
	Config   *config.Config
	Store    model.SourceStore
	OnStatus func(model.SourceStatus)
	Log      *slog.Logger
}

type Source struct {
	d       Deps
	mirrors *srcutil.Mirrors
	client  *http.Client // pages (30 s)
	dl      *http.Client // downloads (no overall timeout; ctx bounds it)
}

func New(d Deps) *Source {
	st := srcutil.LoadSettings(context.Background(), d.Store, ID)
	c := httpx.Plain(d.Config, ID, 30*time.Second)
	dl := httpx.Plain(d.Config, ID, 0)
	dl.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Source{d: d, mirrors: srcutil.NewMirrors(d.Config.LibgenMirrors, defaultMirrors, st), client: c, dl: dl}
}

func (s *Source) Info() model.SourceInfo {
	hosts := []string{"*.booksdl.lc"}
	for _, m := range s.mirrors.List() {
		hosts = append(hosts, strings.TrimPrefix(m, "https://"))
	}
	return model.SourceInfo{
		ID: ID, Name: name, Kind: model.KindEbook, Version: "1", Hosts: hosts,
		Caps: model.SourceCaps{Search: true, Download: true},
		Filters: []model.SourceFilter{
			{Key: "topics", Label: "分类", Type: "multi", Options: []model.Option{
				{Value: "l", Label: "非小说"}, {Value: "f", Label: "小说"}, {Value: "c", Label: "漫画"}, {Value: "m", Label: "杂志"}}},
		},
	}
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
	s.publish()
	return nil
}

func (s *Source) publish() {
	if s.d.OnStatus != nil {
		s.d.OnStatus(s.Status(context.Background()))
	}
}

func (s *Source) RunAction(ctx context.Context, action string) (model.SourceStatus, error) {
	if action != "check" {
		return model.SourceStatus{}, srcutil.UnknownAction(action)
	}
	err := s.mirrors.Check(ctx, func(ctx context.Context, base string) error {
		_, _, err := httpx.Get(ctx, s.client, base+"/index.php?req=test&res=25", map[string]string{"User-Agent": httpx.BrowserUA})
		return err
	})
	s.publish()
	if err != nil {
		return model.SourceStatus{}, s.fail("check", err)
	}
	return s.Status(ctx), nil
}

func (s *Source) fail(op string, err error) error {
	ue := httpx.NetError(name, err)
	if ue.Code == model.CodeSourceError && ue.Action != nil && ue.Action.Kind == model.ActionRetry {
		ue.Action = &model.ErrorAction{Kind: model.ActionSettings, Label: "检测镜像"}
	}
	s.d.Log.Warn("libgen failed", "op", op, "mirror", s.mirrors.Current(), "code", ue.Code, "err", err)
	return ue
}

func (s *Source) get(ctx context.Context, rawURL string) ([]byte, error) {
	b, _, err := httpx.Get(ctx, s.client, rawURL, map[string]string{"User-Agent": httpx.BrowserUA})
	return b, err
}

// ---------- search ----------

func (s *Source) Search(ctx context.Context, q model.Query) (*model.SourcePage, error) {
	if strings.TrimSpace(q.Q) == "" {
		return nil, model.Errorf(model.CodeBadRequest, "请输入关键词")
	}
	base := s.mirrors.Current()
	v := url.Values{"req": {strings.TrimSpace(q.Q)}, "res": {"25"}, "columns[]": {"t", "a", "s", "y", "p", "i"},
		"objects[]": {"f"}, "curtab": {"f"}, "filesuns": {"all"}}
	topics := q.Filters["topics"]
	if len(topics) == 0 {
		topics = []string{"l", "f", "c"}
	}
	v["topics[]"] = topics
	if q.Page > 1 {
		v.Set("page", strconv.Itoa(q.Page))
	}
	b, err := s.get(ctx, base+"/index.php?"+v.Encode())
	if err != nil {
		return nil, s.fail("search", err)
	}
	items, pages, err := ParseSearch(b, base)
	if err != nil {
		return nil, s.fail("search parse", err)
	}
	page := max(q.Page, 1)
	return &model.SourcePage{Items: items, Page: page, HasMore: page < pages}, nil
}

var (
	md5RE       = regexp.MustCompile(`md5=([0-9a-fA-F]{32})`)
	paginatorRE = regexp.MustCompile(`new Paginator\("paginator_example_top",\s*(\d+)`)
	isMD5RE     = regexp.MustCompile(`^[0-9a-f]{32}$`)
	adsKeyRE    = regexp.MustCompile(`^(Title|Series|Author\(s\)|Publisher|Year|ISBN|Edition|Language|Pages)\s*:`)
)

// ParseSearch parses the files table of index.php. Returns items and the total page count.
func ParseSearch(b []byte, base string) ([]model.SourceItem, int, error) {
	doc, err := srcutil.Parse(b)
	if err != nil {
		return nil, 0, err
	}
	pages := 1
	if m := paginatorRE.FindSubmatch(b); m != nil {
		pages, _ = strconv.Atoi(string(m[1]))
	}
	table := srcutil.Find(doc, srcutil.TagAttr("table", "id", "tablelibgen"))
	items := []model.SourceItem{}
	if table == nil {
		return items, 0, nil
	}
	seen := map[string]bool{}
	for _, tr := range srcutil.FindAll(table, srcutil.Tag("tr")) {
		var tds []*html.Node
		for c := tr.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && c.Data == "td" {
				tds = append(tds, c)
			}
		}
		if len(tds) < 9 {
			continue
		}
		md5 := ""
		for _, a := range srcutil.FindAll(tds[8], srcutil.Tag("a")) {
			if m := md5RE.FindStringSubmatch(srcutil.Attr(a, "href")); m != nil {
				md5 = strings.ToLower(m[1])
				break
			}
		}
		if md5 == "" || seen[md5] {
			continue
		}
		seen[md5] = true
		title := ""
		if a := srcutil.Find(tds[0], srcutil.Tag("a")); a != nil {
			title = srcutil.Text(a)
		}
		if title == "" {
			continue
		}
		ext := strings.ToLower(srcutil.Text(tds[7]))
		size := srcutil.ParseSize(srcutil.Text(tds[6]))
		it := model.SourceItem{
			ID: md5, Kind: model.KindEbook, Title: title,
			Authors:   splitAuthors(srcutil.Text(tds[1])),
			Publisher: srcutil.Str(srcutil.Text(tds[2])),
			Year:      srcutil.Int(srcutil.Text(tds[3])),
			Language:  srcutil.Str(srcutil.Text(tds[4])),
			Formats:   []string{},
			Size:      srcutil.I64(size),
			Tags:      []string{},
			URL:       srcutil.Str(base + "/ads.php?md5=" + md5),
			MD5:       md5,
		}
		if ext != "" {
			it.Formats = []string{ext}
		}
		items = append(items, it)
	}
	return items, pages, nil
}

func splitAuthors(s string) []string {
	out := []string{}
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ';' || r == '；' }) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ---------- detail ----------

// Ads is the parsed ads.php page of one file.
type Ads struct {
	Title, Publisher, Series string
	Authors                  []string
	Year                     *int
	ISBN                     string
	Cover                    string // absolute URL or ""
	GetURL                   string // absolute get.php URL with the one-time key
}

// ParseAds parses ads.php?md5=.
func ParseAds(b []byte, base string) (*Ads, error) {
	doc, err := srcutil.Parse(b)
	if err != nil {
		return nil, err
	}
	a := &Ads{Authors: []string{}}
	for _, l := range srcutil.FindAll(doc, srcutil.Tag("a")) {
		href := srcutil.Attr(l, "href")
		if strings.HasPrefix(href, "get.php?") || strings.HasPrefix(href, "/get.php?") {
			a.GetURL = base + "/" + strings.TrimPrefix(href, "/")
			break
		}
	}
	for _, img := range srcutil.FindAll(doc, srcutil.Tag("img")) {
		src := srcutil.Attr(img, "src")
		if strings.Contains(src, "covers/") {
			if strings.HasPrefix(src, "/") {
				src = base + src
			}
			a.Cover = src
			break
		}
	}
	// "Title: …", "Author(s): …" lines are text nodes between <br>s inside the GET table cell.
	text := textLines(doc)
	for _, line := range text {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "Title":
			if a.Title == "" {
				a.Title = v
			}
		case "Author(s)":
			if len(a.Authors) == 0 {
				a.Authors = splitAuthors(v)
			}
		case "Publisher":
			if a.Publisher == "" {
				a.Publisher = v
			}
		case "Series":
			if a.Series == "" {
				a.Series = v
			}
		case "Year":
			if a.Year == nil {
				a.Year = srcutil.Int(v)
			}
		case "ISBN":
			if a.ISBN == "" {
				first, _, _ := strings.Cut(v, ";")
				a.ISBN = strings.TrimSpace(first)
			}
		}
	}
	if a.GetURL == "" {
		return nil, fmt.Errorf("ads.php: no get.php link")
	}
	return a, nil
}

// textLines returns the visible text split at element boundaries.
func textLines(doc *html.Node) []string {
	var out []string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && (n.Data == "script" || n.Data == "style") {
			return
		}
		if n.Type == html.TextNode {
			if t := strings.TrimSpace(n.Data); t != "" {
				out = append(out, strings.Join(strings.Fields(t), " "))
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	// Join "Title:" with the following value when the value is in a separate node.
	var joined []string
	for i := 0; i < len(out); i++ {
		if adsKeyRE.MatchString(out[i]) && strings.HasSuffix(out[i], ":") && i+1 < len(out) && !adsKeyRE.MatchString(out[i+1]) {
			joined = append(joined, out[i]+" "+out[i+1])
			i++
			continue
		}
		joined = append(joined, out[i])
	}
	return joined
}

// FileInfo is the subset of json.php?object=f used here.
type FileInfo struct {
	Size int64
	Ext  string
}

func parseFileJSON(b []byte) (*FileInfo, error) {
	var m map[string]struct {
		Filesize  string `json:"filesize"`
		Extension string `json:"extension"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	for _, f := range m {
		n, _ := strconv.ParseInt(f.Filesize, 10, 64)
		return &FileInfo{Size: n, Ext: strings.ToLower(f.Extension)}, nil
	}
	return nil, model.Errorf(model.CodeNotFound, "LibGen 上没有这个文件")
}

func (s *Source) Detail(ctx context.Context, itemID string) (*model.SourceDetail, error) {
	if !isMD5RE.MatchString(itemID) {
		return nil, srcutil.BadID()
	}
	base := s.mirrors.Current()
	b, err := s.get(ctx, base+"/ads.php?md5="+itemID)
	if err != nil {
		return nil, s.fail("detail", err)
	}
	ads, err := ParseAds(b, base)
	if err != nil {
		return nil, s.fail("detail parse", model.Errorf(model.CodeNotFound, "LibGen 上没有这个文件").Wrap(err))
	}
	jb, err := s.get(ctx, base+"/json.php?object=f&md5="+itemID)
	if err != nil {
		return nil, s.fail("detail json", err)
	}
	fi, err := parseFileJSON(jb)
	if err != nil {
		return nil, s.fail("detail json", err)
	}
	it := model.SourceItem{
		SourceID: ID, ID: itemID, Kind: model.KindEbook, Title: ads.Title, Authors: ads.Authors,
		Publisher: srcutil.Str(ads.Publisher), Year: ads.Year, Formats: []string{fi.Ext}, Size: srcutil.I64(fi.Size),
		Tags: []string{}, URL: srcutil.Str(base + "/ads.php?md5=" + itemID), MD5: itemID, ISBN: ads.ISBN,
	}
	if ads.Cover != "" {
		it.CoverURL = &ads.Cover
	}
	extra := []model.LabelValue{{Label: "MD5", Value: itemID}}
	if ads.ISBN != "" {
		extra = append(extra, model.LabelValue{Label: "ISBN", Value: ads.ISBN})
	}
	if ads.Series != "" {
		extra = append(extra, model.LabelValue{Label: "丛书", Value: ads.Series})
	}
	return &model.SourceDetail{SourceItem: it, Chapters: []model.Chapter{}, Extra: extra,
		Variants: []model.Variant{{ID: itemID, Format: fi.Ext, Size: srcutil.I64(fi.Size), Label: srcutil.VariantLabel(fi.Ext, fi.Size, "")}}}, nil
}

// ---------- fetch ----------

func (s *Source) Fetch(ctx context.Context, itemID, variantID string) (*model.Download, error) {
	if !isMD5RE.MatchString(itemID) {
		return nil, srcutil.BadID()
	}
	d, err := Resolve(ctx, s.client, s.dl, s.mirrors.Current(), itemID)
	if err != nil {
		return nil, s.fail("fetch", err)
	}
	s.d.Log.Info("libgen download resolved", "md5", itemID, "file", d.Filename)
	return d, nil
}

// Resolve turns an MD5 into a resumable download through one LibGen mirror:
// ads.php (fresh key) → get.php → redirect to the CDN. The CDN response is opened here, so a refusal
// surfaces before the task starts; later Opens (resume) reuse the CDN URL with Range.
// pageClient follows redirects; dlClient must not (CheckRedirect = ErrUseLastResponse).
func Resolve(ctx context.Context, pageClient, dlClient *http.Client, base, md5 string) (*model.Download, error) {
	md5 = strings.ToLower(md5)
	b, _, err := httpx.Get(ctx, pageClient, base+"/ads.php?md5="+md5, map[string]string{"User-Agent": httpx.BrowserUA})
	if err != nil {
		return nil, err
	}
	ads, err := ParseAds(b, base)
	if err != nil {
		return nil, model.Errorf(model.CodeNotFound, "LibGen 上没有这个文件").Wrap(err)
	}
	hdr := map[string]string{"User-Agent": httpx.BrowserUA}
	target := ads.GetURL
	// get.php answers with a redirect to the CDN; follow at most 3 hops by hand so the final URL is kept.
	for hop := 0; hop < 3; hop++ {
		body, total, resp, err := httpx.OpenRange(ctx, dlClient, target, hdr, 0)
		if resp != nil && resp.StatusCode >= 300 && resp.StatusCode < 400 {
			loc, lerr := resp.Request.URL.Parse(resp.Header.Get("Location"))
			if lerr != nil {
				return nil, lerr
			}
			target = loc.String()
			continue
		}
		if err != nil {
			return nil, err
		}
		if ct := resp.Header.Get("Content-Type"); strings.Contains(ct, "text/html") {
			snip, _ := httpx.ReadAll(io.LimitReader(body, 64<<10), 64<<10)
			body.Close()
			return nil, fmt.Errorf("libgen returned a page instead of the file: %s", httpx.Snippet(snip))
		}
		fn := filename(resp, target, md5)
		return OpenedDownload(fn, body, total, func(ctx context.Context, offset int64) (io.ReadCloser, int64, error) {
			rc, t, _, err := httpx.OpenRange(ctx, dlClient, target, hdr, offset)
			return rc, t, err
		}), nil
	}
	return nil, fmt.Errorf("too many redirects from get.php")
}

// OpenedDownload wraps a response that is already open: the first Open(0) returns it, later Opens
// call reopen (resume with Range).
func OpenedDownload(fn string, first io.ReadCloser, total int64, reopen func(ctx context.Context, offset int64) (io.ReadCloser, int64, error)) *model.Download {
	ch := make(chan io.ReadCloser, 1)
	ch <- first
	return &model.Download{
		Filename: fn,
		Format:   strings.TrimPrefix(strings.ToLower(path.Ext(fn)), "."),
		Size:     total,
		Open: func(ctx context.Context, offset int64) (io.ReadCloser, int64, error) {
			select {
			case rc := <-ch:
				if offset == 0 {
					return rc, total, nil
				}
				rc.Close()
			default:
			}
			return reopen(ctx, offset)
		},
	}
}

func filename(resp *http.Response, rawURL, md5 string) string {
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		if _, p, err := mime.ParseMediaType(cd); err == nil && p["filename"] != "" {
			return path.Base(p["filename"])
		}
	}
	if u, err := url.Parse(rawURL); err == nil {
		if b := path.Base(u.Path); strings.Contains(b, ".") && !strings.HasSuffix(b, ".php") {
			return b
		}
	}
	return md5
}

var (
	_ model.Source         = (*Source)(nil)
	_ model.EbookFetcher   = (*Source)(nil)
	_ model.StatusReporter = (*Source)(nil)
	_ model.Configurable   = (*Source)(nil)
	_ model.Actioner       = (*Source)(nil)
)
