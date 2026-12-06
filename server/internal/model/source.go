package model

import (
	"context"
	"io"
	"time"
)

// Source interfaces shared by core (api, tasks) and the sources package (implementations, registry).
// Changing anything here is a coordination point between the core and sources builders
// (docs/DESIGN.md §7, docs/API.md §7). JSON shapes match shared/api-types.ts.

type Kind string

const (
	KindEbook Kind = "ebook"
	KindComic Kind = "comic"
)

type SourceCaps struct {
	Search   bool `json:"search"`
	Explore  bool `json:"explore"`
	Login    bool `json:"login"`
	Download bool `json:"download"`
	Pages    bool `json:"pages"`
	// Index: a recommendation index (Douban Books, WeChat Read, Open Library, Bangumi, AniList) — lists, rankings and
	// details only, no download. Its items are found on the download sources with GET …/items/{itemId}/find.
	Index bool `json:"index"`
}

type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type SourceFilter struct {
	Key     string   `json:"key"`
	Label   string   `json:"label"`
	Type    string   `json:"type"` // select | multi | text | number
	Options []Option `json:"options,omitempty"`
}

// SourceInfo is static information about a source. Enabled and Status are filled by the registry.
type SourceInfo struct {
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Kind    Kind           `json:"kind"`
	Version string         `json:"version"`
	Hosts   []string       `json:"hosts"`
	Caps    SourceCaps     `json:"caps"`
	Filters []SourceFilter `json:"filters"`
	Enabled bool           `json:"enabled"`
	Status  SourceStatus   `json:"status"`
}

const (
	SourceOK                = "ok"
	SourceNeedsSetup        = "needs_setup"
	SourceNeedsVerification = "needs_verification"
	SourceNeedsLogin        = "needs_login"
	SourceError             = "error"
	SourceDisabled          = "disabled"
)

type LabelValue struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type SourceAction struct {
	ID          string `json:"id"` // verify | login | logout | check
	Label       string `json:"label"`
	Destructive bool   `json:"destructive,omitempty"`
}

type SourceStatus struct {
	State     string         `json:"state"`
	Message   *string        `json:"message"`
	Details   []LabelValue   `json:"details"`
	Actions   []SourceAction `json:"actions"`
	CheckedAt *time.Time     `json:"checkedAt"`
}

type SourceSetting struct {
	Key     string   `json:"key"`
	Label   string   `json:"label"`
	Type    string   `json:"type"` // text | password | select | bool | number
	Value   *string  `json:"value"`
	Set     bool     `json:"set,omitempty"`
	Options []Option `json:"options,omitempty"`
	Help    string   `json:"help,omitempty"`
}

// Query is a source search: keyword, 1-based page and filter values keyed by SourceFilter.Key.
type Query struct {
	Q       string
	Page    int
	Filters map[string][]string
}

// InLibrary: the item is in the caller's personal library.
type InLibrary struct {
	BookID   *int64 `json:"bookId"`
	SeriesID *int64 `json:"seriesId"`
}

// InStore: the item is on the server but not in the caller's library (set only when InLibrary is nil); the add
// button needs no more than this (docs/MULTIUSER.md §1 Privacy).
type InStore struct {
	BookID   *int64 `json:"bookId,omitempty"`
	SeriesID *int64 `json:"seriesId,omitempty"`
	Title    string `json:"title,omitempty"`
}

type SourceItem struct {
	SourceID      string     `json:"sourceId"`
	ID            string     `json:"id"` // opaque, URL-safe [A-Za-z0-9._~-]
	Kind          Kind       `json:"kind"`
	Title         string     `json:"title"`
	Authors       []string   `json:"authors"`
	CoverURL      *string    `json:"coverUrl"`
	Description   *string    `json:"description"`
	Year          *int       `json:"year"`
	Language      *string    `json:"language"`
	Publisher     *string    `json:"publisher"`
	Formats       []string   `json:"formats"`
	Size          *int64     `json:"size"`
	LatestChapter *string    `json:"latestChapter"`
	Tags          []string   `json:"tags"`
	URL           *string    `json:"url"`
	InLibrary     *InLibrary `json:"inLibrary"` // filled by core (api) for the caller, not by sources
	InStore       *InStore   `json:"inStore"`   // likewise
	// Torrent is set by BitTorrent sources (prowlarr): swarm and indexer of the result.
	Torrent *TorrentInfo `json:"torrent,omitempty"`
	// Index sources: the site's rating and the item's place in a ranking section (nil elsewhere).
	Rating *Rating `json:"rating"`
	Rank   *int    `json:"rank"`

	// Identifiers for matching against the library (not sent to clients).
	MD5  string `json:"-"`
	ISBN string `json:"-"`
}

// Rating is a site's score as the site gives it: Value on a 0..Max scale (Douban 8.9/10, WeChat Read recommendation score 93/100,
// Open Library 4.1/5), Count votes when known, and Text the label clients show as is ("Douban ★ 8.9", in Chinese).
type Rating struct {
	Value float64 `json:"value"`
	Max   float64 `json:"max"`
	Count *int    `json:"count"`
	Text  string  `json:"text"`
}

