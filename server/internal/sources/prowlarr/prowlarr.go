// Package prowlarr is the magnet source: it searches books and comics through a Prowlarr instance (every enabled
// torrent indexer with book categories, queried one by one and merged) and hands the picked torrent to the download
// task, which runs it on the configured qBittorrent (docs/SOURCES.md "prowlarr").
//
// One backend serves two registry entries, prowlarr (ebook) and prowlarr-comic (comic): a search asks the indexers
// once for all book categories and each entry shows its kind's share of the merged results.
package prowlarr

import (
	"context"
	"crypto/sha1"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"bookhub/internal/config"
	"bookhub/internal/formats"
	"bookhub/internal/model"
	"bookhub/internal/openlist"
	"bookhub/internal/qbit"
	"bookhub/internal/sources/httpx"
	"bookhub/internal/sources/srcutil"
)

const (
	ID      = "prowlarr"
	ComicID = "prowlarr-comic"
	name    = "Prowlarr"
	// Book categories of the newznab/torznab table: 7000 Books, 7020 EBook, 7030 Comics.
	catBooks, catEbook, catComics = 7000, 7020, 7030
	pageSize                      = 25
	perIndexer                    = 100 // results asked from each indexer
)

type Deps struct {
	Config *config.Config
	Store  model.SourceStore
	Log    *slog.Logger
}

// Backend is shared by the two registry entries.
type Backend struct {
	d      Deps
	client *http.Client // API calls
	raw    *http.Client // torrent links: no redirect following (a magnet comes back as a Location header)

	indexers *srcutil.Memo[[]indexer]
	searches *srcutil.Memo[[]record]
	torrents *srcutil.Memo[*resolved]

	mu      sync.Mutex
	seen    map[string]seenRecord // item id → record from a recent search
	check   []model.LabelValue
	checked *time.Time
	checkOK bool
}

type seenRecord struct {
	r  record
	at time.Time
}

var (
	backendsMu sync.Mutex
	backends   = map[*config.Config]*Backend{}
)

// ForConfig returns the backend of this configuration (one per server: both registry entries share it).
func ForConfig(d Deps) *Backend {
	backendsMu.Lock()
	defer backendsMu.Unlock()
	if b, ok := backends[d.Config]; ok {
		return b
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	raw := httpx.Plain(d.Config, ID, 60*time.Second)
	raw.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	b := &Backend{d: d, client: httpx.Plain(d.Config, ID, 60*time.Second), raw: raw,
		indexers: srcutil.NewMemo[[]indexer](time.Hour, 1),
		searches: srcutil.NewMemo[[]record](10*time.Minute, 50),
		torrents: srcutil.NewMemo[*resolved](time.Hour, 50),
		seen:     map[string]seenRecord{}}
	backends[d.Config] = b
	return b
}

// Source returns the registry entry for one kind.
func (b *Backend) Source(kind model.Kind) *Source { return &Source{b: b, kind: kind} }

// Source is one registry entry (ebook or comic).
type Source struct {
	b    *Backend
	kind model.Kind
}

func (s *Source) id() string {
	if s.kind == model.KindComic {
		return ComicID
	}
	return ID
}

func (s *Source) Info() model.SourceInfo {
	n := "磁力（电子书）"
	if s.kind == model.KindComic {
		n = "磁力（漫画）"
	}
	hosts := []string{}
	if u, err := url.Parse(s.b.d.Config.ProwlarrURL); err == nil && u.Host != "" {
		hosts = append(hosts, u.Host)
	}
	return model.SourceInfo{ID: s.id(), Name: n, Kind: s.kind, Version: "1", Hosts: hosts,
		Caps: model.SourceCaps{Search: true, Download: true}, Filters: []model.SourceFilter{}}
}

// ---------- configuration ----------

var apiKeyXML = regexp.MustCompile(`<ApiKey>\s*([^<\s]+)\s*</ApiKey>`)

// apiKey reads the key at use time: BOOKHUB_PROWLARR_API_KEY, or the key file (bare key, KEY=VALUE line, or
// Prowlarr's own config.xml).
func (b *Backend) apiKey() (string, error) {
	c := b.d.Config
	if c.ProwlarrAPIKeyFile == "" {
		if c.ProwlarrAPIKey == "" {
			return "", errors.New("BOOKHUB_PROWLARR_API_KEY is not set")
		}
		return c.ProwlarrAPIKey, nil
	}
	raw, err := os.ReadFile(c.ProwlarrAPIKeyFile)
	if err != nil {
		return "", fmt.Errorf("BOOKHUB_PROWLARR_API_KEY_FILE: %w", err)
	}
	if m := apiKeyXML.FindSubmatch(raw); m != nil {
		return string(m[1]), nil
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "export "))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if _, v, ok := strings.Cut(line, "="); ok {
			return strings.Trim(strings.TrimSpace(v), `"'`), nil
		}
		return line, nil
	}
	return "", errors.New("BOOKHUB_PROWLARR_API_KEY_FILE holds no key")
}

