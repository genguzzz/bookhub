package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"bookhub/internal/covers"
	"bookhub/internal/formats"
	"bookhub/internal/metadata"
	"bookhub/internal/model"
)

// ---- book summaries ----

// Summaries loads BookSummary rows for ids, in the given order, with the user's progress. userID > 0 keeps only the
// books in that user's library; 0 (admin routes, the system) loads any.
func (m *Manager) Summaries(ctx context.Context, userID int64, ids []int64) ([]model.BookSummary, error) {
	out := []model.BookSummary{}
	if len(ids) == 0 {
		return out, nil
	}
	in := placeholders(len(ids))
	args := int64Args(ids)
	q := `SELECT b.id, b.library_id, b.kind, b.title, b.subtitle, b.series_id, s.name, b.series_index,
		b.cover_id, c.hash, c.width, c.height, c.color, b.status, b.added_at, b.updated_at, b.unit, b.volume
		FROM book b LEFT JOIN series s ON s.id = b.series_id LEFT JOIN cover c ON c.id = b.cover_id WHERE b.id IN (` + in + `)`
	qargs := args
	if userID > 0 {
		q += ` AND ` + member
		qargs = append(append([]any{}, args...), userID)
	}
	rows, err := m.db.QueryContext(ctx, q, qargs...)
	if err != nil {
		return nil, err
	}
	byID := map[int64]*model.BookSummary{}
	for rows.Next() {
		var b model.BookSummary
		var subtitle, sname, chash, color sql.NullString
		var sid, cid, cw, ch sql.NullInt64
		var sidx, vol sql.NullFloat64
		var added, updated int64
		if err := rows.Scan(&b.ID, &b.LibraryID, &b.Kind, &b.Title, &subtitle, &sid, &sname, &sidx, &cid, &chash, &cw, &ch, &color, &b.Status, &added, &updated, &b.Unit, &vol); err != nil {
			rows.Close()
			return nil, err
		}
		b.Subtitle = strp(subtitle)
		b.Volume = floatp(vol)
		if sid.Valid {
			b.Series = &model.SeriesRef{ID: sid.Int64, Name: sname.String, Index: floatp(sidx)}
		}
		if cid.Valid {
			b.Cover = covers.Ref(cid.Int64, chash.String, int(cw.Int64), int(ch.Int64), strp(color))
		}
		b.AddedAt, b.UpdatedAt = unix(added), unix(updated)
		b.Authors = []model.PersonRef{}
		b.Formats = []string{}
		byID[b.ID] = &b
	}
	rows.Close()
	if rows, err := m.db.QueryContext(ctx, `SELECT bp.book_id, p.id, p.name FROM book_person bp JOIN person p ON p.id = bp.person_id
		WHERE bp.role = 'author' AND bp.book_id IN (`+in+`) ORDER BY bp.position`, args...); err == nil {
		for rows.Next() {
			var bid int64
			var p model.PersonRef
			rows.Scan(&bid, &p.ID, &p.Name)
			p.Role = "author"
			if b := byID[bid]; b != nil {
				b.Authors = append(b.Authors, p)
			}
		}
		rows.Close()
	}
	if rows, err := m.db.QueryContext(ctx, `SELECT book_id, format FROM book_file WHERE status != 'missing' AND book_id IN (`+in+`) ORDER BY id`, args...); err == nil {
		for rows.Next() {
			var bid int64
			var f string
			rows.Scan(&bid, &f)
			if b := byID[bid]; b != nil && !contains(b.Formats, f) {
				b.Formats = append(b.Formats, f)
			}
		}
		rows.Close()
	}
	if userID > 0 {
		if rows, err := m.db.QueryContext(ctx, `SELECT book_id, percentage, finished, updated_at FROM read_progress WHERE user_id = ? AND book_id IN (`+in+`)`,
			append([]any{userID}, args...)...); err == nil {
			for rows.Next() {
				var bid, upd int64
				var p model.ProgressBrief
				rows.Scan(&bid, &p.Percentage, &p.Finished, &upd)
				p.UpdatedAt = time.UnixMilli(upd).UTC()
				if b := byID[bid]; b != nil {
					pp := p
					b.Progress = &pp
				}
			}
			rows.Close()
		}
	}
	for _, id := range ids {
		if b := byID[id]; b != nil {
			out = append(out, *b)
		}
	}
	return out, nil
}

// ---- book list ----

type BookQuery struct {
	Library, Kind, Series, Person, Tag, Genre, Collection, Status, Format, Sort, Order string
	Offset, Limit                                                                      int
}

func pageArgs(offset, limit int) (int, int) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}
	return offset, limit
}

type where struct {
	conds []string
	args  []any
}

func (w *where) add(cond string, args ...any) {
	w.conds = append(w.conds, cond)
	w.args = append(w.args, args...)
}

func (w *where) sql() string {
	if len(w.conds) == 0 {
		return "1=1"
	}
	return strings.Join(w.conds, " AND ")
}

