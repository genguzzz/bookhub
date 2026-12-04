// Package annas is the Anna's Archive source (search across Z-Library, LibGen, DuXiu, IA … by MD5).
//
//	search  GET {mirror}/search?q=…&ext=…&lang=…&sort=…&page=N → HTML result list (MD5 links)
//	detail  GET {mirror}/md5/{md5}
//	fetch   one of two strategies, chosen in the settings (never an automatic fallback):
//	        "fast"   members API {mirror}/dyn/api/fast_download.json?md5=&key=ANNAS_ARCHIVE_KEY
//	        "libgen" the MD5 through the LibGen source's mirror (libgen.Resolve)
//
// The mirrors answer behind DDoS-Guard (302 to ?check=1, then a 403 JS challenge). Page requests go
// through the Chrome-fingerprinted client and the challenge solver (transport.go). Item and variant ids
// are the file MD5.
package annas

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"

	"bookhub/internal/config"
	"bookhub/internal/model"
	"bookhub/internal/sources/cookiestore"
	"bookhub/internal/sources/httpx"
	"bookhub/internal/sources/libgen"
	"bookhub/internal/sources/solver"
	"bookhub/internal/sources/srcutil"
)

const (
	ID   = "annas"
	name = "Anna's Archive"
)

var defaultMirrors = []string{"https://annas-archive.gl", "https://annas-archive.pk", "https://annas-archive.gd"}

// LibGen mirror used by the "libgen" strategy: the libgen source's current mirror setting.
var libgenMirrors = []string{"https://libgen.li", "https://libgen.vg", "https://libgen.la", "https://libgen.bz"}

type Deps struct {
	Config   *config.Config
	Store    model.SourceStore
	Dir      string // data/sources/annas: cookies.json + browser.json ("" = in memory)
	OnStatus func(model.SourceStatus)
	Log      *slog.Logger
	Solver   solver.Solver // nil = none configured (a DDoS-Guard challenge then reports needs_setup)
}

type Source struct {
	d        Deps
	settings *srcutil.Settings
	mirrors  *srcutil.Mirrors
	lgMirror *srcutil.Mirrors
	jar      *cookiestore.Jar
	dl       *http.Client

	mu       sync.Mutex
	br       *httpx.Browser
	state    string // "" or the challenge state (needs_setup / needs_verification) of the last request
	stateMsg string

	solveMu  sync.Mutex
	solvedAt time.Time
}

func New(d Deps) (*Source, error) {
	st := srcutil.LoadSettings(context.Background(), d.Store, ID)
	jarPath := ""
	if d.Dir != "" {
		jarPath = filepath.Join(d.Dir, "cookies.json")
	}
	jar, err := cookiestore.Open(jarPath)
	if err != nil {
		return nil, fmt.Errorf("annas cookies: %w", err)
	}
	dl := httpx.Plain(d.Config, ID, 0)
	dl.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	lgSettings := srcutil.LoadSettings(context.Background(), d.Store, libgen.ID)
	return &Source{d: d, settings: st, jar: jar, dl: dl,
		mirrors:  srcutil.NewMirrors(d.Config.AnnasMirrors, defaultMirrors, st),
		lgMirror: srcutil.NewMirrors(d.Config.LibgenMirrors, libgenMirrors, lgSettings)}, nil
}

func (s *Source) Info() model.SourceInfo {
	hosts := []string{}
	for _, m := range s.mirrors.List() {
		hosts = append(hosts, strings.TrimPrefix(m, "https://"))
	}
	return model.SourceInfo{
		ID: ID, Name: name, Kind: model.KindEbook, Version: "1", Hosts: hosts,
		Caps: model.SourceCaps{Search: true, Download: true},
		Filters: []model.SourceFilter{
			{Key: "ext", Label: "格式", Type: "multi", Options: []model.Option{{Value: "epub", Label: "EPUB"}, {Value: "pdf", Label: "PDF"},
				{Value: "mobi", Label: "MOBI"}, {Value: "azw3", Label: "AZW3"}, {Value: "fb2", Label: "FB2"}, {Value: "cbz", Label: "CBZ"}, {Value: "cbr", Label: "CBR"}}},
			{Key: "lang", Label: "语言", Type: "multi", Options: []model.Option{{Value: "zh", Label: "中文"}, {Value: "en", Label: "英文"}, {Value: "ja", Label: "日文"}}},
			{Key: "sort", Label: "排序", Type: "select", Options: []model.Option{{Value: "", Label: "最相关"}, {Value: "newest", Label: "最新出版"},
				{Value: "oldest", Label: "最早出版"}, {Value: "largest", Label: "文件最大"}, {Value: "smallest", Label: "文件最小"}}},
		},
	}
}