func (b *Backend) searchReady() bool {
	c := b.d.Config
	return c.ProwlarrURL != "" && (c.ProwlarrAPIKey != "" || c.ProwlarrAPIKeyFile != "")
}

func errNotSetup() error {
	return model.Errorf(model.CodeSourceError, "未配置 Prowlarr（BOOKHUB_PROWLARR_URL 和 API key）").WithAction(model.ActionSettings, "打开设置")
}

// ---------- status ----------

func (s *Source) Status(ctx context.Context) model.SourceStatus {
	b := s.b
	c := b.d.Config
	if !b.searchReady() {
		return srcutil.Status(model.SourceNeedsSetup, "未配置 Prowlarr（BOOKHUB_PROWLARR_URL 和 API key）", nil)
	}
	keep := "删除种子和文件"
	if c.QBKeep {
		keep = "保留种子和文件"
	}
	details := []model.LabelValue{{Label: "Prowlarr", Value: c.ProwlarrURL}}
	state, msg := model.SourceOK, ""
	if miss := c.TorrentMissing(); miss != "" {
		state, msg = model.SourceNeedsSetup, "可以搜索；下载需要配置 "+miss
	} else {
		details = append(details,
			model.LabelValue{Label: "下载器", Value: "qBittorrent " + c.QBURL},
			model.LabelValue{Label: "保存目录", Value: c.QBSavePath},
			model.LabelValue{Label: "取回路径", Value: "OpenList " + c.QBOpenListPath},
			model.LabelValue{Label: "入库后", Value: keep})
	}
	b.mu.Lock()
	details = append(details, b.check...)
	checked, ok := b.checked, b.checkOK
	b.mu.Unlock()
	if checked != nil && !ok && state == model.SourceOK {
		state, msg = model.SourceError, "检测未通过，见下方结果"
	}
	st := srcutil.Status(state, msg, details, srcutil.ActCheck)
	st.CheckedAt = checked
	return st
}

// RunAction "check": Prowlarr's book indexers, qBittorrent login and the OpenList folder, each as a status row.
func (s *Source) RunAction(ctx context.Context, action string) (model.SourceStatus, error) {
	if action != "check" {
		return model.SourceStatus{}, srcutil.UnknownAction(action)
	}
	b := s.b
	c := b.d.Config
	var rows []model.LabelValue
	ok := true
	if b.searchReady() {
		b.indexers.Forget("")
		if ix, err := b.listIndexers(ctx); err != nil {
			ok = false
			rows = append(rows, model.LabelValue{Label: "书籍索引器", Value: "未能读取：" + model.AsUserError(err).Message})
		} else {
			names := make([]string, len(ix))
			for i, x := range ix {
				names[i] = cleanIndexer(x.Name)
			}
			rows = append(rows, model.LabelValue{Label: "书籍索引器", Value: fmt.Sprintf("%d 个：%s", len(ix), strings.Join(names, "、"))})
		}
	}
	if c.TorrentMissing() == "" {
		qb := qbit.New(qbit.Options{URL: c.QBURL, User: c.QBUser, Password: c.QBPassword, Proxy: c.ProxyFunc("qbittorrent")})
		if v, err := qb.Version(ctx); err != nil {
			ok = false
			b.d.Log.Warn("check: qbittorrent", "err", err)
			rows = append(rows, model.LabelValue{Label: "qBittorrent", Value: "未能连接：" + shortErr(err)})
		} else {
			rows = append(rows, model.LabelValue{Label: "qBittorrent", Value: "已连接 " + v})
		}
		ol := openlist.New(openlist.Options{URL: c.QBOpenListURL, Token: c.QBOpenListToken, TokenFile: c.QBOpenListTokenFile, Proxy: c.ProxyFunc("openlist")})
		if _, err := ol.Get(ctx, c.QBOpenListPath); err != nil && !openlist.IsNotFound(err) {
			ok = false
			b.d.Log.Warn("check: openlist", "err", err)
			rows = append(rows, model.LabelValue{Label: "OpenList", Value: "未能读取保存目录：" + shortErr(err)})
		} else if err != nil {
			rows = append(rows, model.LabelValue{Label: "OpenList", Value: "保存目录还不存在（第一次下载时创建）"})
		} else {
			rows = append(rows, model.LabelValue{Label: "OpenList", Value: "保存目录可读取"})
		}
	}
	now := time.Now().UTC()
	b.mu.Lock()
	b.check, b.checked, b.checkOK = rows, &now, ok
	b.mu.Unlock()
	return s.Status(ctx), nil
}