func statusCond(status string, userID int64) (string, []any, error) {
	switch status {
	case "unread":
		return `NOT EXISTS (SELECT 1 FROM read_progress rp WHERE rp.book_id = b.id AND rp.user_id = ? AND (rp.finished = 1 OR rp.percentage > 0))`, []any{userID}, nil
	case "reading":
		return `EXISTS (SELECT 1 FROM read_progress rp WHERE rp.book_id = b.id AND rp.user_id = ? AND rp.finished = 0 AND rp.percentage > 0)`, []any{userID}, nil
	case "finished":
		return `EXISTS (SELECT 1 FROM read_progress rp WHERE rp.book_id = b.id AND rp.user_id = ? AND rp.finished = 1)`, []any{userID}, nil
	}
	return "", nil, model.Errorf(model.CodeBadRequest, "status 只能是 unread、reading 或 finished")
}

func personCond(v string) (string, []any) {
	if id, err := strconv.ParseInt(v, 10, 64); err == nil {
		return `EXISTS (SELECT 1 FROM book_person bp WHERE bp.book_id = b.id AND bp.person_id = ?)`, []any{id}
	}
	return `EXISTS (SELECT 1 FROM book_person bp JOIN person p ON p.id = bp.person_id WHERE bp.book_id = b.id AND p.name = ?)`, []any{v}
}

func tagCond(v string) (string, []any) {
	return `EXISTS (SELECT 1 FROM book_tag bt JOIN tag t ON t.id = bt.tag_id WHERE bt.book_id = b.id AND t.name = ?)`, []any{v}
}

