package library

// The book index (docs/DESIGN.md §8 "Index"): genres follow tags, imported books are matched against the metadata
// providers once, and author profiles come from Wikidata / Wikipedia.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bookhub/internal/metadata"
	"bookhub/internal/model"
)

// setGenres rebuilds a book's genres from its tags and its series' tags (called by every tag write).
func setGenres(ctx context.Context, tx queryer, bookID int64) error {
	var kind string
	if err := tx.QueryRowContext(ctx, `SELECT kind FROM book WHERE id = ?`, bookID).Scan(&kind); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT t.name FROM book_tag bt JOIN tag t ON t.id = bt.tag_id WHERE bt.book_id = ?
		UNION SELECT t.name FROM book b JOIN series_tag st ON st.series_id = b.series_id JOIN tag t ON t.id = st.tag_id WHERE b.id = ?`, bookID, bookID)
	if err != nil {
		return err
	}
	tags := []string{}
	for rows.Next() {
		var t string
		rows.Scan(&t)
		tags = append(tags, t)
	}
	rows.Close()
	if _, err := tx.ExecContext(ctx, `DELETE FROM book_genre WHERE book_id = ?`, bookID); err != nil {
		return err
	}
	for _, g := range metadata.Classify(model.Kind(kind), tags) {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO book_genre (book_id, genre) VALUES (?, ?)`, bookID, g); err != nil {
			return err
		}
	}
	return nil
}

// setSeriesGenres rebuilds the genres of every book of a series (its tags changed).
func setSeriesGenres(ctx context.Context, tx queryer, seriesID int64) {
	ids, err := collectIDs(tx.QueryContext(ctx, `SELECT id FROM book WHERE series_id = ?`, seriesID))
	if err != nil {
		return
	}
	for _, id := range ids {
		if err := setGenres(ctx, tx, id); err != nil {
			log.Warn("genres not updated", "book", id, "err", err)
		}
	}
}

// BackfillGenres re-derives every book's genres at startup: the genre list (metadata/genres.go) changes between
// versions, and a derived index is cheap to rebuild.
func (m *Manager) BackfillGenres(ctx context.Context) {
	ids, err := collectIDs(m.db.QueryContext(ctx, `SELECT id FROM book WHERE deleted_at IS NULL`))
	if err != nil {
		log.Warn("genre backfill", "err", err)
		return
	}
	for _, id := range ids {
		setGenres(ctx, m.db, id)
	}
	if len(ids) > 0 {
		log.Info("genres derived", "books", len(ids))
	}
}

// Enrich implements tasks.Importer (Metadata step): enrichOne for each book, failures logged.
func (m *Manager) Enrich(ctx context.Context, bookIDs []int64) {
	for _, id := range bookIDs {
		if err := m.enrichOne(ctx, id); err != nil {
			log.Warn("enrich failed", "book", id, "err", err)
		}
	}
}

// backfillIndex runs once after startup: every book's genres, then a metadata match for
// ebooks never matched (one at a time; the providers' rate limits apply).
func (m *Manager) backfillIndex(ctx context.Context) {
	m.BackfillGenres(ctx)
	ids, err := collectIDs(m.db.QueryContext(ctx, `SELECT id FROM book WHERE enriched_at IS NULL AND kind = 'ebook' AND deleted_at IS NULL ORDER BY id`))
	if err != nil {
		log.Warn("enrich backfill", "err", err)
		return
	}
	if len(ids) > 0 {
		log.Info("enrich backfill", "books", len(ids))
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		if err := m.enrichOne(ctx, id); err != nil {
			log.Warn("enrich failed", "book", id, "err", err)
		}
		m.Reindex(ctx, []int64{id})
	}
}

// enrichMin: a title-only match must be at least this close (an ISBN match scores 1).
const enrichMin = 0.8

