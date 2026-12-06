package model

import (
	"encoding/json"
	"time"
)

// JSON shapes of docs/API.md (mirrors shared/api-types.ts). Owned by core; change with API.md.

type Paged[T any] struct {
	Items  []T `json:"items"`
	Total  int `json:"total"`
	Offset int `json:"offset"`
	Limit  int `json:"limit"`
}

type User struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Email     *string   `json:"email"`
	Role      string    `json:"role"` // admin | user
	CreatedAt time.Time `json:"createdAt"`
}

// Quota is a user's book quota in works (a series counts once); Limit nil = unlimited (docs/MULTIUSER.md).
type Quota struct {
	Limit *int `json:"limit"`
	Used  int  `json:"used"`
}

// Me is GET /api/me: the user plus their quota.
type Me struct {
	User
	Quota Quota `json:"quota"`
}

type LoginResult struct {
	Token string `json:"token"`
	User  User   `json:"user"`
}

type ApiToken struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Kind       string     `json:"kind"` // session | api
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
	Current    bool       `json:"current"`
}

type Library struct {
	ID            int64      `json:"id"`
	Name          string     `json:"name"`
	Kind          Kind       `json:"kind"`
	RootPath      string     `json:"rootPath"`
	Watch         bool       `json:"watch"`
	AutoImport    bool       `json:"autoImport"`
	NamingPattern string     `json:"namingPattern"`
	Storage       string     `json:"storage"` // local | openlist
	BookCount     int        `json:"bookCount"`
	SeriesCount   int        `json:"seriesCount"`
	ScannedAt     *time.Time `json:"scannedAt"`
	State         string     `json:"state"` // idle | scanning | watch_error | missing_root
	StateMessage  *string    `json:"stateMessage"`
}

type PersonRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Role string `json:"role"`
}

type CoverRef struct {
	URL    string  `json:"url"`
	Width  int     `json:"width"`
	Height int     `json:"height"`
	Color  *string `json:"color"`
}