func (m *Manager) Books(ctx context.Context, userID int64, q BookQuery) (*model.Paged[model.BookSummary], error) {
	offset, limit := pageArgs(q.Offset, q.Limit)
	w := &where{}
	w.add("b.deleted_at IS NULL")
	w.add(member, userID)
	if q.Library != "" {
		w.add("b.library_id = ?", q.Library)
	}
	if q.Kind != "" {
		w.add("b.kind = ?", q.Kind)
	}
	if q.Series != "" {
		w.add("b.series_id = ?", q.Series)
	}
	if q.Person != "" {
		c, a := personCond(q.Person)
		w.add(c, a...)
	}
	if q.Tag != "" {
		c, a := tagCond(q.Tag)
		w.add(c, a...)
	}
	if q.Genre != "" {
		w.add(`EXISTS (SELECT 1 FROM book_genre g WHERE g.book_id = b.id AND g.genre = ?)`, q.Genre)
	}
	if q.Format != "" {
		w.add(`EXISTS (SELECT 1 FROM book_file f WHERE f.book_id = b.id AND f.format = ?)`, q.Format)
	}
	if q.Status != "" {
		c, a, err := statusCond(q.Status, userID)
		if err != nil {
			return nil, err
		}
		w.add(c, a...)
	}
	orderBy := ""
	if q.Collection != "" {
		cid, err := strconv.ParseInt(q.Collection, 10, 64)
		if err != nil {
			return nil, model.Errorf(model.CodeBadRequest, "collection 需要是编号")
		}
		c, a, manual, err := m.collectionCond(ctx, userID, cid)
		if err != nil {
			return nil, err
		}
		w.add(c, a...)
		if manual && q.Sort == "" {
			orderBy = fmt.Sprintf(`(SELECT position FROM collection_item ci WHERE ci.collection_id = %d AND ci.book_id = b.id), b.id`, cid)
		}
	}
	desc := q.Order == "desc"
	if q.Order == "" {
		desc = q.Sort == "" || q.Sort == "added" || q.Sort == "updated" || q.Sort == "recent"
	}
	dir := "ASC"
	if desc {
		dir = "DESC"
	}
	join := ""
	var joinArgs []any
	if orderBy == "" {
		switch q.Sort {
		case "", "added":
			orderBy = "b.added_at " + dir + ", b.id " + dir
		case "title":
			orderBy = "b.sort_title " + dir + ", b.id"
		case "updated":
			orderBy = "b.updated_at " + dir + ", b.id " + dir
		case "recent":
			join = "LEFT JOIN read_progress rp0 ON rp0.book_id = b.id AND rp0.user_id = ?"
			joinArgs = []any{userID}
			orderBy = "rp0.updated_at IS NULL, rp0.updated_at " + dir + ", b.added_at DESC"
		case "series":
			join = "LEFT JOIN series s0 ON s0.id = b.series_id"
			orderBy = "s0.sort_name IS NULL, s0.sort_name " + dir + ", b.series_index " + dir + ", b.sort_title"
		default:
			return nil, model.Errorf(model.CodeBadRequest, "sort 只能是 added、title、updated、recent 或 series")
		}
	}
	var total int
	if err := m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM book b WHERE `+w.sql(), w.args...).Scan(&total); err != nil {
		return nil, err
	}
	args := append(append(joinArgs, w.args...), limit, offset)
	ids, err := collectIDs(m.db.QueryContext(ctx, `SELECT b.id FROM book b `+join+` WHERE `+w.sql()+` ORDER BY `+orderBy+` LIMIT ? OFFSET ?`, args...))
	if err != nil {
		return nil, err
	}
	items, err := m.Summaries(ctx, userID, ids)
	if err != nil {
		return nil, err
	}
	return &model.Paged[model.BookSummary]{Items: items, Total: total, Offset: offset, Limit: limit}, nil
}

// ---- book detail ----

var providerURL = map[string]string{
	"douban":      "https://book.douban.com/subject/%s/",
	"openlibrary": "https://openlibrary.org/works/%s",
	"googlebooks": "https://books.google.com/books?id=%s",
	"bangumi":     "https://bgm.tv/subject/%s",
	"anilist":     "https://anilist.co/manga/%s",
	"neodb":       "https://neodb.social/book/%s",
}

func (m *Manager) Book(ctx context.Context, userID, id int64) (*model.Book, error) {
	var b model.Book
	var desc, lang, pub, pubDate, isbn, errMsg, ratingSrc sql.NullString
	var pages, deleted sql.NullInt64
	var rating sql.NullFloat64
	var locked, root string
	err := m.db.QueryRowContext(ctx, `SELECT b.sort_title, b.description, b.language, b.publisher, b.published_date, b.isbn, b.page_count,
		b.reading_direction, b.locked_fields, b.error_message, b.deleted_at, l.root_path, b.rating, b.rating_source FROM book b JOIN library l ON l.id = b.library_id WHERE b.id = ?`, id).
		Scan(&b.SortTitle, &desc, &lang, &pub, &pubDate, &isbn, &pages, &b.ReadingDirection, &locked, &errMsg, &deleted, &root, &rating, &ratingSrc)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.Errorf(model.CodeNotFound, "未找到这本书")
	}
	if err != nil {
		return nil, err
	}
	sums, err := m.Summaries(ctx, userID, []int64{id})
	if err != nil || len(sums) == 0 {
		return nil, model.Errorf(model.CodeNotFound, "未找到这本书")
	}
	b.BookSummary = sums[0]
	b.Description, b.Language, b.Publisher, b.PublishedDate, b.ISBN = strp(desc), strp(lang), strp(pub), strp(pubDate), strp(isbn)
	b.PageCount = intp(pages)
	if rating.Valid {
		b.Rating = &rating.Float64
	}
	b.RatingSource = strp(ratingSrc)
	b.Genres = []string{}
	if rows, err := m.db.QueryContext(ctx, `SELECT genre FROM book_genre WHERE book_id = ?`, id); err == nil {
		have := map[string]bool{}
		for rows.Next() {
			var g string
			rows.Scan(&g)
			have[g] = true
		}
		rows.Close()
		for _, g := range metadata.GenreNames("") { // list order
			if have[g] {
				b.Genres = append(b.Genres, g)
			}
		}
	}
	b.LockedFields = jsonList(locked)
	b.ErrorMessage = strp(errMsg)
	b.DeletedAt = timep(deleted)
	b.People, b.Tags, b.Files, b.ExternalIDs, b.SourceLinks, b.Collections = []model.PersonRef{}, []string{}, []model.BookFile{}, []model.ExternalID{}, []model.SourceLink{}, []model.IDName{}

	if rows, err := m.db.QueryContext(ctx, `SELECT p.id, p.name, bp.role FROM book_person bp JOIN person p ON p.id = bp.person_id WHERE bp.book_id = ? ORDER BY bp.position`, id); err == nil {
		for rows.Next() {
			var p model.PersonRef
			rows.Scan(&p.ID, &p.Name, &p.Role)
			b.People = append(b.People, p)
		}
		rows.Close()
	}
	if rows, err := m.db.QueryContext(ctx, `SELECT t.name FROM book_tag bt JOIN tag t ON t.id = bt.tag_id WHERE bt.book_id = ? ORDER BY t.name`, id); err == nil {
		for rows.Next() {
			var t string
			rows.Scan(&t)
			b.Tags = append(b.Tags, t)
		}
		rows.Close()
	}
	files, err := m.files(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		bf := model.BookFile{ID: f.ID, Format: f.Format, Size: f.Size, Path: f.Path, PageCount: f.PageCount, Status: f.Status, ErrorMessage: f.ErrorMessage, Engine: "foliate"}
		if rel, err := filepath.Rel(root, f.Path); err == nil {
			bf.Path = rel
		}
		if ff := formats.ByID(f.Format); ff != nil {
			bf.Engine = string(ff.Engine)
		}
		b.Files = append(b.Files, bf)
	}
	if rows, err := m.db.QueryContext(ctx, `SELECT provider, value FROM external_id WHERE entity = 'book' AND entity_id = ? ORDER BY provider`, id); err == nil {
		for rows.Next() {
			var e model.ExternalID
			rows.Scan(&e.Provider, &e.Value)
			if f, ok := providerURL[e.Provider]; ok {
				u := fmt.Sprintf(f, e.Value)
				e.URL = &u
			}
			b.ExternalIDs = append(b.ExternalIDs, e)
		}
		rows.Close()
	}
	b.SourceLinks = m.sourceLinks(ctx, "book", id)
	if rows, err := m.db.QueryContext(ctx, `SELECT c.id, c.name FROM collection_item ci JOIN collection c ON c.id = ci.collection_id
		WHERE ci.book_id = ? AND (c.user_id = ? OR c.shared = 1) ORDER BY c.name`, id, userID); err == nil {
		for rows.Next() {
			var c model.IDName
			rows.Scan(&c.ID, &c.Name)
			b.Collections = append(b.Collections, c)
		}
		rows.Close()
	}
	return &b, nil
}

func (m *Manager) sourceLinks(ctx context.Context, entity string, id int64) []model.SourceLink {
	out := []model.SourceLink{}
	rows, err := m.db.QueryContext(ctx, `SELECT source_id, item_id, chapter_id, url FROM source_link WHERE entity = ? AND entity_id = ?`, entity, id)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var l model.SourceLink
		var ch string
		var u sql.NullString
		rows.Scan(&l.SourceID, &l.ItemID, &ch, &u)
		l.SourceName = l.SourceID
		if info, ok := m.sources.Info(ctx, l.SourceID); ok {
			l.SourceName = info.Name
		}
		if ch != "" {
			l.ChapterID = &ch
		}
		l.URL = strp(u)
		out = append(out, l)
	}
	return out
}

// FileRow is a book_file row (absolute path).
type FileRow struct {
	ID, BookID, LibraryID int64
	Path, Format, Status  string
	Size, Mtime           int64
	PageCount             *int
	ErrorMessage          *string
	PartialMD5            string
	MD5                   string // full MD5 when known ("" otherwise)
}

func (m *Manager) files(ctx context.Context, bookID int64) ([]FileRow, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT `+fileCols+` FROM book_file WHERE book_id = ? ORDER BY id`, bookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FileRow
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *f)
	}
	return out, rows.Err()
}