type SourcePage struct {
	Items   []SourceItem `json:"items"`
	Page    int          `json:"page"`
	HasMore bool         `json:"hasMore"`
	Total   *int         `json:"total"`
}

type Variant struct {
	ID       string  `json:"id"`
	Format   string  `json:"format"`
	Size     *int64  `json:"size"`
	Language *string `json:"language"`
	Label    string  `json:"label"`
	Note     *string `json:"note"`
}

type ChapterDownloaded struct {
	BookID int64 `json:"bookId"`
}

type Chapter struct {
	ID         string             `json:"id"`
	Title      string             `json:"title"`
	Number     *float64           `json:"number"`
	Volume     *float64           `json:"volume"`
	Group      *string            `json:"group"`
	Date       *time.Time         `json:"date"`
	Pages      *int               `json:"pages"`
	Downloaded *ChapterDownloaded `json:"downloaded"` // filled by core
}

type SourceDetail struct {
	SourceItem
	Variants []Variant    `json:"variants"`
	Chapters []Chapter    `json:"chapters"` // oldest first
	Extra    []LabelValue `json:"extra"`
	// AltTitles: other names of the work (original, romanized, English) — Find downloads offers them as other queries.
	AltTitles []string `json:"altTitles"`
}

// Download is what an ebook source hands to the task manager. Open is called with the byte offset
// to resume from (0 = start) and returns the body plus the total size (-1 = unknown). The source
// decides which HTTP client, headers and cookies are used; tasks owns progress, staging and resume.
type Download struct {
	Filename string // suggested file name incl. extension
	Format   string // expected format id (formats registry), "" = detect
	Size     int64  // -1 = unknown
	Open     func(ctx context.Context, offset int64) (body io.ReadCloser, total int64, err error)
}

// PageRef identifies one comic page. Ref is opaque to core (the sources registry encodes it into
// the URL-safe ref of /api/sources/{id}/page?ref=…).
type PageRef struct {
	Index int    `json:"index"`
	Ref   string `json:"ref"`
}

// Source is implemented by every source.
type Source interface {
	Info() SourceInfo
	Search(ctx context.Context, q Query) (*SourcePage, error)
	Detail(ctx context.Context, itemID string) (*SourceDetail, error)
}

// EbookFetcher: ebook sources (zlib, annas, libgen, opds).
type EbookFetcher interface {
	Fetch(ctx context.Context, itemID, variantID string) (*Download, error)
}

// ComicFetcher: comic sources (mangadex, opds-pse, venera:*).
type ComicFetcher interface {
	Pages(ctx context.Context, itemID, chapterID string) ([]PageRef, error)
	FetchPage(ctx context.Context, p PageRef) (body io.ReadCloser, contentType string, err error)
}

// TorrentInfo describes a BitTorrent result (SourceItem.Torrent).
type TorrentInfo struct {
	Seeders     int        `json:"seeders"`
	Leechers    int        `json:"leechers"`
	Indexer     string     `json:"indexer"`
	Files       *int       `json:"files"` // number of files, when the indexer says
	PublishedAt *time.Time `json:"publishedAt"`
}

// Torrent is what a BitTorrent source hands to the task manager: a .torrent file (preferred: its file list is
// known at once) or a magnet link. InfoHash is the lowercase hex v1 info-hash.
type Torrent struct {
	InfoHash string
	Magnet   string
	File     []byte
	Name     string
}

// TorrentFetcher: BitTorrent sources (prowlarr). Downloads run on the configured qBittorrent; the variant
// (ebook) or chapter (comic) ids of such an item name the torrent's files: "all" or "f<index>"
// (index = position in the torrent's file list), docs/SOURCES.md "prowlarr".
type TorrentFetcher interface {
	Torrent(ctx context.Context, itemID string) (*Torrent, error)
}

// Optional capabilities, detected by type assertion.

type ExploreSection struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type Explorer interface {
	Sections(ctx context.Context) ([]ExploreSection, error)
	Explore(ctx context.Context, sectionID string, page int) (*SourcePage, error)
}

type StatusReporter interface {
	Status(ctx context.Context) SourceStatus
}

type Configurable interface {
	Settings() []SourceSetting // password values masked (Value nil, Set true)
	ApplySettings(values map[string]*string) error
}

type Actioner interface {
	RunAction(ctx context.Context, actionID string) (SourceStatus, error)
}

// CoverFetcher: sources whose cover URLs need headers/cookies (served via /api/sources/{id}/cover?ref=).
type CoverFetcher interface {
	FetchCover(ctx context.Context, ref string) (body io.ReadCloser, contentType string, err error)
}

// SourceStore is per-source persistent key/value state (DB table source_state), provided by core.
// Cookie jars live in files under data/sources/<id>/ instead (0600).
type SourceStore interface {
	Get(ctx context.Context, sourceID, key string, dst any) (bool, error)
	Put(ctx context.Context, sourceID, key string, v any) error
	Delete(ctx context.Context, sourceID, key string) error
}