// strategy is the configured download strategy.
func (s *Source) strategy() string {
	if v := s.settings.Get("download"); v == "fast" || v == "libgen" {
		return v
	}
	if s.d.Config.AnnasArchiveKey != "" {
		return "fast"
	}
	return "libgen"
}

func (s *Source) Status(ctx context.Context) model.SourceStatus {
	details := s.mirrors.Details()
	key := "未设置"
	if k := s.d.Config.AnnasArchiveKey; k != "" {
		key = fmt.Sprintf("已设置（%d 位）", len(k))
	}
	details = append(details, model.LabelValue{Label: "会员密钥", Value: key})
	strat := "经 LibGen（" + strings.TrimPrefix(s.lgMirror.Current(), "https://") + "）"
	if s.strategy() == "fast" {
		strat = "会员快速下载"
	}
	details = append(details, model.LabelValue{Label: "下载方式", Value: strat})
	verif := "未配置（FLARESOLVERR_URL）"
	if s.d.Solver != nil {
		verif = s.d.Solver.Name()
	}
	details = append(details, model.LabelValue{Label: "DDoS-Guard 验证", Value: verif})
	s.mu.Lock()
	state, msg := s.state, s.stateMsg
	s.mu.Unlock()
	var st model.SourceStatus
	switch {
	case state == model.SourceNeedsSetup:
		st = srcutil.Status(state, msg, details, srcutil.ActCheck)
	case state != "":
		st = srcutil.Status(state, msg, details, srcutil.ActVerify, srcutil.ActCheck)
	case s.strategy() == "fast" && s.d.Config.AnnasArchiveKey == "":
		st = srcutil.Status(model.SourceNeedsSetup, "下载方式为会员快速下载，但未设置 ANNAS_ARCHIVE_KEY", details, srcutil.ActCheck)
	default:
		st = srcutil.Status(model.SourceOK, "", details, srcutil.ActCheck)
	}
	st.CheckedAt = s.mirrors.CheckedAt()
	return st
}

func (s *Source) Settings() []model.SourceSetting {
	cur := s.strategy()
	return []model.SourceSetting{
		s.mirrors.Setting(),
		{Key: "download", Label: "下载方式", Type: "select", Value: &cur,
			Options: []model.Option{{Value: "libgen", Label: "经 LibGen 下载"}, {Value: "fast", Label: "会员快速下载（需要 ANNAS_ARCHIVE_KEY）"}},
			Help:    "LibGen 方式使用 LibGen 来源当前的镜像"},
	}
}

func (s *Source) ApplySettings(values map[string]*string) error {
	for k, v := range values {
		switch k {
		case "mirror":
		case "download":
			if v != nil && *v != "fast" && *v != "libgen" {
				return model.Errorf(model.CodeBadRequest, "下载方式只能是 fast 或 libgen")
			}
		default:
			return model.Errorf(model.CodeBadRequest, "不能修改设置：%s", k)
		}
	}
	if err := s.settings.Apply(context.Background(), values); err != nil {
		return err
	}
	if s.d.OnStatus != nil {
		s.d.OnStatus(s.Status(context.Background()))
	}
	return nil
}