const fileCols = `id, book_id, library_id, path, format, status, size, mtime, page_count, error_message, partial_md5, COALESCE(md5, '')`

func scanFile(sc interface{ Scan(...any) error }) (*FileRow, error) {
	var f FileRow
	var pages sql.NullInt64
	var em sql.NullString
	if err := sc.Scan(&f.ID, &f.BookID, &f.LibraryID, &f.Path, &f.Format, &f.Status, &f.Size, &f.Mtime, &pages, &em, &f.PartialMD5, &f.MD5); err != nil {
		return nil, err
	}
	f.PageCount = intp(pages)
	f.ErrorMessage = strp(em)
	return &f, nil
}

// File returns one book file by id.
func (m *Manager) File(ctx context.Context, id int64) (*FileRow, error) {
	f, err := scanFile(m.db.QueryRowContext(ctx, `SELECT `+fileCols+` FROM book_file WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.Errorf(model.CodeNotFound, "没有这个文件")
	}
	return f, err
}

// ---- series ----

type SeriesQuery struct {
	Library, Kind, Person, Tag, Genre, Sort, Order string
	Offset, Limit                                  int
}

func (m *Manager) seriesSummaries(ctx context.Context, userID int64, ids []int64) ([]model.SeriesSummary, error) {
	out := []model.SeriesSummary{}
	if len(ids) == 0 {
		return out, nil
	}
	in := placeholders(len(ids))
	args := int64Args(ids)
	// with a user, everything is counted over the books in their library (a series shows only those)
	mb, ma := "", []any{}
	if userID > 0 {
		mb, ma = " AND "+member, []any{userID}
	}
	qargs := append(append([]any{}, ma...), ma...)
	qargs = append(append(qargs, userID), ma...)
	qargs = append(append(qargs, ma...), ma...)
	rows, err := m.db.QueryContext(ctx, `SELECT s.id, s.library_id, s.kind, s.name, s.status, s.updated_at,
		COALESCE(s.cover_id, (SELECT b.cover_id FROM book b WHERE b.series_id = s.id AND b.deleted_at IS NULL AND b.cover_id IS NOT NULL`+mb+` ORDER BY b.series_index, b.id LIMIT 1)),
		(SELECT COUNT(*) FROM book b WHERE b.series_id = s.id AND b.deleted_at IS NULL`+mb+`),
		(SELECT COUNT(*) FROM book b WHERE b.series_id = s.id AND b.deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM read_progress rp WHERE rp.book_id = b.id AND rp.user_id = ? AND rp.finished = 1)`+mb+`),
		(SELECT MAX(b.updated_at) FROM book b WHERE b.series_id = s.id AND b.deleted_at IS NULL`+mb+`),
		COALESCE((SELECT b.unit FROM book b WHERE b.series_id = s.id AND b.deleted_at IS NULL`+mb+` GROUP BY b.unit ORDER BY COUNT(*) DESC LIMIT 1), 'book')
		FROM series s WHERE s.id IN (`+in+`)`, append(qargs, args...)...)
	if err != nil {
		return nil, err
	}
	byID := map[int64]*model.SeriesSummary{}
	coverIDs := map[int64]int64{}
	for rows.Next() {
		var s model.SeriesSummary
		var updated int64
		var cover, bookUpdated sql.NullInt64
		if err := rows.Scan(&s.ID, &s.LibraryID, &s.Kind, &s.Name, &s.Status, &updated, &cover, &s.BookCount, &s.UnreadCount, &bookUpdated, &s.Unit); err != nil {
			rows.Close()
			return nil, err
		}
		if bookUpdated.Valid && bookUpdated.Int64 > updated {
			updated = bookUpdated.Int64
		}
		if userID > 0 && s.BookCount == 0 {
			continue // none of its books is in the user's library
		}
		s.UpdatedAt = unix(updated)
		s.Authors = []model.PersonRef{}
		if cover.Valid {
			coverIDs[s.ID] = cover.Int64
		}
		byID[s.ID] = &s
	}
	rows.Close()
	for sid, cid := range coverIDs {
		if c, err := m.covers.Get(ctx, cid); err == nil {
			byID[sid].Cover = covers.Ref(c.ID, c.Hash, c.Width, c.Height, c.Color)
		}
	}
	if rows, err := m.db.QueryContext(ctx, `SELECT DISTINCT b.series_id, p.id, p.name FROM book b JOIN book_person bp ON bp.book_id = b.id AND bp.role = 'author'
		JOIN person p ON p.id = bp.person_id WHERE b.deleted_at IS NULL`+mb+` AND b.series_id IN (`+in+`)`, append(append([]any{}, ma...), args...)...); err == nil {
		for rows.Next() {
			var sid int64
			var p model.PersonRef
			rows.Scan(&sid, &p.ID, &p.Name)
			p.Role = "author"
			if s := byID[sid]; s != nil && len(s.Authors) < 3 {
				s.Authors = append(s.Authors, p)
			}
		}
		rows.Close()
	}
	for _, id := range ids {
		if s := byID[id]; s != nil {
			out = append(out, *s)
		}
	}
	return out, nil
}

func (m *Manager) SeriesList(ctx context.Context, userID int64, q SeriesQuery) (*model.Paged[model.SeriesSummary], error) {
	offset, limit := pageArgs(q.Offset, q.Limit)
	w := &where{}
	w.add(`EXISTS (SELECT 1 FROM book b WHERE b.series_id = s.id AND b.deleted_at IS NULL AND `+member+`)`, userID)
	if q.Library != "" {
		w.add("s.library_id = ?", q.Library)
	}
	if q.Kind != "" {
		w.add("s.kind = ?", q.Kind)
	}
	if q.Person != "" {
		c, a := personCond(q.Person)
		w.add(`EXISTS (SELECT 1 FROM book b WHERE b.series_id = s.id AND b.deleted_at IS NULL AND `+member+` AND `+c+`)`, append([]any{userID}, a...)...)
	}
	if q.Tag != "" {
		c, a := tagCond(q.Tag)
		w.add(`(EXISTS (SELECT 1 FROM series_tag st JOIN tag t ON t.id = st.tag_id WHERE st.series_id = s.id AND t.name = ?) OR EXISTS (SELECT 1 FROM book b WHERE b.series_id = s.id AND `+c+`))`, append([]any{q.Tag}, a...)...)
	}
	if q.Genre != "" {
		w.add(`EXISTS (SELECT 1 FROM book b JOIN book_genre g ON g.book_id = b.id WHERE b.series_id = s.id AND b.deleted_at IS NULL AND `+member+` AND g.genre = ?)`, userID, q.Genre)
	}
	desc := q.Order == "desc" || (q.Order == "" && (q.Sort == "added" || q.Sort == "updated"))
	dir := "ASC"
	if desc {
		dir = "DESC"
	}
	var orderBy string
	switch q.Sort {
	case "", "name":
		orderBy = "s.sort_name " + dir
	case "added":
		orderBy = "s.created_at " + dir + ", s.id " + dir
	case "updated":
		orderBy = "(SELECT MAX(b.added_at) FROM book b WHERE b.series_id = s.id) " + dir
	default:
		return nil, model.Errorf(model.CodeBadRequest, "sort 只能是 name、added 或 updated")
	}
	var total int
	if err := m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM series s WHERE `+w.sql(), w.args...).Scan(&total); err != nil {
		return nil, err
	}
	ids, err := collectIDs(m.db.QueryContext(ctx, `SELECT s.id FROM series s WHERE `+w.sql()+` ORDER BY `+orderBy+` LIMIT ? OFFSET ?`, append(w.args, limit, offset)...))
	if err != nil {
		return nil, err
	}
	items, err := m.seriesSummaries(ctx, userID, ids)
	if err != nil {
		return nil, err
	}
	return &model.Paged[model.SeriesSummary]{Items: items, Total: total, Offset: offset, Limit: limit}, nil
}

