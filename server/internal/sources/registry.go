// Package sources is owned by the sources builder. registry.go is the only list of online sources
// (docs/DESIGN.md §7, docs/SOURCES.md). Core (api, tasks) uses only the exported methods of Registry
// below and the interfaces in internal/model/source.go; their signatures are a coordination point.
package sources

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/url"
	"strings"
	"sync"

	"bookhub/internal/config"
	"bookhub/internal/logx"
	"bookhub/internal/model"
	"bookhub/internal/sources/anilist"
	"bookhub/internal/sources/annas"
	"bookhub/internal/sources/bangumi"
	"bookhub/internal/sources/baozi"
	"bookhub/internal/sources/douban"
	"bookhub/internal/sources/libgen"
	"bookhub/internal/sources/mangadex"
	"bookhub/internal/sources/opds"
	"bookhub/internal/sources/openlibrary"
	"bookhub/internal/sources/prowlarr"
	"bookhub/internal/sources/sample"
	"bookhub/internal/sources/solver"
	"bookhub/internal/sources/srcutil"
	"bookhub/internal/sources/weread"
	"bookhub/internal/sources/zlib"
)

var log = logx.Logger("sources")

// Deps is everything a source factory may use. Sources build their HTTP clients from Config
// (Config.ProxyFunc / ProxyURL with their own id, via sources/httpx) — never a bare http.DefaultClient.
type Deps struct {
	Config *config.Config
	Store  model.SourceStore // per-source key/value state in the DB
	// DataDir returns data/sources/<id>/ (created on demand) for cookie jars and scripts (files 0600).
	DataDir func(sourceID string) string
	// OnStatus publishes a source.status event; call it whenever Status() would change.
	OnStatus func(sourceID string, st model.SourceStatus)
	Log      *slog.Logger

	// Solver is the challenge solver from config (FLARESOLVERR_URL / BOOKHUB_SOLVER_COMMAND), shared by
	// all sources; nil when none is configured. Filled by New — core leaves it empty.
	Solver solver.Solver
}

func (d Deps) onStatus(id string) func(model.SourceStatus) {
	return func(st model.SourceStatus) {
		if d.OnStatus != nil {
			d.OnStatus(id, st)
		}
	}
}

func (d Deps) logger(id string) *slog.Logger {
	l := d.Log
	if l == nil {
		l = log
	}
	return l.With("source", id)
}

// Factory builds one source. The registry calls every factory at startup; (nil, nil) leaves the source out of
// this install.
type Factory func(d Deps) (model.Source, error)