func (s *Source) RunAction(ctx context.Context, action string) (model.SourceStatus, error) {
	if action == "verify" {
		if err := s.verify(ctx); err != nil {
			return model.SourceStatus{}, s.fail("verify", err)
		}
		return s.Status(ctx), nil
	}
	if action != "check" {
		return model.SourceStatus{}, srcutil.UnknownAction(action)
	}
	err := s.mirrors.Check(ctx, func(ctx context.Context, base string) error {
		b, err := s.get(ctx, base+"/search?q=test")
		if err != nil {
			return err
		}
		if !strings.Contains(string(b), "/md5/") {
			return fmt.Errorf("no search results (%s)", httpx.Snippet(b))
		}
		return nil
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
	s.d.Log.Warn("annas failed", "op", op, "mirror", s.mirrors.Current(), "code", ue.Code, "err", err)
	return ue
}

func isParked(b []byte) bool {
	return strings.Contains(string(b[:min(len(b), 4096)]), "This domain is parked")
}

// ---------- search ----------

func (s *Source) Search(ctx context.Context, q model.Query) (*model.SourcePage, error) {
	if strings.TrimSpace(q.Q) == "" {
		return nil, model.Errorf(model.CodeBadRequest, "请输入关键词")
	}
	base := s.mirrors.Current()
	v := url.Values{"q": {strings.TrimSpace(q.Q)}}
	for _, k := range []string{"ext", "lang"} {
		for _, x := range q.Filters[k] {
			v.Add(k, x)
		}
	}
	if x := q.Filters["sort"]; len(x) > 0 && x[0] != "" {
		v.Set("sort", x[0])
	}
	page := max(q.Page, 1)
	if page > 1 {
		v.Set("page", strconv.Itoa(page))
	}
	b, err := s.get(ctx, base+"/search?"+v.Encode())
	if err != nil {
		return nil, s.fail("search", err)
	}
	items, hasMore, err := ParseSearch(b, page)
	if err != nil {
		return nil, s.fail("search parse", err)
	}
	for i := range items {
		items[i].URL = srcutil.Str(base + "/md5/" + items[i].ID)
	}
	return &model.SourcePage{Items: items, Page: page, HasMore: hasMore}, nil
}

var (
	md5HrefRE = regexp.MustCompile(`^/md5/([0-9a-f]{32})$`)
	isMD5RE   = regexp.MustCompile(`^[0-9a-f]{32}$`)
	langRE    = regexp.MustCompile(`\[([a-zA-Z-]+)\]`)
	yearRE    = regexp.MustCompile(`^(1[5-9]\d\d|20\d\d)$`)
)

// info is the "English [en] · EPUB · 0.5MB · 2011 · 📕 Book (fiction) · 🚀/lgli/zlib" line.
type info struct {
	Lang, Format string
	Size         int64
	Year         *int
	Kind         string
}

func parseInfo(s string) info {
	var in info
	for i, part := range strings.Split(s, "·") {
		p := strings.TrimSpace(part)
		switch {
		case p == "":
		case i == 0 && langRE.MatchString(p):
			in.Lang = langRE.FindStringSubmatch(p)[1]
		case in.Format == "" && len(p) <= 5 && strings.ToUpper(p) == p && !yearRE.MatchString(p):
			in.Format = strings.ToLower(p)
		case srcutil.ParseSize(p) > 0 && in.Size == 0:
			in.Size = srcutil.ParseSize(p)
		case yearRE.MatchString(p) && in.Year == nil:
			in.Year = srcutil.Int(p)
		case strings.Contains(p, "Book") || strings.Contains(p, "Comic") || strings.Contains(p, "Magazine"):
			in.Kind = strings.TrimSpace(strings.TrimLeft(p, "📕📗📘📙📰💬🤨❓"))
		}
	}
	return in
}

// ParseSearch parses a search result page. Each result is a block with a cover link and a title link
// (class js-vim-focus) to /md5/{md5}.
func ParseSearch(b []byte, page int) ([]model.SourceItem, bool, error) {
	doc, err := srcutil.Parse(b)
	if err != nil {
		return nil, false, err
	}
	items := []model.SourceItem{}
	seen := map[string]bool{}
	for _, a := range srcutil.FindAll(doc, func(n *html.Node) bool { return n.Data == "a" && srcutil.HasClass(n, "js-vim-focus") }) {
		m := md5HrefRE.FindStringSubmatch(srcutil.Attr(a, "href"))
		if m == nil || seen[m[1]] {
			continue
		}
		seen[m[1]] = true
		block := a.Parent.Parent // <div class="max-w-full …"> holds title, author, publisher and info line
		it := itemFromBlock(m[1], srcutil.Text(a), block)
		// cover: the sibling cover link of the result row
		if row := block.Parent; row != nil {
			if img := srcutil.Find(row, srcutil.Tag("img")); img != nil {
				if src := srcutil.Attr(img, "src"); strings.HasPrefix(src, "https://") {
					it.CoverURL = &src
				}
			}
		}
		items = append(items, it)
	}
	next := fmt.Sprintf("page=%d", page+1)
	hasMore := len(items) > 0 && strings.Contains(string(b), next)
	return items, hasMore, nil
}

func itemFromBlock(md5, title string, block *html.Node) model.SourceItem {
	it := model.SourceItem{ID: md5, Kind: model.KindEbook, Title: title, Authors: []string{}, Formats: []string{}, Tags: []string{}, MD5: md5}
	for _, l := range srcutil.FindAll(block, srcutil.Tag("a")) {
		icon := srcutil.Find(l, srcutil.Tag("span"))
		if icon == nil {
			continue
		}
		cls := srcutil.Attr(icon, "class")
		txt := srcutil.Text(l)
		switch {
		case strings.Contains(cls, "mdi--user-edit"):
			for _, p := range strings.FieldsFunc(txt, func(r rune) bool { return r == ';' || r == '；' }) {
				if p = strings.TrimSpace(p); p != "" {
					it.Authors = append(it.Authors, p)
				}
			}
		case strings.Contains(cls, "mdi--company"):
			// "Publisher, 2011" or just "2011"
			pub := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(yearSuffix.ReplaceAllString(txt, "")), ","))
			it.Publisher = srcutil.Str(pub)
		}
	}
	for _, d := range srcutil.FindAll(block, srcutil.Tag("div")) {
		t := srcutil.Text(d)
		if strings.Count(t, "·") >= 2 && langRE.MatchString(t) && srcutil.Find(d, srcutil.Tag("div")) == nil {
			in := parseInfo(t)
			if in.Format != "" {
				it.Formats = []string{in.Format}
			}
			it.Size = srcutil.I64(in.Size)
			it.Year = in.Year
			it.Language = srcutil.Str(in.Lang)
			if in.Kind != "" {
				it.Tags = []string{in.Kind}
			}
			break
		}
	}
	return it
}