func (m *Manager) Series(ctx context.Context, userID, id int64) (*model.Series, error) {
	sums, err := m.seriesSummaries(ctx, userID, []int64{id})
	if err != nil {
		return nil, err
	}
	if len(sums) == 0 {
		return nil, model.Errorf(model.CodeNotFound, "没有这个系列")
	}
	s := model.Series{SeriesSummary: sums[0]}
	var orig, desc sql.NullString
	var total sql.NullInt64
	var locked string
	if err := m.db.QueryRowContext(ctx, `SELECT sort_name, original_name, description, total_count, locked_fields FROM series WHERE id = ?`, id).
		Scan(&s.SortName, &orig, &desc, &total, &locked); err != nil {
		return nil, err
	}
	s.OriginalName, s.Description, s.TotalCount, s.LockedFields = strp(orig), strp(desc), intp(total), jsonList(locked)
	s.Tags = []string{}
	if rows, err := m.db.QueryContext(ctx, `SELECT t.name FROM series_tag st JOIN tag t ON t.id = st.tag_id WHERE st.series_id = ? ORDER BY t.name`, id); err == nil {
		for rows.Next() {
			var t string
			rows.Scan(&t)
			s.Tags = append(s.Tags, t)
		}
		rows.Close()
	}
	s.SourceLinks = m.sourceLinks(ctx, "series", id)
	ids, err := collectIDs(m.db.QueryContext(ctx, `SELECT b.id FROM book b WHERE b.series_id = ? AND b.deleted_at IS NULL AND `+member+`
		ORDER BY b.series_index IS NULL, b.series_index, b.sort_title`, id, userID))
	if err != nil {
		return nil, err
	}
	if s.Books, err = m.Summaries(ctx, userID, ids); err != nil {
		return nil, err
	}
	if s.Relations, err = m.seriesRelations(ctx, userID, id); err != nil {
		return nil, err
	}
	return &s, nil
}