// Enrich matches an ebook against the metadata providers (Douban first for Chinese books) and fills what is empty and
// not locked: description, publisher, date, ISBN, language, cover, rating; the provider's tags are added (which also
// sets the genres). Nothing is locked, so a later manual match still applies. Comics are matched as series by hand.
// No match is not an error (logged).
func (m *Manager) enrichOne(ctx context.Context, bookID int64) error {
	m.db.ExecContext(ctx, `UPDATE book SET enriched_at = ? WHERE id = ?`, time.Now().Unix(), bookID)
	q, err := m.metadataQuery(ctx, bookID, "")
	if err != nil {
		return err
	}
	if q.Kind != model.KindEbook {
		return nil
	}
	var best *model.Candidate
	for _, r := range m.meta.Search(ctx, q, nil) {
		if !r.OK {
			log.Info("enrich: provider failed", "book", bookID, "provider", r.Provider, "err", deref(r.Error))
			continue
		}
		for i := range r.Candidates {
			c := &r.Candidates[i]
			if c.Score >= enrichMin && (best == nil || c.Score > best.Score) {
				best = c
			}
		}
		if best != nil && best.Score >= 1 {
			break
		}
	}
	if best == nil {
		log.Info("enrich: no close match", "book", bookID, "title", q.Title, "isbn", q.ISBN)
		return nil
	}
	c, err := m.meta.Get(ctx, best.Provider, best.ID)
	if err != nil {
		return err
	}
	var desc, pub, date, isbn, lang sql.NullString
	var cover sql.NullInt64
	var rating sql.NullFloat64
	var locked string
	if err := m.db.QueryRowContext(ctx, `SELECT description, publisher, published_date, isbn, language, cover_id, rating, locked_fields FROM book WHERE id = ?`, bookID).
		Scan(&desc, &pub, &date, &isbn, &lang, &cover, &rating, &locked); err != nil {
		return err
	}
	lk := jsonList(locked)
	filled := []string{}
	fill := func(field, col string, cur sql.NullString, v *string) {
		if v != nil && strings.TrimSpace(*v) != "" && (!cur.Valid || cur.String == "") && !contains(lk, field) {
			m.db.ExecContext(ctx, `UPDATE book SET `+col+` = ? WHERE id = ?`, *v, bookID)
			filled = append(filled, field)
		}
	}
	fill("description", "description", desc, c.Description)
	fill("publisher", "publisher", pub, c.Publisher)
	fill("publishedDate", "published_date", date, c.PublishedDate)
	fill("isbn", "isbn", isbn, c.ISBN)
	fill("language", "language", lang, c.Language)
	if c.Rating != nil && !rating.Valid {
		m.db.ExecContext(ctx, `UPDATE book SET rating = ?, rating_source = ? WHERE id = ?`, *c.Rating, c.Provider, bookID)
		filled = append(filled, "rating")
	}
	if len(c.Tags) > 0 && !contains(lk, "tags") {
		have := []string{}
		if rows, err := m.db.QueryContext(ctx, `SELECT t.name FROM book_tag bt JOIN tag t ON t.id = bt.tag_id WHERE bt.book_id = ?`, bookID); err == nil {
			for rows.Next() {
				var t string
				rows.Scan(&t)
				have = append(have, t)
			}
			rows.Close()
		}
		merged := append([]string{}, have...)
		for _, t := range c.Tags {
			// subject headings ("Alice (Fictitious character : Carroll), fiction") are not tags
			if len([]rune(t)) > 24 {
				continue
			}
			if !containsFold(merged, t) {
				merged = append(merged, t)
			}
		}
		if len(merged) > len(have) {
			if err := setTags(ctx, m.db, bookID, merged); err != nil {
				return err
			}
			filled = append(filled, "tags")
		}
	}
	// Douban's image CDN refuses plain requests (HTTP 418): its covers are not fetched
	if !cover.Valid && c.CoverURL != nil && *c.CoverURL != "" && c.Provider != "douban" && !contains(lk, "cover") {
		if data, err := m.httpGet(ctx, c.Provider, *c.CoverURL); err == nil {
			if cid, err := m.covers.Save(ctx, data, "", "provider"); err == nil {
				m.db.ExecContext(ctx, `UPDATE book SET cover_id = ? WHERE id = ?`, cid, bookID)
				filled = append(filled, "cover")
			}
		} else {
			log.Info("enrich: cover not fetched", "book", bookID, "provider", c.Provider, "err", err)
		}
	}
	setExternalID(ctx, m.db, "book", bookID, c.Provider, c.ID)
	log.Info("enriched", "book", bookID, "provider", c.Provider, "candidate", c.ID, "score", fmt.Sprintf("%.2f", best.Score), "filled", filled)
	return nil
}