var yearSuffix = regexp.MustCompile(`,?\s*\d{4}\s*$`)

// ---------- detail ----------

// ParseMD5 parses /md5/{md5}.
func ParseMD5(b []byte, md5 string) (*model.SourceDetail, error) {
	doc, err := srcutil.Parse(b)
	if err != nil {
		return nil, err
	}
	titleDiv := srcutil.Find(doc, func(n *html.Node) bool {
		return n.Data == "div" && srcutil.HasClass(n, "text-2xl") && srcutil.HasClass(n, "font-semibold")
	})
	if titleDiv == nil {
		return nil, model.Errorf(model.CodeNotFound, "Anna's Archive 上没有这个文件")
	}
	title := srcutil.Text(titleDiv)
	title = strings.TrimSpace(strings.TrimSuffix(title, "🔍"))
	it := itemFromBlock(md5, title, titleDiv.Parent)
	if img := srcutil.Find(doc, func(n *html.Node) bool {
		return n.Data == "img" && strings.HasPrefix(srcutil.Attr(n, "src"), "https://") && srcutil.HasClass(n, "object-cover")
	}); img != nil {
		src := srcutil.Attr(img, "src")
		it.CoverURL = &src
	}
	extra := []model.LabelValue{{Label: "MD5", Value: md5}}
	format := ""
	if len(it.Formats) > 0 {
		format = it.Formats[0]
	}
	var size int64
	if it.Size != nil {
		size = *it.Size
	}
	lang := ""
	if it.Language != nil {
		lang = *it.Language
	}
	return &model.SourceDetail{SourceItem: it, Chapters: []model.Chapter{}, Extra: extra,
		Variants: []model.Variant{{ID: md5, Format: format, Size: it.Size, Language: it.Language, Label: srcutil.VariantLabel(format, size, lang)}}}, nil
}