// ---- people, tags ----

func (m *Manager) Persons(ctx context.Context, userID int64, role, q string, offset, limit int) (*model.Paged[model.PersonSummary], error) {
	offset, limit = pageArgs(offset, limit)
	w := &where{}
	w.add("b.deleted_at IS NULL")
	w.add(member, userID)
	if role != "" {
		w.add("bp.role = ?", role)
	}
	if q = strings.TrimSpace(q); q != "" {
		w.add("(p.name LIKE ? OR p.sort_name LIKE ?)", "%"+escapeLike(q)+"%", "%"+escapeLike(q)+"%")
	}
	base := `FROM person p JOIN book_person bp ON bp.person_id = p.id JOIN book b ON b.id = bp.book_id WHERE ` + w.sql()
	var total int
	if err := m.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT p.id) `+base, w.args...).Scan(&total); err != nil {
		return nil, err
	}
	rows, err := m.db.QueryContext(ctx, `SELECT p.id, p.name, COUNT(DISTINCT b.id), COALESCE(p.photo, '') != '', p.description `+base+` GROUP BY p.id ORDER BY p.sort_name LIMIT ? OFFSET ?`, append(w.args, limit, offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []model.PersonSummary{}
	for rows.Next() {
		var p model.PersonSummary
		var desc sql.NullString
		rows.Scan(&p.ID, &p.Name, &p.BookCount, &p.Photo, &desc)
		p.Description = strp(desc)
		items = append(items, p)
	}
	return &model.Paged[model.PersonSummary]{Items: items, Total: total, Offset: offset, Limit: limit}, nil
}

type Person struct {
	model.PersonSummary
	SortName     string   `json:"sortName"`
	OriginalName *string  `json:"originalName"`
	Roles        []string `json:"roles"`
}

// Person is the user's view of a person: not_found unless one of their books names them; roles and the book count
// are over their books.
func (m *Manager) Person(ctx context.Context, userID, id int64) (*Person, error) {
	if err := m.RequirePerson(ctx, userID, id); err != nil {
		return nil, err
	}
	var p Person
	var orig sql.NullString
	err := m.db.QueryRowContext(ctx, `SELECT id, name, sort_name, original_name FROM person WHERE id = ?`, id).Scan(&p.ID, &p.Name, &p.SortName, &orig)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.Errorf(model.CodeNotFound, "没有这个人")
	}
	if err != nil {
		return nil, err
	}
	p.OriginalName = strp(orig)
	p.Roles = []string{}
	rows, err := m.db.QueryContext(ctx, `SELECT DISTINCT bp.role FROM book_person bp JOIN book b ON b.id = bp.book_id WHERE bp.person_id = ? AND b.deleted_at IS NULL AND `+member, id, userID)
	if err == nil {
		for rows.Next() {
			var r string
			rows.Scan(&r)
			p.Roles = append(p.Roles, r)
		}
		rows.Close()
	}
	m.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT b.id) FROM book_person bp JOIN book b ON b.id = bp.book_id WHERE bp.person_id = ? AND b.deleted_at IS NULL AND `+member, id, userID).Scan(&p.BookCount)
	return &p, nil
}