// factories is THE list of native sources, in display order (docs/SOURCES.md has one section each).
// Venera scripts (planned) will be added at runtime through one adapter.
var factories = []Factory{
	func(d Deps) (model.Source, error) {
		return zlib.New(zlib.Deps{Config: d.Config, Store: d.Store, Dir: d.DataDir(zlib.ID), OnStatus: d.onStatus(zlib.ID),
			Log: d.logger(zlib.ID), Solver: d.Solver})
	},
	func(d Deps) (model.Source, error) {
		return annas.New(annas.Deps{Config: d.Config, Store: d.Store, Dir: d.DataDir(annas.ID), OnStatus: d.onStatus(annas.ID),
			Log: d.logger(annas.ID), Solver: d.Solver})
	},
	func(d Deps) (model.Source, error) {
		return libgen.New(libgen.Deps{Config: d.Config, Store: d.Store, OnStatus: d.onStatus(libgen.ID), Log: d.logger(libgen.ID)}), nil
	},
	func(d Deps) (model.Source, error) {
		return mangadex.New(mangadex.Deps{Config: d.Config, Store: d.Store, Log: d.logger(mangadex.ID)}), nil
	},
	func(d Deps) (model.Source, error) {
		return baozi.New(baozi.Deps{Config: d.Config, Store: d.Store, OnStatus: d.onStatus(baozi.ID), Log: d.logger(baozi.ID)}), nil
	},
	func(d Deps) (model.Source, error) {
		return opds.New(opds.Deps{Config: d.Config, Store: d.Store, OnStatus: d.onStatus(opds.ID), Log: d.logger(opds.ID)}), nil
	},
	// magnet source: one Prowlarr backend, an ebook and a comic entry
	func(d Deps) (model.Source, error) {
		return prowlarr.ForConfig(prowlarr.Deps{Config: d.Config, Store: d.Store, Log: d.logger(prowlarr.ID)}).Source(model.KindEbook), nil
	},
	func(d Deps) (model.Source, error) {
		return prowlarr.ForConfig(prowlarr.Deps{Config: d.Config, Store: d.Store, Log: d.logger(prowlarr.ID)}).Source(model.KindComic), nil
	},
	// recommendation indexes (Caps.Index): lists, rankings and details only; clients show them as "Charts" before the
	// download sources and find their items on the download sources (GET …/items/{itemId}/find)
	func(d Deps) (model.Source, error) {
		return douban.New(douban.Deps{Config: d.Config, Log: d.logger(douban.ID)}), nil
	},
	func(d Deps) (model.Source, error) {
		return weread.New(weread.Deps{Config: d.Config, Log: d.logger(weread.ID)}), nil
	},
	func(d Deps) (model.Source, error) {
		return openlibrary.New(openlibrary.Deps{Config: d.Config, Log: d.logger(openlibrary.ID)}), nil
	},
	func(d Deps) (model.Source, error) {
		return bangumi.New(bangumi.Deps{Config: d.Config, Log: d.logger(bangumi.ID)}), nil
	},
	func(d Deps) (model.Source, error) {
		return anilist.New(anilist.Deps{Config: d.Config, Log: d.logger(anilist.ID)}), nil
	},
	// offline test sources: registered only where scripts/sample-library.sh built data/sample (dev machines)
	func(d Deps) (model.Source, error) {
		if !sample.Present(d.Config.Path("sample")) {
			return nil, nil
		}
		return sample.New(d.Config.Path("sample", "books")), nil
	},
	func(d Deps) (model.Source, error) {
		if !sample.Present(d.Config.Path("sample")) {
			return nil, nil
		}
		return sample.NewComic(d.Config.Path("sample", "comics")), nil
	},
}

const registryStoreID = "_registry"

type Registry struct {
	mu      sync.RWMutex
	deps    Deps
	order   []string
	sources map[string]model.Source
	enabled map[string]bool
	key     []byte // HMAC key for page/cover refs (persisted in the store)
}

// New builds every source. A factory error is logged and the source is left out (the log line names it).
func New(d Deps) *Registry {
	ctx := context.Background()
	if d.Solver == nil && d.Config != nil {
		if s, err := solver.FromConfig(d.Config); err == nil {
			d.Solver = s
			log.Info("challenge solver", "kind", s.Name())
		} else {
			log.Info("challenge solver not configured", "err", err)
		}
	}
	if d.DataDir == nil {
		d.DataDir = func(id string) string { return d.Config.Path("sources", id) }
	}
	r := &Registry{deps: d, sources: map[string]model.Source{}, enabled: map[string]bool{}}
	r.key = r.loadKey(ctx)
	var saved map[string]bool
	if d.Store != nil {
		if _, err := d.Store.Get(ctx, registryStoreID, "enabled", &saved); err != nil {
			log.Warn("read enabled flags", "err", err)
		}
	}
	for _, f := range factories {
		s, err := f(d)
		if err != nil {
			log.Error("source init failed", "err", err)
			continue
		}
		if s == nil {
			continue
		}
		id := s.Info().ID
		r.order = append(r.order, id)
		r.sources[id] = s
		on, ok := saved[id]
		r.enabled[id] = !ok || on
	}
	return r
}

func (r *Registry) loadKey(ctx context.Context) []byte {
	var hexKey string
	if r.deps.Store != nil {
		if ok, err := r.deps.Store.Get(ctx, registryStoreID, "refKey", &hexKey); err == nil && ok {
			if k, err := hex.DecodeString(hexKey); err == nil && len(k) == 32 {
				return k
			}
		}
	}
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	if r.deps.Store != nil {
		if err := r.deps.Store.Put(ctx, registryStoreID, "refKey", hex.EncodeToString(k)); err != nil {
			log.Warn("store ref key", "err", err)
		}
	}
	return k
}

// List returns every source's info with Enabled and Status filled, in registry order.
func (r *Registry) List(ctx context.Context) []model.SourceInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]model.SourceInfo, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, r.info(ctx, id))
	}
	return out
}