func shortErr(err error) string {
	s := err.Error()
	if len(s) > 120 {
		s = s[:120]
	}
	return s
}

// ---------- Prowlarr API ----------

type indexer struct {
	ID   int
	Name string
}

type apiIndexer struct {
	ID           int    `json:"id"`
	Name         string `json:"name"`
	Enable       bool   `json:"enable"`
	Protocol     string `json:"protocol"`
	Capabilities struct {
		Categories []apiCategory `json:"categories"`
	} `json:"capabilities"`
}

type apiCategory struct {
	ID            int           `json:"id"`
	Name          string        `json:"name"`
	SubCategories []apiCategory `json:"subCategories"`
}

func hasBookCategory(cs []apiCategory) bool {
	for _, c := range cs {
		if c.ID >= catBooks && c.ID < catBooks+1000 || hasBookCategory(c.SubCategories) {
			return true
		}
	}
	return false
}

func (b *Backend) get(ctx context.Context, p string, q url.Values, out any) error {
	key, err := b.apiKey()
	if err != nil {
		b.d.Log.Error("prowlarr api key", "err", err)
		return model.Errorf(model.CodeSourceError, "未能读取 Prowlarr API key").WithAction(model.ActionSettings, "打开设置").Wrap(err)
	}
	u := b.d.Config.ProwlarrURL + p
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	body, _, err := httpx.Get(ctx, b.client, u, map[string]string{"X-Api-Key": key, "Accept": "application/json"})
	if err != nil {
		var se *httpx.StatusError
		if errors.As(err, &se) && se.Status == http.StatusUnauthorized {
			return model.Errorf(model.CodeSourceError, "Prowlarr 拒绝了 API key").WithAction(model.ActionSettings, "打开设置").Wrap(err)
		}
		return httpx.NetError(name, err)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return model.Errorf(model.CodeSourceError, "Prowlarr 返回了无法解析的内容").Wrap(fmt.Errorf("%s: %w (%s)", p, err, httpx.Snippet(body)))
	}
	return nil
}

// listIndexers returns the enabled torrent indexers that have book categories (cached 1 h).
func (b *Backend) listIndexers(ctx context.Context) ([]indexer, error) {
	return b.indexers.Do("all", func() ([]indexer, error) {
		var all []apiIndexer
		if err := b.get(ctx, "/api/v1/indexer", nil, &all); err != nil {
			return nil, err
		}
		var out []indexer
		for _, x := range all {
			if x.Enable && x.Protocol == "torrent" && hasBookCategory(x.Capabilities.Categories) {
				out = append(out, indexer{ID: x.ID, Name: x.Name})
			}
		}
		return out, nil
	})
}

// apiResult is one entry of /api/v1/search.
type apiResult struct {
	GUID        string        `json:"guid"`
	Title       string        `json:"title"`
	Size        int64         `json:"size"`
	Files       *int          `json:"files"`
	Seeders     *int          `json:"seeders"`
	Leechers    *int          `json:"leechers"`
	IndexerID   int           `json:"indexerId"`
	Indexer     string        `json:"indexer"`
	PublishDate *time.Time    `json:"publishDate"`
	InfoURL     string        `json:"infoUrl"`
	DownloadURL string        `json:"downloadUrl"`
	MagnetURL   string        `json:"magnetUrl"`
	InfoHash    string        `json:"infoHash"`
	Categories  []apiCategory `json:"categories"`
	Protocol    string        `json:"protocol"`
}