type TagCount struct {
	Name      string `json:"name"`
	BookCount int    `json:"bookCount"`
}

func (m *Manager) Tags(ctx context.Context, userID int64) ([]TagCount, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT t.name, COUNT(DISTINCT b.id) FROM tag t JOIN book_tag bt ON bt.tag_id = t.id JOIN book b ON b.id = bt.book_id
		WHERE b.deleted_at IS NULL AND `+member+` GROUP BY t.id ORDER BY COUNT(DISTINCT b.id) DESC, t.name`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TagCount{}
	for rows.Next() {
		var t TagCount
		rows.Scan(&t.Name, &t.BookCount)
		out = append(out, t)
	}
	return out, nil
}

// ---- home, search ----

// batchWindow: books of one series added within this time of its latest one arrived together (one import).
const batchWindow = 6 * 60 * 60

// recentShelf is "Recently added" by work: newest first, a series once — as itself when it is a comic or when several of
// its books arrived together ("12 new chapters"), else as its book. Added = when the book joined the user's library.
func (m *Manager) recentShelf(ctx context.Context, userID int64, limit int) ([]model.ShelfItem, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT b.id, b.kind, b.series_id, ub.added_at FROM user_book ub JOIN book b ON b.id = ub.book_id
		WHERE ub.user_id = ? AND b.deleted_at IS NULL ORDER BY ub.added_at DESC, b.id DESC LIMIT 2000`, userID)
	if err != nil {
		return nil, err
	}
	type entry struct {
		book, series int64
		count        int
		unit         string
		at           int64
	}
	var picked []entry
	seen := map[int64]bool{}
	for rows.Next() && len(picked) < limit {
		var id, at int64
		var kind string
		var sid sql.NullInt64
		if err := rows.Scan(&id, &kind, &sid, &at); err != nil {
			rows.Close()
			return nil, err
		}
		if !sid.Valid {
			picked = append(picked, entry{book: id, at: at})
			continue
		}
		if seen[sid.Int64] {
			continue
		}
		seen[sid.Int64] = true
		picked = append(picked, entry{book: id, series: sid.Int64, at: at, unit: kind})
	}
	rows.Close()
	var bookIDs, seriesIDs []int64
	for i := range picked {
		e := &picked[i]
		if e.series != 0 {
			var unit sql.NullString
			m.db.QueryRowContext(ctx, `SELECT COUNT(*), MAX(b.unit) FROM user_book ub JOIN book b ON b.id = ub.book_id
				WHERE ub.user_id = ? AND b.series_id = ? AND b.deleted_at IS NULL AND ub.added_at >= ?`, userID, e.series, e.at-batchWindow).Scan(&e.count, &unit)
			if e.unit != string(model.KindComic) && e.count < 2 {
				e.series = 0 // one book of an ebook series: show the book
			} else {
				e.unit = unit.String
			}
		}
		if e.series != 0 {
			seriesIDs = append(seriesIDs, e.series)
		} else {
			bookIDs = append(bookIDs, e.book)
		}
	}
	books, err := m.Summaries(ctx, userID, bookIDs)
	if err != nil {
		return nil, err
	}
	series, err := m.seriesSummaries(ctx, userID, seriesIDs)
	if err != nil {
		return nil, err
	}
	bookBy := map[int64]*model.BookSummary{}
	for i := range books {
		bookBy[books[i].ID] = &books[i]
	}
	seriesBy := map[int64]*model.SeriesSummary{}
	for i := range series {
		seriesBy[series[i].ID] = &series[i]
	}
	out := []model.ShelfItem{}
	for _, e := range picked {
		it := model.ShelfItem{AddedAt: time.Unix(e.at, 0).UTC()}
		if e.series != 0 {
			if it.Series = seriesBy[e.series]; it.Series == nil {
				continue
			}
			it.NewCount, it.NewUnit = e.count, e.unit
		} else if it.Book = bookBy[e.book]; it.Book == nil {
			continue
		}
		out = append(out, it)
	}
	return out, nil
}