type ProgressBrief struct {
	Percentage float64   `json:"percentage"`
	Finished   bool      `json:"finished"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

type SeriesRef struct {
	ID    int64    `json:"id"`
	Name  string   `json:"name"`
	Index *float64 `json:"index"`
}

type BookSummary struct {
	ID        int64          `json:"id"`
	LibraryID int64          `json:"libraryId"`
	Kind      Kind           `json:"kind"`
	Title     string         `json:"title"`
	Subtitle  *string        `json:"subtitle"`
	Authors   []PersonRef    `json:"authors"`
	Series    *SeriesRef     `json:"series"`
	Unit      string         `json:"unit"`   // book | volume (tankobon) | chapter
	Volume    *float64       `json:"volume"` // the volume a chapter belongs to
	Cover     *CoverRef      `json:"cover"`
	Formats   []string       `json:"formats"`
	Progress  *ProgressBrief `json:"progress"`
	Status    string         `json:"status"`
	AddedAt   time.Time      `json:"addedAt"`
	UpdatedAt time.Time      `json:"updatedAt"`
}

type BookFile struct {
	ID           int64   `json:"id"`
	Format       string  `json:"format"`
	Size         int64   `json:"size"`
	Path         string  `json:"path"`
	Engine       string  `json:"engine"` // foliate | comic | pdf
	PageCount    *int    `json:"pageCount"`
	Status       string  `json:"status"`
	ErrorMessage *string `json:"errorMessage"`
}

type ExternalID struct {
	Provider string  `json:"provider"`
	Value    string  `json:"value"`
	URL      *string `json:"url"`
}

type SourceLink struct {
	SourceID   string  `json:"sourceId"`
	SourceName string  `json:"sourceName"`
	ItemID     string  `json:"itemId"`
	ChapterID  *string `json:"chapterId"`
	URL        *string `json:"url"`
}

type IDName struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type Book struct {
	BookSummary
	SortTitle        string       `json:"sortTitle"`
	Description      *string      `json:"description"`
	Language         *string      `json:"language"`
	Publisher        *string      `json:"publisher"`
	PublishedDate    *string      `json:"publishedDate"`
	ISBN             *string      `json:"isbn"`
	PageCount        *int         `json:"pageCount"`
	ReadingDirection string       `json:"readingDirection"`
	People           []PersonRef  `json:"people"`
	Tags             []string     `json:"tags"`
	Genres           []string     `json:"genres"` // derived from the tags (internal/metadata/genres.go)
	Rating           *float64     `json:"rating"` // 0..10 from RatingSource (Douban rating)
	RatingSource     *string      `json:"ratingSource"`
	Files            []BookFile   `json:"files"`
	ExternalIDs      []ExternalID `json:"externalIds"`
	SourceLinks      []SourceLink `json:"sourceLinks"`
	LockedFields     []string     `json:"lockedFields"`
	Collections      []IDName     `json:"collections"`
	ErrorMessage     *string      `json:"errorMessage"`
	DeletedAt        *time.Time   `json:"deletedAt"`
}

type SeriesSummary struct {
	ID          int64       `json:"id"`
	LibraryID   int64       `json:"libraryId"`
	Kind        Kind        `json:"kind"`
	Name        string      `json:"name"`
	Cover       *CoverRef   `json:"cover"`
	BookCount   int         `json:"bookCount"`
	Unit        string      `json:"unit"` // the unit most of its books are (book | volume | chapter): "12 chapters"
	UnreadCount int         `json:"unreadCount"`
	Status      string      `json:"status"` // ongoing | completed | unknown
	Authors     []PersonRef `json:"authors"`
	UpdatedAt   time.Time   `json:"updatedAt"`
}

type Series struct {
	SeriesSummary
	SortName     string        `json:"sortName"`
	OriginalName *string       `json:"originalName"`
	Description  *string       `json:"description"`
	TotalCount   *int          `json:"totalCount"`
	Tags         []string      `json:"tags"`
	SourceLinks  []SourceLink  `json:"sourceLinks"`
	LockedFields []string      `json:"lockedFields"`
	Books        []BookSummary `json:"books"`
	// Relations: other works related to this one (sequel / prequel / side story / adaptation / related)
	Relations []SeriesRelation `json:"relations"`
}

type SeriesRelation struct {
	Kind   string        `json:"kind"` // sequel | prequel | spin_off | side_story | adaptation | other
	Series SeriesSummary `json:"series"`
}

type PersonSummary struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	BookCount   int     `json:"bookCount"`
	Photo       bool    `json:"photo"`       // GET /api/persons/{id}/photo
	Description *string `json:"description"` // from the profile, once looked up
}

// ShelfItem is one entry of a shelf that mixes works: a book, or a series standing for the books of it that
// arrived together (a comic imported with its chapters is one entry, "N new chapters").
type ShelfItem struct {
	Book     *BookSummary   `json:"book,omitempty"`
	Series   *SeriesSummary `json:"series,omitempty"`
	NewCount int            `json:"newCount,omitempty"` // series: books added in this batch
	NewUnit  string         `json:"newUnit,omitempty"`  // series: their unit (chapter | volume | book)
	AddedAt  time.Time      `json:"addedAt"`
}

type Home struct {
	ContinueReading []BookSummary   `json:"continueReading"`
	Recent          []ShelfItem     `json:"recent"`        // "Recently added", comic series grouped
	RecentlyAdded   []BookSummary   `json:"recentlyAdded"` // books outside comic series (older clients)
	RecentSeries    []SeriesSummary `json:"recentSeries"`
	Libraries       []Library       `json:"libraries"`
}

type SearchResult struct {
	Books   []BookSummary   `json:"books"`
	Series  []SeriesSummary `json:"series"`
	Persons []PersonSummary `json:"persons"`
}

// Locator is kept as raw JSON on the server: the reader owns its shape (shared/reader-protocol.ts).
type Locator = json.RawMessage

type Progress struct {
	BookID     int64     `json:"bookId"`
	FileID     int64     `json:"fileId"`
	Locator    Locator   `json:"locator"`
	Percentage float64   `json:"percentage"`
	Finished   bool      `json:"finished"`
	Device     string    `json:"device"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

type Annotation struct {
	ID        int64     `json:"id"`
	BookID    int64     `json:"bookId"`
	FileID    int64     `json:"fileId"`
	Kind      string    `json:"kind"` // bookmark | highlight | note
	Locator   Locator   `json:"locator"`
	Text      *string   `json:"text"`
	Note      *string   `json:"note"`
	Color     *string   `json:"color"`
	Style     *string   `json:"style"`
	Chapter   *string   `json:"chapter"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type Candidate struct {
	Provider      string           `json:"provider"`
	ID            string           `json:"id"`
	Title         string           `json:"title"`
	Subtitle      *string          `json:"subtitle"`
	Authors       []string         `json:"authors"`
	Publisher     *string          `json:"publisher"`
	PublishedDate *string          `json:"publishedDate"`
	ISBN          *string          `json:"isbn"`
	Description   *string          `json:"description"`
	CoverURL      *string          `json:"coverUrl"`
	Language      *string          `json:"language"`
	Series        *CandidateSeries `json:"series"`
	Tags          []string         `json:"tags"`
	URL           *string          `json:"url"`
	Score         float64          `json:"score"`
	Rating        *float64         `json:"rating"` // 0..10, from the provider's readers (Douban rating)
}

type CandidateSeries struct {
	Name  string   `json:"name"`
	Index *float64 `json:"index"`
}

type ProviderResult struct {
	Provider     string      `json:"provider"`
	ProviderName string      `json:"providerName"`
	OK           bool        `json:"ok"`
	Error        *string     `json:"error"`
	Candidates   []Candidate `json:"candidates"`
}

type IngestDetected struct {
	Title       *string  `json:"title"`
	Authors     []string `json:"authors"`
	Series      *string  `json:"series"`
	SeriesIndex *float64 `json:"seriesIndex"`
	Language    *string  `json:"language"`
	ISBN        *string  `json:"isbn"`
	PageCount   *int     `json:"pageCount"`
}

type SourceRef struct {
	SourceID string `json:"sourceId"`
	ItemID   string `json:"itemId"`
	Title    string `json:"title"`
}

type BookRef struct {
	BookID int64  `json:"bookId"`
	Title  string `json:"title"`
}

type IngestItem struct {
	ID          int64          `json:"id"`
	TaskID      *int64         `json:"taskId"`
	Filename    string         `json:"filename"`
	Format      string         `json:"format"`
	Size        int64          `json:"size"`
	Origin      string         `json:"origin"` // download | inbox | upload
	Detected    IngestDetected `json:"detected"`
	Source      *SourceRef     `json:"source"`
	Metadata    *Candidate     `json:"metadata"`
	CoverURL    *string        `json:"coverUrl"`
	LibraryID   *int64         `json:"libraryId"`
	TargetPath  *string        `json:"targetPath"`
	DuplicateOf *BookRef       `json:"duplicateOf"`
	Status      string         `json:"status"`
	Message     *string        `json:"message"`
	CreatedAt   time.Time      `json:"createdAt"`
}

// ---- shares (docs/API.md "Shares") ----

type Share struct {
	ID            int64      `json:"id"`
	Token         string     `json:"token"`
	URL           string     `json:"url"`  // the public link, BOOKHUB_BASE_URL + /s/{token}
	Kind          string     `json:"kind"` // book | collection
	TargetID      int64      `json:"targetId"`
	Title         string     `json:"title"`
	Cover         *CoverRef  `json:"cover"`
	AllowDownload bool       `json:"allowDownload"`
	HasPassword   bool       `json:"hasPassword"`
	ExpiresAt     *time.Time `json:"expiresAt"`
	Expired       bool       `json:"expired"`
	Views         int        `json:"views"`
	LastViewedAt  *time.Time `json:"lastViewedAt"`
	CreatedAt     time.Time  `json:"createdAt"`
	CreatedBy     string     `json:"createdBy"`
}

// PublicShare is what /api/public/shares/{token} gives anyone with the link.
type PublicShare struct {
	Token         string     `json:"token"`
	Kind          string     `json:"kind"`
	Title         string     `json:"title"`
	SharedBy      string     `json:"sharedBy"`
	ExpiresAt     *time.Time `json:"expiresAt"`
	AllowDownload bool       `json:"allowDownload"`
	// Key goes on cover and file URLs (?k=) of a password share, which cannot send headers from <img>/<iframe>.
	Key        string            `json:"key,omitempty"`
	Book       *PublicBook       `json:"book,omitempty"`
	Collection *PublicCollection `json:"collection,omitempty"`
	Series     *PublicSeries     `json:"series,omitempty"`
}

type PublicBook struct {
	ID               int64        `json:"id"`
	Kind             Kind         `json:"kind"`
	Title            string       `json:"title"`
	Subtitle         *string      `json:"subtitle"`
	Authors          []string     `json:"authors"`
	Description      *string      `json:"description"`
	Publisher        *string      `json:"publisher"`
	PublishedDate    *string      `json:"publishedDate"`
	Language         *string      `json:"language"`
	Series           *string      `json:"series"`
	Tags             []string     `json:"tags"`
	Genres           []string     `json:"genres"`
	Rating           *float64     `json:"rating"`
	RatingSource     *string      `json:"ratingSource"`
	CoverURL         *string      `json:"coverUrl"` // public, relative
	ReadingDirection string       `json:"readingDirection"`
	Files            []PublicFile `json:"files"`
}

type PublicFile struct {
	ID     int64  `json:"id"`
	Format string `json:"format"`
	Size   int64  `json:"size"`
	Engine string `json:"engine"`
	URL    string `json:"url"` // public, relative (add &download=1 for an attachment)
	// Pages is a comic file's page list for the reader: count and a URL template with "{index}".
	Pages *PublicPages `json:"pages,omitempty"`
}

type PublicPages struct {
	Count int    `json:"count"`
	URL   string `json:"url"`
}

type PublicCollection struct {
	Name        string           `json:"name"`
	Description *string          `json:"description"`
	Books       []PublicBookCard `json:"books"`
}

type PublicBookCard struct {
	ID       int64    `json:"id"`
	Kind     Kind     `json:"kind"`
	Title    string   `json:"title"`
	Authors  []string `json:"authors"`
	CoverURL *string  `json:"coverUrl"`
	Unit     string   `json:"unit"`   // book | volume | chapter
	Index    *float64 `json:"index"`  // number in its series
	Volume   *float64 `json:"volume"` // a chapter's volume
}

// PublicSeries is a shared series (a whole work): its info and its books in reading order.
type PublicSeries struct {
	Name        string           `json:"name"`
	Description *string          `json:"description"`
	Authors     []string         `json:"authors"`
	Status      string           `json:"status"` // ongoing | completed | unknown
	CoverURL    *string          `json:"coverUrl"`
	Books       []PublicBookCard `json:"books"`
}