func (r *Registry) info(ctx context.Context, id string) model.SourceInfo {
	s := r.sources[id]
	inf := s.Info()
	_, inf.Caps.Explore = s.(model.Explorer) // from the interface, so a source cannot claim or forget it
	inf.Enabled = r.enabled[id]
	if sr, ok := s.(model.StatusReporter); ok {
		inf.Status = sr.Status(ctx)
	} else {
		inf.Status = model.SourceStatus{State: model.SourceOK, Details: []model.LabelValue{}, Actions: []model.SourceAction{}}
	}
	if !inf.Enabled {
		inf.Status.State = model.SourceDisabled
	}
	if inf.Filters == nil {
		inf.Filters = []model.SourceFilter{}
	}
	if inf.Hosts == nil {
		inf.Hosts = []string{}
	}
	return inf
}

// Get returns a source by id; ok=false when unknown.
func (r *Registry) Get(id string) (model.Source, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.sources[id]
	return s, ok
}

// Info returns one source's info (Enabled + Status filled).
func (r *Registry) Info(ctx context.Context, id string) (model.SourceInfo, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if _, ok := r.sources[id]; !ok {
		return model.SourceInfo{}, false
	}
	return r.info(ctx, id), true
}

// SetEnabled turns a source on/off (persisted).
func (r *Registry) SetEnabled(ctx context.Context, id string, on bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.sources[id]; !ok {
		return model.ErrNotFound
	}
	r.enabled[id] = on
	if r.deps.Store != nil {
		if err := r.deps.Store.Put(ctx, registryStoreID, "enabled", r.enabled); err != nil {
			return err
		}
	}
	if r.deps.OnStatus != nil {
		inf := r.info(ctx, id)
		go r.deps.OnStatus(id, inf.Status)
	}
	return nil
}

// ---------- convenience wrappers for core (additive; see docs/SOURCES.md "Registry API") ----------

// active returns an enabled source or the error the API should send.
func (r *Registry) active(id string) (model.Source, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.sources[id]
	if !ok {
		return nil, model.Errorf(model.CodeNotFound, "没有这个来源：%s", id)
	}
	if !r.enabled[id] {
		return nil, model.Errorf(model.CodeSourceError, "来源“%s”已停用", s.Info().Name).WithAction(model.ActionSettings, "打开设置")
	}
	return s, nil
}

// Search runs a search on an enabled source and rewrites cover URLs that need the cover proxy.
func (r *Registry) Search(ctx context.Context, id string, q model.Query) (*model.SourcePage, error) {
	s, err := r.active(id)
	if err != nil {
		return nil, err
	}
	if q.Page < 1 {
		q.Page = 1
	}
	p, err := s.Search(ctx, q)
	if err != nil {
		return nil, err
	}
	p = page0(p)
	r.fixItems(id, s, p.Items)
	return p, nil
}

// page0 makes a source's page safe to serialize: never nil, items never null (a source that found nothing may
// leave Items nil; clients index into the list).
func page0(p *model.SourcePage) *model.SourcePage {
	if p == nil {
		p = &model.SourcePage{}
	}
	if p.Items == nil {
		p.Items = []model.SourceItem{}
	}
	return p
}

// Detail returns an item's detail from an enabled source.
func (r *Registry) Detail(ctx context.Context, id, itemID string) (*model.SourceDetail, error) {
	s, err := r.active(id)
	if err != nil {
		return nil, err
	}
	d, err := s.Detail(ctx, itemID)
	if err != nil {
		return nil, err
	}
	items := []model.SourceItem{d.SourceItem}
	r.fixItems(id, s, items)
	d.SourceItem = items[0]
	if d.Variants == nil {
		d.Variants = []model.Variant{}
	}
	if d.Chapters == nil {
		d.Chapters = []model.Chapter{}
	}
	if d.Extra == nil {
		d.Extra = []model.LabelValue{}
	}
	if d.AltTitles == nil {
		d.AltTitles = []string{}
	}
	return d, nil
}

// Sections / Explore wrap model.Explorer.
func (r *Registry) Sections(ctx context.Context, id string) ([]model.ExploreSection, error) {
	s, err := r.active(id)
	if err != nil {
		return nil, err
	}
	ex, ok := s.(model.Explorer)
	if !ok {
		return []model.ExploreSection{}, nil
	}
	return ex.Sections(ctx)
}