// record is what 书库 keeps of a result (in memory after a search; in the store once its detail was opened, so a
// download task can be retried after a restart). Link is the Prowlarr download path without host and API key.
type record struct {
	ID         string     `json:"id"`
	Kind       model.Kind `json:"kind"`
	Title      string     `json:"title"`
	Size       int64      `json:"size"`
	Files      *int       `json:"files,omitempty"`
	Seeders    int        `json:"seeders"`
	Leechers   int        `json:"leechers"`
	Indexer    string     `json:"indexer"`
	Published  *time.Time `json:"published,omitempty"`
	InfoURL    string     `json:"infoUrl,omitempty"`
	Hash       string     `json:"hash,omitempty"`
	Magnet     string     `json:"magnet,omitempty"`
	Link       string     `json:"link,omitempty"`
	Categories []int      `json:"categories,omitempty"`
	score      float64
}

// search asks every book indexer for the query (all book categories, in parallel) and merges the answers.
func (b *Backend) search(ctx context.Context, q string) ([]record, error) {
	key := strings.ToLower(strings.Join(strings.Fields(q), " "))
	return b.searches.Do(key, func() ([]record, error) {
		ix, err := b.listIndexers(ctx)
		if err != nil {
			return nil, err
		}
		if len(ix) == 0 {
			return nil, model.Errorf(model.CodeSourceError, "Prowlarr 里没有启用的书籍索引器（分类 7000 Books）").WithAction(model.ActionSettings, "打开设置")
		}
		type answer struct {
			ix  indexer
			res []apiResult
			err error
		}
		ch := make(chan answer, len(ix))
		sctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		for _, x := range ix {
			go func(x indexer) {
				v := url.Values{"query": {q}, "type": {"search"}, "limit": {strconv.Itoa(perIndexer)}, "indexerIds": {strconv.Itoa(x.ID)},
					"categories": {strconv.Itoa(catBooks), strconv.Itoa(catEbook), strconv.Itoa(catComics)}}
				var res []apiResult
				err := b.get(sctx, "/api/v1/search", v, &res)
				ch <- answer{x, res, err}
			}(x)
		}
		var all []apiResult
		var failed []string
		var lastErr error
		for range ix {
			a := <-ch
			if a.err != nil {
				failed = append(failed, a.ix.Name)
				lastErr = a.err
				b.d.Log.Warn("indexer search failed", "indexer", a.ix.Name, "err", a.err)
				continue
			}
			all = append(all, a.res...)
		}
		if len(failed) == len(ix) {
			return nil, lastErr
		}
		return b.merge(q, all), nil
	})
}

// merge turns raw results into records: unrelated answers dropped (some indexers answer a query they cannot
// handle with their category's top list), audiobooks dropped, duplicates by info-hash merged, ranked best first.
func (b *Backend) merge(q string, res []apiResult) []record {
	byID := map[string]int{}
	var out []record
	for _, r := range res {
		if r.Protocol != "" && r.Protocol != "torrent" {
			continue
		}
		title := strings.TrimSpace(html.UnescapeString(r.Title))
		rel := relevance(q, title)
		if title == "" || rel < 0.5 || audioRE.MatchString(title) {
			continue
		}
		rec := record{Title: title, Size: r.Size, Files: r.Files, Indexer: cleanIndexer(r.Indexer), Published: r.PublishDate, InfoURL: r.InfoURL}
		if r.Seeders != nil {
			rec.Seeders = *r.Seeders
		}
		if r.Leechers != nil {
			rec.Leechers = *r.Leechers
		}
		for _, c := range r.Categories {
			rec.Categories = append(rec.Categories, c.ID)
		}
		if strings.HasPrefix(r.GUID, "magnet:") {
			rec.Magnet = r.GUID
		} else if strings.HasPrefix(r.MagnetURL, "magnet:") {
			rec.Magnet = r.MagnetURL
		}
		rec.Hash = normHash(r.InfoHash)
		if rec.Hash == "" && rec.Magnet != "" {
			rec.Hash = MagnetHash(rec.Magnet)
		}
		for _, l := range []string{r.DownloadURL, r.MagnetURL} {
			if p := linkPath(b.d.Config.ProwlarrURL, l); p != "" {
				rec.Link = p
				break
			}
		}
		if rec.Magnet == "" && rec.Link == "" {
			continue
		}
		if rec.Hash != "" {
			rec.ID = rec.Hash
		} else {
			sum := sha1.Sum([]byte(strconv.Itoa(r.IndexerID) + "\n" + r.GUID))
			rec.ID = "x" + hex.EncodeToString(sum[:16])
		}
		rec.Kind = classify(title, rec.Categories)
		rec.score = score(rec, rel)
		if i, ok := byID[rec.ID]; ok {
			if rec.Seeders > out[i].Seeders {
				rec.Indexer = out[i].Indexer + "、" + rec.Indexer
				out[i] = rec
			} else if !strings.Contains(out[i].Indexer, rec.Indexer) {
				out[i].Indexer += "、" + rec.Indexer
			}
			continue
		}
		byID[rec.ID] = len(out)
		out = append(out, rec)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].score > out[j].score })
	now := time.Now()
	b.mu.Lock()
	for k, v := range b.seen {
		if now.Sub(v.at) > 6*time.Hour {
			delete(b.seen, k)
		}
	}
	for _, r := range out {
		b.seen[r.ID] = seenRecord{r, now}
	}
	b.mu.Unlock()
	return out
}