// Home: "Continue reading" lists books in the "Reading" state (started, not finished; same rule as status=reading).
func (m *Manager) Home(ctx context.Context, userID int64) (*model.Home, error) {
	h := &model.Home{}
	ids, err := collectIDs(m.db.QueryContext(ctx, `SELECT b.id FROM read_progress rp JOIN book b ON b.id = rp.book_id
		WHERE rp.user_id = ? AND rp.finished = 0 AND rp.percentage > 0 AND b.deleted_at IS NULL AND `+member+` ORDER BY rp.updated_at DESC LIMIT 20`, userID, userID))
	if err != nil {
		return nil, err
	}
	if h.ContinueReading, err = m.Summaries(ctx, userID, ids); err != nil {
		return nil, err
	}
	if h.Recent, err = m.recentShelf(ctx, userID, 20); err != nil {
		return nil, err
	}
	ids, err = collectIDs(m.db.QueryContext(ctx, `SELECT b.id FROM user_book ub JOIN book b ON b.id = ub.book_id WHERE ub.user_id = ? AND b.deleted_at IS NULL
		AND NOT (b.kind = 'comic' AND b.series_id IS NOT NULL) ORDER BY ub.added_at DESC, b.id DESC LIMIT 20`, userID))
	if err != nil {
		return nil, err
	}
	if h.RecentlyAdded, err = m.Summaries(ctx, userID, ids); err != nil {
		return nil, err
	}
	ids, err = collectIDs(m.db.QueryContext(ctx, `SELECT b.series_id FROM user_book ub JOIN book b ON b.id = ub.book_id WHERE ub.user_id = ? AND b.deleted_at IS NULL
		AND b.series_id IS NOT NULL GROUP BY b.series_id ORDER BY MAX(ub.added_at) DESC LIMIT 20`, userID))
	if err != nil {
		return nil, err
	}
	if h.RecentSeries, err = m.seriesSummaries(ctx, userID, ids); err != nil {
		return nil, err
	}
	if h.Libraries, err = m.LibrariesFor(ctx, userID); err != nil {
		return nil, err
	}
	return h, nil
}

func (m *Manager) Search(ctx context.Context, userID int64, q, library, kind string, limit int) (*model.SearchResult, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil, model.Errorf(model.CodeBadRequest, "请输入要搜索的内容")
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	clause, args := matchClause(q)
	w := &where{}
	w.add(clause, args...)
	w.add("b.deleted_at IS NULL")
	w.add(member, userID)
	if library != "" {
		w.add("b.library_id = ?", library)
	}
	if kind != "" {
		w.add("b.kind = ?", kind)
	}
	order := "b.sort_title"
	if strings.Contains(clause, "MATCH") {
		order = "bm25(book_fts, 10.0, 5.0, 6.0, 6.0, 3.0, 2.0, 2.0, 1.0, 4.0)"
	}
	ids, err := collectIDs(m.db.QueryContext(ctx, `SELECT b.id FROM book_fts JOIN book b ON b.id = book_fts.rowid WHERE `+w.sql()+` ORDER BY `+order+` LIMIT ?`, append(w.args, limit)...))
	if err != nil {
		return nil, fmt.Errorf("search %q: %w", q, err)
	}
	res := &model.SearchResult{}
	found, err := m.Summaries(ctx, userID, ids)
	if err != nil {
		return nil, err
	}
	// a chapter is found as its work: its series joins the series results, the chapter itself is not listed
	res.Books = []model.BookSummary{}
	var chapterSeries []int64
	for _, b := range found {
		if b.Unit == "chapter" && b.Series != nil {
			chapterSeries = append(chapterSeries, b.Series.ID)
			continue
		}
		res.Books = append(res.Books, b)
	}
	like := "%" + escapeLike(q) + "%"
	sw := &where{}
	sw.add(`EXISTS (SELECT 1 FROM book b WHERE b.series_id = s.id AND b.deleted_at IS NULL AND `+member+`)`, userID)
	sw.add(`(s.name LIKE ? OR s.sort_name LIKE ? OR s.original_name LIKE ? OR replace(s.sort_name, ' ', '') LIKE ?)`, like, like, like, like)
	if library != "" {
		sw.add("s.library_id = ?", library)
	}
	if kind != "" {
		sw.add("s.kind = ?", kind)
	}
	sids, err := collectIDs(m.db.QueryContext(ctx, `SELECT s.id FROM series s WHERE `+sw.sql()+` ORDER BY s.sort_name LIMIT ?`, append(sw.args, limit)...))
	if err != nil {
		return nil, err
	}
	seen := map[int64]bool{}
	for _, id := range sids {
		seen[id] = true
	}
	for _, id := range chapterSeries {
		if !seen[id] && len(sids) < limit {
			seen[id] = true
			sids = append(sids, id)
		}
	}
	if res.Series, err = m.seriesSummaries(ctx, userID, sids); err != nil {
		return nil, err
	}
	res.Persons = []model.PersonSummary{}
	rows, err := m.db.QueryContext(ctx, `SELECT p.id, p.name, COUNT(DISTINCT b.id), COALESCE(p.photo, '') != '', p.description FROM person p JOIN book_person bp ON bp.person_id = p.id JOIN book b ON b.id = bp.book_id
		WHERE b.deleted_at IS NULL AND `+member+` AND (p.name LIKE ? OR p.sort_name LIKE ? OR replace(p.sort_name, ' ', '') LIKE ?) GROUP BY p.id ORDER BY COUNT(DISTINCT b.id) DESC LIMIT ?`, userID, like, like, like, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p model.PersonSummary
		var desc sql.NullString
		rows.Scan(&p.ID, &p.Name, &p.BookCount, &p.Photo, &desc)
		p.Description = strp(desc)
		res.Persons = append(res.Persons, p)
	}
	return res, nil
}