func (r *Registry) Explore(ctx context.Context, id, sectionID string, page int) (*model.SourcePage, error) {
	s, err := r.active(id)
	if err != nil {
		return nil, err
	}
	ex, ok := s.(model.Explorer)
	if !ok {
		return nil, model.Errorf(model.CodeNotFound, "这个来源没有发现页")
	}
	if page < 1 {
		page = 1
	}
	p, err := ex.Explore(ctx, sectionID, page)
	if err != nil {
		return nil, err
	}
	p = page0(p)
	r.fixItems(id, s, p.Items)
	return p, nil
}

// Ebook returns the fetcher of an enabled ebook source (tasks: Fetch → Download).
func (r *Registry) Ebook(id string) (model.EbookFetcher, error) {
	s, err := r.active(id)
	if err != nil {
		return nil, err
	}
	f, ok := s.(model.EbookFetcher)
	if !ok {
		return nil, model.Errorf(model.CodeBadRequest, "来源“%s”不能下载电子书", s.Info().Name)
	}
	return f, nil
}

// Comic returns the fetcher of an enabled comic source (tasks: Pages + FetchPage per chapter).
func (r *Registry) Comic(id string) (model.ComicFetcher, error) {
	s, err := r.active(id)
	if err != nil {
		return nil, err
	}
	f, ok := s.(model.ComicFetcher)
	if !ok {
		return nil, model.Errorf(model.CodeBadRequest, "来源“%s”不是漫画来源", s.Info().Name)
	}
	return f, nil
}

// PageURL is one entry of GET /api/sources/{id}/items/{itemId}/chapters/{chapterId}/pages.
type PageURL struct {
	Index int    `json:"index"`
	URL   string `json:"url"`
}

// PageURLs lists a chapter's pages as /api/sources/{id}/page?ref=… URLs for online reading.
func (r *Registry) PageURLs(ctx context.Context, id, itemID, chapterID string) ([]PageURL, error) {
	c, err := r.Comic(id)
	if err != nil {
		return nil, err
	}
	pages, err := c.Pages(ctx, itemID, chapterID)
	if err != nil {
		return nil, err
	}
	out := make([]PageURL, 0, len(pages))
	for _, p := range pages {
		out = append(out, PageURL{Index: p.Index, URL: "/api/sources/" + url.PathEscape(id) + "/page?ref=" + r.EncodePageRef(id, p)})
	}
	return out, nil
}

// Settings returns a source's settings form ([] when it has none).
func (r *Registry) Settings(id string) []model.SourceSetting {
	s, ok := r.Get(id)
	if !ok {
		return []model.SourceSetting{}
	}
	if c, ok := s.(model.Configurable); ok {
		return c.Settings()
	}
	return []model.SourceSetting{}
}

// ApplySettings saves settings (PUT /api/sources/{id}/settings).
func (r *Registry) ApplySettings(ctx context.Context, id string, values map[string]*string) (model.SourceInfo, error) {
	s, ok := r.Get(id)
	if !ok {
		return model.SourceInfo{}, model.Errorf(model.CodeNotFound, "没有这个来源：%s", id)
	}
	c, ok := s.(model.Configurable)
	if !ok {
		return model.SourceInfo{}, model.Errorf(model.CodeBadRequest, "这个来源没有设置")
	}
	if err := c.ApplySettings(values); err != nil {
		return model.SourceInfo{}, err
	}
	inf, _ := r.Info(ctx, id)
	return inf, nil
}

// RunAction runs a status action (POST /api/sources/{id}/actions/{actionId}).
func (r *Registry) RunAction(ctx context.Context, id, action string) (model.SourceStatus, error) {
	s, ok := r.Get(id)
	if !ok {
		return model.SourceStatus{}, model.Errorf(model.CodeNotFound, "没有这个来源：%s", id)
	}
	a, ok := s.(model.Actioner)
	if !ok {
		return model.SourceStatus{}, model.Errorf(model.CodeBadRequest, "这个来源没有操作：%s", action)
	}
	return a.RunAction(ctx, action)
}