// cleanIndexer drops Prowlarr's " (API Added)" suffix.
func cleanIndexer(s string) string {
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "(API Added)"))
}

// linkPath keeps the path and query of a Prowlarr download link without the API key ("" when the link is not a
// Prowlarr link). The host Prowlarr writes into links is the one it was asked on, so links are rebuilt on use.
func linkPath(base, raw string) string {
	if raw == "" || strings.HasPrefix(raw, "magnet:") {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.HasPrefix(u.Scheme, "http") {
		return ""
	}
	q := u.Query()
	if q.Get("apikey") == "" && !strings.Contains(u.Path, "/download") {
		return "" // a direct indexer link, not through Prowlarr
	}
	q.Del("apikey")
	p := u.EscapedPath()
	if bu, err := url.Parse(base); err == nil && bu.Path != "" && bu.Path != "/" {
		p = strings.TrimPrefix(p, strings.TrimRight(bu.Path, "/")) // Prowlarr behind a URL base
	}
	return p + "?" + q.Encode()
}

var btihRE = regexp.MustCompile(`(?i)urn:btih:([a-z0-9]{32,40})`)

// MagnetHash returns the lowercase hex v1 info-hash of a magnet link ("" if it has none).
func MagnetHash(m string) string {
	if x := btihRE.FindStringSubmatch(m); x != nil {
		return normHash(x[1])
	}
	return ""
}

// normHash accepts a 40-char hex or 32-char base32 info-hash and returns lowercase hex.
func normHash(h string) string {
	h = strings.TrimSpace(h)
	switch len(h) {
	case 40:
		if _, err := hex.DecodeString(h); err == nil {
			return strings.ToLower(h)
		}
	case 32:
		if b, err := base32.StdEncoding.DecodeString(strings.ToUpper(h)); err == nil && len(b) == 20 {
			return hex.EncodeToString(b)
		}
	}
	return ""
}

// ---------- ranking ----------

var (
	comicHintRE  = regexp.MustCompile(`(?i)\b(cbz|cbr|comics?|manga|manhua|manhwa|omnibus)\b|漫画|漫畫|コミック|单行本|單行本|第\s*\d+\s*(-\s*\d+\s*)?巻`)
	audioRE      = regexp.MustCompile(`(?i)audio\s*books?|\b(m4b|mp3|flac)\b|有声|有聲`) // audiobooks share the Books categories
	ebookWordRE  = regexp.MustCompile(`(?i)\b(epub|mobi|azw3|azw|fb2|ebooks?|novel)\b|小说|小說|电子书|電子書`)
	formatWordRE = regexp.MustCompile(`(?i)\b(epub|pdf|mobi|azw3|azw|fb2|cbz|cbr|djvu|txt)\b`)
	cjkRE        = regexp.MustCompile(`\p{Han}|\p{Hiragana}|\p{Katakana}|\p{Hangul}`)
	wordRE       = regexp.MustCompile(`[\p{L}\p{N}]+`)
)

// classify decides whether a result is a comic or an ebook: comic words in the title or the Comics category (7030)
// make a comic, the EBook category (7020) or an ebook word an ebook; anything else ("" — e.g. Nyaa's Literature,
// which is mostly manga) is listed by both entries.
func classify(title string, cats []int) model.Kind {
	if comicHintRE.MatchString(title) || slices.Contains(cats, catComics) {
		return model.KindComic
	}
	if slices.Contains(cats, catEbook) || ebookWordRE.MatchString(title) {
		return model.KindEbook
	}
	return ""
}

// tokens splits text into lowercase words; runs of CJK characters become their bigrams (single characters stay).
func tokens(s string) []string {
	var out []string
	for _, w := range wordRE.FindAllString(strings.ToLower(s), -1) {
		if !cjkRE.MatchString(w) {
			out = append(out, w)
			continue
		}
		r := []rune(w)
		if len(r) == 1 {
			out = append(out, w)
			continue
		}
		for i := 0; i+1 < len(r); i++ {
			out = append(out, string(r[i:i+2]))
		}
	}
	return out
}

// relevance is the share of the query's tokens found in the title (0..1).
func relevance(q, title string) float64 {
	qt := tokens(q)
	if len(qt) == 0 {
		return 1
	}
	have := map[string]bool{}
	for _, t := range tokens(title) {
		have[t] = true
	}
	n := 0
	for _, t := range qt {
		if have[t] {
			n++
		}
	}
	return float64(n) / float64(len(qt))
}

// score ranks results: seeders first (log scale), then relevance, a format word in the title, and a penalty for
// sizes that do not fit a book (DVD images and whole-site dumps in the ebook category).
func score(r record, rel float64) float64 {
	s := 10*log2(1+float64(r.Seeders)) + 15*rel
	if formatWordRE.MatchString(r.Title) {
		s += 5
	}
	limit := int64(2 << 30)
	if r.Kind == model.KindComic {
		limit = 60 << 30
	}
	if r.Size > limit {
		s -= 40
	}
	if r.Seeders == 0 {
		s -= 10
	}
	return s
}

func log2(x float64) float64 {
	n := 0.0
	for x >= 2 {
		x /= 2
		n++
	}
	return n + (x - 1)
}

// ---------- Source ----------

func (s *Source) Search(ctx context.Context, q model.Query) (*model.SourcePage, error) {
	if !s.b.searchReady() {
		return nil, errNotSetup()
	}
	if strings.TrimSpace(q.Q) == "" {
		return &model.SourcePage{Items: []model.SourceItem{}, Page: 1}, nil
	}
	all, err := s.b.search(ctx, strings.TrimSpace(q.Q))
	if err != nil {
		return nil, err
	}
	var mine []record
	for _, r := range all {
		if r.Kind == s.kind || r.Kind == "" {
			mine = append(mine, r)
		}
	}
	page := max(q.Page, 1)
	from := (page - 1) * pageSize
	items := []model.SourceItem{}
	for i := from; i < len(mine) && i < from+pageSize; i++ {
		items = append(items, s.item(mine[i]))
	}
	total := len(mine)
	return &model.SourcePage{Items: items, Page: page, HasMore: from+pageSize < len(mine), Total: &total}, nil
}

func (s *Source) item(r record) model.SourceItem {
	it := model.SourceItem{ID: r.ID, Kind: s.kind, Title: r.Title, Authors: []string{}, Formats: []string{}, Tags: []string{},
		Torrent: &model.TorrentInfo{Seeders: r.Seeders, Leechers: r.Leechers, Indexer: r.Indexer, Files: r.Files, PublishedAt: r.Published}}
	if r.Size > 0 {
		it.Size = srcutil.I64(r.Size)
	}
	seen := map[string]bool{}
	for _, m := range formatWordRE.FindAllString(r.Title, -1) {
		f := strings.ToLower(m)
		if f == "azw" {
			f = "azw3"
		}
		if !seen[f] {
			seen[f] = true
			it.Formats = append(it.Formats, f)
		}
	}
	if r.InfoURL != "" {
		it.URL = srcutil.Str(r.InfoURL)
	}
	if r.Published != nil {
		y := r.Published.Year()
		it.Year = &y
	}
	return it
}

// lookup finds a record: from a recent search, else from the store (saved when its detail was opened).
func (s *Source) lookup(ctx context.Context, id string) (record, error) {
	if !srcutil.SafeID(id) || len(id) > 64 {
		return record{}, srcutil.BadID()
	}
	s.b.mu.Lock()
	sr, ok := s.b.seen[id]
	s.b.mu.Unlock()
	if ok {
		if s.b.d.Store != nil {
			if err := s.b.d.Store.Put(ctx, ID, "item:"+id, sr.r); err != nil {
				s.b.d.Log.Warn("store item", "err", err)
			}
		}
		return sr.r, nil
	}
	var r record
	if s.b.d.Store != nil {
		if found, err := s.b.d.Store.Get(ctx, ID, "item:"+id, &r); err == nil && found {
			return r, nil
		}
	}
	return record{}, model.Errorf(model.CodeNotFound, "这个种子的信息已过期，请重新搜索")
}

// resolved is the torrent behind a record: a parsed .torrent (with its bytes) or a magnet link.
type resolved struct {
	magnet string
	file   []byte
	parsed *TorrentFile
	hash   string
}

// resolve fetches what the record points to. A magnet in the result is used as is (no request); a Prowlarr
// download link answers either with a .torrent or with a redirect to a magnet.
func (b *Backend) resolve(ctx context.Context, r record) (*resolved, error) {
	if r.Magnet != "" && r.Hash != "" {
		return &resolved{magnet: r.Magnet, hash: r.Hash}, nil
	}
	if r.Link == "" {
		return nil, model.Errorf(model.CodeSourceError, "这个结果没有下载链接")
	}
	return b.torrents.Do(r.ID, func() (*resolved, error) {
		key, err := b.apiKey()
		if err != nil {
			return nil, model.Errorf(model.CodeSourceError, "未能读取 Prowlarr API key").Wrap(err)
		}
		link := b.d.Config.ProwlarrURL + r.Link
		u, _ := url.Parse(link)
		q := u.Query()
		q.Set("apikey", key)
		u.RawQuery = q.Encode()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, err
		}
		resp, err := b.raw.Do(req)
		if err != nil {
			return nil, httpx.NetError(name, err)
		}
		defer resp.Body.Close()
		if loc := resp.Header.Get("Location"); resp.StatusCode/100 == 3 && strings.HasPrefix(loc, "magnet:") {
			h := MagnetHash(loc)
			if h == "" {
				return nil, model.Errorf(model.CodeSourceError, "索引器给出的磁力链接无效")
			}
			return &resolved{magnet: loc, hash: h}, nil
		}
		body, err := httpx.ReadAll(resp.Body, 16<<20)
		if err != nil {
			return nil, httpx.NetError(name, err)
		}
		if resp.StatusCode != http.StatusOK {
			b.d.Log.Warn("torrent link", "status", resp.StatusCode, "body", httpx.Snippet(body))
			return nil, httpx.NetError(name, &httpx.StatusError{URL: r.Link, Status: resp.StatusCode, Snippet: httpx.Snippet(body)})
		}
		t, err := ParseTorrent(body)
		if err != nil {
			b.d.Log.Warn("torrent link: not a torrent", "item", r.ID, "body", httpx.Snippet(body))
			return nil, model.Errorf(model.CodeSourceError, "索引器没有返回种子文件").WithAction(model.ActionRetry, "重试").Wrap(err)
		}
		return &resolved{file: body, parsed: t, hash: t.InfoHash}, nil
	})
}