func containsFold(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ---------- author profiles ----------

// PersonProfile is a person's page: the library's view plus what Wikidata / Wikipedia know.
type PersonProfile struct {
	Person
	Description *string         `json:"description"`
	Bio         *string         `json:"bio"`
	Born        *string         `json:"born"`
	Died        *string         `json:"died"`
	Photo       bool            `json:"photo"` // GET /api/persons/{id}/photo
	Wikidata    *string         `json:"wikidata"`
	Works       []metadata.Work `json:"works"`    // the known works, oldest first (Wikidata)
	LookedUp    bool            `json:"lookedUp"` // a lookup ran (found or not)
}

// infoTTL: a found profile is looked up again after this; not found after a week.
const infoTTL = 90 * 24 * time.Hour

func (m *Manager) peopleDir() string { return m.cfg.Path("covers", "people") }

// PersonProfile returns the profile, looking it up first when it never was (or is stale). A lookup failure is
// logged and the page shows what the library has.
func (m *Manager) PersonProfile(ctx context.Context, userID, id int64) (*PersonProfile, error) {
	p, err := m.Person(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	pr, at, err := m.loadProfile(ctx, *p)
	if err != nil {
		return nil, err
	}
	stale := at == 0 || (pr.Wikidata == nil && time.Since(time.Unix(at, 0)) > 7*24*time.Hour) || time.Since(time.Unix(at, 0)) > infoTTL
	if !stale {
		return pr, nil
	}
	lctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	info, found, err := m.meta.LookupPerson(lctx, p.Name)
	if err != nil {
		log.Warn("person lookup failed", "person", id, "name", p.Name, "err", err)
		return pr, nil
	}
	now := time.Now().Unix()
	if !found {
		m.db.ExecContext(ctx, `UPDATE person SET info_at = ? WHERE id = ?`, now, id)
		log.Info("person not on wikidata", "person", id, "name", p.Name)
		pr.LookedUp = true
		return pr, nil
	}
	photo := ""
	if info.PhotoURL != "" {
		if data, err := m.meta.FetchImage(lctx, info.PhotoURL); err == nil {
			os.MkdirAll(m.peopleDir(), 0o755)
			name := fmt.Sprintf("%d.jpg", id)
			if err := os.WriteFile(filepath.Join(m.peopleDir(), name), data, 0o644); err == nil {
				photo = name
			}
		} else {
			log.Info("person photo not fetched", "person", id, "err", err)
		}
	}
	works, _ := json.Marshal(info.Works)
	null := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	m.db.ExecContext(ctx, `UPDATE person SET description = ?, bio = ?, born = ?, died = ?, wikidata = ?, photo = COALESCE(?, photo), works = ?, info_at = ? WHERE id = ?`,
		null(info.Description), null(info.Bio), null(info.Born), null(info.Died), info.Wikidata, null(photo), string(works), now, id)
	log.Info("person profile", "person", id, "name", p.Name, "wikidata", info.Wikidata, "works", len(info.Works), "photo", photo != "")
	pr, _, err = m.loadProfile(ctx, *p)
	return pr, err
}

func (m *Manager) loadProfile(ctx context.Context, p Person) (*PersonProfile, int64, error) {
	pr := &PersonProfile{Person: p, Works: []metadata.Work{}}
	var desc, bio, born, died, wd, photo, works sql.NullString
	var at sql.NullInt64
	if err := m.db.QueryRowContext(ctx, `SELECT description, bio, born, died, wikidata, photo, works, info_at FROM person WHERE id = ?`, p.ID).
		Scan(&desc, &bio, &born, &died, &wd, &photo, &works, &at); err != nil {
		return nil, 0, err
	}
	pr.Description, pr.Bio, pr.Born, pr.Died, pr.Wikidata = strp(desc), strp(bio), strp(born), strp(died), strp(wd)
	pr.Photo = photo.Valid && photo.String != ""
	if works.Valid {
		json.Unmarshal([]byte(works.String), &pr.Works)
	}
	pr.LookedUp = at.Valid
	return pr, at.Int64, nil
}

// PersonPhotoPath is the cached photo file of a person ("" when there is none).
func (m *Manager) PersonPhotoPath(ctx context.Context, id int64) string {
	var photo sql.NullString
	m.db.QueryRowContext(ctx, `SELECT photo FROM person WHERE id = ?`, id).Scan(&photo)
	if !photo.Valid || photo.String == "" || strings.ContainsAny(photo.String, `/\`) {
		return ""
	}
	return filepath.Join(m.peopleDir(), photo.String)
}

// ---------- genres ----------

type GenreCount struct {
	Name      string `json:"name"`
	BookCount int    `json:"bookCount"`
}

// Genres lists the genres that have books in the user's library (of a kind, "" = all), in the genre list's order.
func (m *Manager) Genres(ctx context.Context, userID int64, kind string) ([]GenreCount, error) {
	q := `SELECT g.genre, COUNT(DISTINCT b.id) FROM book_genre g JOIN book b ON b.id = g.book_id WHERE b.deleted_at IS NULL AND ` + member
	args := []any{userID}
	if kind != "" {
		q += ` AND b.kind = ?`
		args = append(args, kind)
	}
	rows, err := m.db.QueryContext(ctx, q+` GROUP BY g.genre`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var g string
		var n int
		rows.Scan(&g, &n)
		counts[g] = n
	}
	out := []GenreCount{}
	for _, g := range metadata.GenreNames("") {
		if n := counts[g]; n > 0 {
			out = append(out, GenreCount{Name: g, BookCount: n})
		}
	}
	return out, nil
}