// NormalizeItem is applied to every item a source returns before a client or a download sees it: empty lists
// instead of null, and a plain-text description (sources copy descriptions from web pages, with HTML).
func NormalizeItem(it *model.SourceItem) {
	if it.Authors == nil {
		it.Authors = []string{}
	}
	if it.Formats == nil {
		it.Formats = []string{}
	}
	if it.Tags == nil {
		it.Tags = []string{}
	}
	if d := it.Description; d != nil {
		t := srcutil.PlainText(*d)
		it.Description = &t
	}
}

// fixItems sets SourceID and routes cover URLs of CoverFetcher sources through the cover proxy.
func (r *Registry) fixItems(id string, s model.Source, items []model.SourceItem) {
	_, proxied := s.(model.CoverFetcher)
	for i := range items {
		items[i].SourceID = id
		NormalizeItem(&items[i])
		if proxied && items[i].CoverURL != nil && *items[i].CoverURL != "" && !strings.HasPrefix(*items[i].CoverURL, "/api/") {
			u := "/api/sources/" + url.PathEscape(id) + "/cover?ref=" + r.sign(id, "c", *items[i].CoverURL)
			items[i].CoverURL = &u
		}
	}
}

// ---------- signed refs ----------

func (r *Registry) mac(sourceID, kind string, payload []byte) string {
	h := hmac.New(sha256.New, r.key)
	h.Write([]byte(sourceID + "\x00" + kind + "\x00"))
	h.Write(payload)
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil)[:16])
}

func (r *Registry) sign(sourceID, kind, payload string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + r.mac(sourceID, kind, []byte(payload))
}

func (r *Registry) verify(sourceID, kind, ref string) (string, error) {
	p, sig, ok := strings.Cut(ref, ".")
	if !ok {
		return "", badRef
	}
	payload, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil {
		return "", badRef
	}
	if !hmac.Equal([]byte(sig), []byte(r.mac(sourceID, kind, payload))) {
		return "", badRef
	}
	return string(payload), nil
}

var badRef = model.Errorf(model.CodeBadRequest, "无效的图片引用")

// EncodePageRef / DecodePageRef turn a PageRef into the URL-safe ref of /api/sources/{id}/page?ref=
// and back (tamper-proof: HMAC-signed with a key kept in the store).
func (r *Registry) EncodePageRef(sourceID string, p model.PageRef) string {
	b, _ := json.Marshal(p)
	return r.sign(sourceID, "p", string(b))
}

func (r *Registry) DecodePageRef(sourceID, ref string) (model.PageRef, error) {
	payload, err := r.verify(sourceID, "p", ref)
	if err != nil {
		return model.PageRef{}, err
	}
	var p model.PageRef
	if err := json.Unmarshal([]byte(payload), &p); err != nil {
		return model.PageRef{}, badRef
	}
	return p, nil
}

// FetchPage proxies one page image for online reading.
func (r *Registry) FetchPage(ctx context.Context, sourceID, ref string) (io.ReadCloser, string, error) {
	p, err := r.DecodePageRef(sourceID, ref)
	if err != nil {
		return nil, "", err
	}
	c, err := r.Comic(sourceID)
	if err != nil {
		return nil, "", err
	}
	return c.FetchPage(ctx, p)
}

// FetchCover proxies a cover image for sources whose covers need headers (GET /api/sources/{id}/cover?ref=).
func (r *Registry) FetchCover(ctx context.Context, sourceID, ref string) (io.ReadCloser, string, error) {
	raw, err := r.verify(sourceID, "c", ref)
	if err != nil {
		return nil, "", err
	}
	s, err := r.active(sourceID)
	if err != nil {
		return nil, "", err
	}
	cf, ok := s.(model.CoverFetcher)
	if !ok {
		return nil, "", model.Errorf(model.CodeNotFound, "这个来源没有封面代理")
	}
	return cf.FetchCover(ctx, raw)
}

// InstallScript downloads and registers a Venera script source; RemoveScript deletes it.
// Not built yet (docs/SOURCES.md "Planned").
func (r *Registry) InstallScript(ctx context.Context, url string) (model.SourceInfo, error) {
	return model.SourceInfo{}, model.ErrNotImplemented
}

func (r *Registry) RemoveScript(ctx context.Context, id string) error {
	return model.ErrNotImplemented
}