func (s *Source) Detail(ctx context.Context, itemID string) (*model.SourceDetail, error) {
	r, err := s.lookup(ctx, itemID)
	if err != nil {
		return nil, err
	}
	d := &model.SourceDetail{SourceItem: s.item(r), Variants: []model.Variant{}, Chapters: []model.Chapter{}, Extra: []model.LabelValue{}}
	d.Extra = append(d.Extra, model.LabelValue{Label: "做种 / 下载", Value: fmt.Sprintf("%d / %d", r.Seeders, r.Leechers)},
		model.LabelValue{Label: "索引器", Value: r.Indexer})
	if r.Size > 0 {
		d.Extra = append(d.Extra, model.LabelValue{Label: "大小", Value: srcutil.HumanSize(r.Size)})
	}
	if r.Published != nil {
		d.Extra = append(d.Extra, model.LabelValue{Label: "发布时间", Value: r.Published.Format("2006-01-02")})
	}
	var files []TorrentEntry
	if res, err := s.b.resolve(ctx, r); err != nil {
		s.b.d.Log.Info("detail: torrent not resolved", "item", r.ID, "err", err)
		d.Extra = append(d.Extra, model.LabelValue{Label: "文件", Value: "未能读取种子：" + model.AsUserError(err).Message})
	} else {
		if res.parsed != nil {
			files = res.parsed.Files
		}
		d.Extra = append(d.Extra, model.LabelValue{Label: "Info hash", Value: res.hash})
	}
	picks := pickable(s.kind, files)
	if files != nil {
		d.Extra = append(d.Extra, model.LabelValue{Label: "文件", Value: fmt.Sprintf("共 %d 个，书籍文件 %d 个", len(files), len(picks))})
	}
	if s.kind == model.KindComic {
		d.Chapters = comicChapters(files, picks)
	} else {
		d.Variants = ebookVariants(files, picks, d.Formats)
	}
	return d, nil
}