func (s *Source) Detail(ctx context.Context, itemID string) (*model.SourceDetail, error) {
	if !isMD5RE.MatchString(itemID) {
		return nil, srcutil.BadID()
	}
	base := s.mirrors.Current()
	b, err := s.get(ctx, base+"/md5/"+itemID)
	if err != nil {
		return nil, s.fail("detail", err)
	}
	d, err := ParseMD5(b, itemID)
	if err != nil {
		return nil, s.fail("detail parse", err)
	}
	d.SourceID = ID
	d.URL = srcutil.Str(base + "/md5/" + itemID)
	return d, nil
}

// ---------- fetch ----------

func (s *Source) Fetch(ctx context.Context, itemID, variantID string) (*model.Download, error) {
	if !isMD5RE.MatchString(itemID) {
		return nil, srcutil.BadID()
	}
	switch s.strategy() {
	case "fast":
		return s.fetchFast(ctx, itemID)
	default:
		d, err := libgen.Resolve(ctx, httpx.Plain(s.d.Config, libgen.ID, 30*time.Second), s.dl, s.lgMirror.Current(), itemID)
		if err != nil {
			return nil, s.fail("fetch via libgen", err)
		}
		s.d.Log.Info("annas download resolved", "md5", itemID, "via", "libgen", "file", d.Filename)
		return d, nil
	}
}

type fastResponse struct {
	DownloadURL *string `json:"download_url"`
	Error       string  `json:"error"`
	AccountFast *struct {
		DownloadsLeft int `json:"downloads_left"`
	} `json:"account_fast_download_info"`
}

func (s *Source) fetchFast(ctx context.Context, md5 string) (*model.Download, error) {
	key := s.d.Config.AnnasArchiveKey
	if key == "" {
		return nil, model.Errorf(model.CodeUnavailable, "未设置 Anna's Archive 会员密钥（ANNAS_ARCHIVE_KEY）").WithAction(model.ActionSettings, "打开设置")
	}
	base := s.mirrors.Current()
	v := url.Values{"md5": {md5}, "key": {key}}
	p, err := s.fetch(ctx, base+"/dyn/api/fast_download.json?"+v.Encode(), httpx.XHR)
	if err != nil {
		return nil, s.fail("fast_download", err)
	}
	var fr fastResponse
	if err := json.Unmarshal(p.body, &fr); err != nil {
		return nil, s.fail("fast_download", fmt.Errorf("HTTP %d: %s", p.status, httpx.Snippet(p.body)))
	}
	if fr.DownloadURL == nil || *fr.DownloadURL == "" {
		msg := fr.Error
		code := model.CodeSourceError
		if strings.Contains(strings.ToLower(msg), "no downloads left") {
			code = model.CodeSourceLimit
		}
		return nil, s.fail("fast_download", model.Errorf(code, "Anna's Archive 未能提供下载：%s", msg))
	}
	target := *fr.DownloadURL
	hdr := map[string]string{"User-Agent": httpx.BrowserUA}
	rc, total, r, err := httpx.OpenRange(ctx, httpx.Plain(s.d.Config, ID, 0), target, hdr, 0)
	if err != nil {
		return nil, s.fail("fast download", err)
	}
	fn := md5
	if u, err := url.Parse(target); err == nil {
		if p := u.Path; strings.Contains(p, ".") {
			fn = p[strings.LastIndex(p, "/")+1:]
		}
	}
	if cd := r.Header.Get("Content-Disposition"); cd != "" {
		if i := strings.Index(cd, "filename="); i >= 0 {
			fn = strings.Trim(cd[i+9:], `"; `)
		}
	}
	s.d.Log.Info("annas download resolved", "md5", md5, "via", "fast")
	cl := httpx.Plain(s.d.Config, ID, 0)
	return libgen.OpenedDownload(fn, rc, total, func(ctx context.Context, offset int64) (io.ReadCloser, int64, error) {
		rc, t, _, err := httpx.OpenRange(ctx, cl, target, hdr, offset)
		return rc, t, err
	}), nil
}

var (
	_ model.Source         = (*Source)(nil)
	_ model.EbookFetcher   = (*Source)(nil)
	_ model.StatusReporter = (*Source)(nil)
	_ model.Configurable   = (*Source)(nil)
	_ model.Actioner       = (*Source)(nil)
)