// pickable lists the indexes of a torrent's files a library of this kind can import (formats.ForLibrary).
func pickable(kind model.Kind, files []TorrentEntry) []int {
	var out []int
	for i, f := range files {
		if formats.ForLibrary(kind, f.Path, f.Size) != nil {
			out = append(out, i)
		}
	}
	return out
}

// ebookVariants: "all" (every book file; the only choice while the file list is unknown) and one per book file.
func ebookVariants(files []TorrentEntry, picks []int, titleFormats []string) []model.Variant {
	out := []model.Variant{}
	if files == nil {
		f := ""
		if len(titleFormats) > 0 {
			f = titleFormats[0]
		}
		note := "磁力链接要下载开始后才知道文件列表；下载后自动挑选书籍文件，每本单独入库"
		return append(out, model.Variant{ID: "all", Format: f, Label: "下载全部书籍文件", Note: &note})
	}
	if len(picks) > 1 {
		var size int64
		for _, i := range picks {
			size += files[i].Size
		}
		note := "每本单独入库"
		out = append(out, model.Variant{ID: "all", Format: formatOf(files[picks[0]].Path), Size: srcutil.I64(size),
			Label: fmt.Sprintf("全部书籍文件（%d 个）", len(picks)), Note: &note})
	}
	for _, i := range picks {
		f := files[i]
		out = append(out, model.Variant{ID: "f" + strconv.Itoa(i), Format: formatOf(f.Path), Size: srcutil.I64(f.Size), Label: path.Base(f.Path)})
	}
	return out
}

var volumeNumRE = regexp.MustCompile(`(?i)(?:vol(?:ume)?\.?\s*|v|第\s*|tome\s*|#)(\d+(?:\.\d+)?)|(\d+(?:\.\d+)?)\s*[卷巻册冊话話]`)
var lastNumRE = regexp.MustCompile(`\d+(?:\.\d+)?`)

// comicChapters: one entry per comic file (a volume of the series), or one "all" entry while the list is unknown.
func comicChapters(files []TorrentEntry, picks []int) []model.Chapter {
	out := []model.Chapter{}
	if files == nil {
		g := "磁力链接要下载开始后才知道文件列表"
		return append(out, model.Chapter{ID: "all", Title: "全部文件（下载后每个文件作为一卷入库）", Group: &g})
	}
	for _, i := range picks {
		stem := strings.TrimSuffix(path.Base(files[i].Path), path.Ext(files[i].Path))
		c := model.Chapter{ID: "f" + strconv.Itoa(i), Title: stem, Number: VolumeNumber(stem)}
		out = append(out, c)
	}
	sort.SliceStable(out, func(a, b int) bool {
		na, nb := out[a].Number, out[b].Number
		if na != nil && nb != nil && *na != *nb {
			return *na < *nb
		}
		return out[a].Title < out[b].Title
	})
	return out
}

// VolumeNumber reads the volume (or chapter) number of a comic file name: Vol.3, v03, 第3卷, 03巻, else the last
// number in the name.
func VolumeNumber(stem string) *float64 {
	var s string
	if m := volumeNumRE.FindStringSubmatch(stem); m != nil {
		s = m[1] + m[2]
	} else if all := lastNumRE.FindAllString(stem, -1); len(all) > 0 {
		s = all[len(all)-1]
	}
	if s == "" {
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	return &f
}

func formatOf(p string) string {
	if f := formats.ByExtension(p); f != nil {
		return f.ID
	}
	return ""
}

// Torrent hands the picked result to the download task.
func (s *Source) Torrent(ctx context.Context, itemID string) (*model.Torrent, error) {
	r, err := s.lookup(ctx, itemID)
	if err != nil {
		return nil, err
	}
	res, err := s.b.resolve(ctx, r)
	if err != nil {
		return nil, err
	}
	return &model.Torrent{InfoHash: res.hash, Magnet: res.magnet, File: res.file, Name: r.Title}, nil
}
