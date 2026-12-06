package library

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"bookhub/internal/formats"
	"bookhub/internal/model"
	"bookhub/internal/tasks"
)

// Personal libraries (docs/MULTIUSER.md): the store holds every book once; user_book is what each user added. Every
// user-facing read filters by it, so a user only lists, opens and searches their own books. Admin routes do not.

// member is the condition "book b is in the user's personal library" (one argument: the user id).
const member = `b.id IN (SELECT book_id FROM user_book WHERE user_id = ?)`

// workKey groups books into works: a series counts once, a book without one is its own work.
const workKey = `CASE WHEN b.series_id IS NULL THEN 'b' || b.id ELSE 's' || b.series_id END`

var errNoBook = model.Errorf(model.CodeNotFound, "未找到这本书")

// IsMember reports whether the book is in the user's library.
func (m *Manager) IsMember(ctx context.Context, userID, bookID int64) bool {
	var n int
	m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_book WHERE user_id = ? AND book_id = ?`, userID, bookID).Scan(&n)
	return n > 0
}

// RequireBook answers not_found for a book outside the user's library (the same answer as for a book that does not
// exist, so a non-member learns nothing).
func (m *Manager) RequireBook(ctx context.Context, userID, bookID int64) error {
	if !m.IsMember(ctx, userID, bookID) {
		return errNoBook
	}
	return nil
}

// RequireFile is RequireBook for a book file.
func (m *Manager) RequireFile(ctx context.Context, userID, fileID int64) error {
	var n int
	m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM book_file f JOIN user_book ub ON ub.book_id = f.book_id AND ub.user_id = ? WHERE f.id = ?`, userID, fileID).Scan(&n)
	if n == 0 {
		return model.Errorf(model.CodeNotFound, "没有这个文件")
	}
	return nil
}

// RequireSeries answers not_found for a series of which the user has no book.
func (m *Manager) RequireSeries(ctx context.Context, userID, seriesID int64) error {
	if !m.hasSeries(ctx, userID, seriesID) {
		return model.Errorf(model.CodeNotFound, "没有这个系列")
	}
	return nil
}

func (m *Manager) hasSeries(ctx context.Context, userID, seriesID int64) bool {
	var n int
	m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM book b JOIN user_book ub ON ub.book_id = b.id AND ub.user_id = ?
		WHERE b.series_id = ? AND b.deleted_at IS NULL`, userID, seriesID).Scan(&n)
	return n > 0
}

// RequirePerson answers not_found for a person without a book in the user's library.
func (m *Manager) RequirePerson(ctx context.Context, userID, personID int64) error {
	var n int
	m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM book_person bp JOIN book b ON b.id = bp.book_id AND b.deleted_at IS NULL
		JOIN user_book ub ON ub.book_id = b.id AND ub.user_id = ? WHERE bp.person_id = ?`, userID, personID).Scan(&n)
	if n == 0 {
		return model.Errorf(model.CodeNotFound, "没有这个人")
	}
	return nil
}

// RequireCover answers not_found for a cover that is not the cover of one of the user's books or series.
func (m *Manager) RequireCover(ctx context.Context, userID, coverID int64) error {
	var n int
	m.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM book b JOIN user_book ub ON ub.book_id = b.id AND ub.user_id = ? WHERE b.cover_id = ?)
		OR EXISTS (SELECT 1 FROM series s JOIN book b ON b.series_id = s.id JOIN user_book ub ON ub.book_id = b.id AND ub.user_id = ? WHERE s.cover_id = ?)`,
		userID, coverID, userID, coverID).Scan(&n)
	if n == 0 {
		return model.Errorf(model.CodeNotFound, "没有这个封面")
	}
	return nil
}

// ---- quota ----

func (m *Manager) quotaLimit(ctx context.Context, userID int64) (*int, error) {
	var limit sql.NullInt64
	err := m.db.QueryRowContext(ctx, `SELECT book_quota FROM user WHERE id = ?`, userID).Scan(&limit)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.Errorf(model.CodeNotFound, "没有这个用户")
	}
	if err != nil {
		return nil, err
	}
	if !limit.Valid {
		return nil, nil
	}
	n := int(limit.Int64)
	return &n, nil
}

// works counts the works of the user's library, plus the extra books (ids not yet added).
func (m *Manager) works(ctx context.Context, userID int64, extra []int64) (int, error) {
	cond := member
	args := []any{userID}
	if len(extra) > 0 {
		cond = "(" + member + " OR b.id IN (" + placeholders(len(extra)) + "))"
		args = append(args, int64Args(extra)...)
	}
	var n int
	err := m.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT `+workKey+`) FROM book b WHERE b.deleted_at IS NULL AND `+cond, args...).Scan(&n)
	return n, err
}

// Quota is the user's book quota and how much of it is used.
func (m *Manager) Quota(ctx context.Context, userID int64) (model.Quota, error) {
	limit, err := m.quotaLimit(ctx, userID)
	if err != nil {
		return model.Quota{}, err
	}
	used, err := m.works(ctx, userID, nil)
	return model.Quota{Limit: limit, Used: used}, err
}

func quotaError(limit int) error {
	return model.Errorf(model.CodeQuotaExceeded, "书库已满：最多 %d 部作品，可以先移除一些，或联系管理员", limit)
}

// checkQuota fails when adding the books would add works past the limit (adding volumes of a series the user
// already has adds no work, so it is allowed even at the limit).
func (m *Manager) checkQuota(ctx context.Context, userID int64, bookIDs []int64) error {
	limit, err := m.quotaLimit(ctx, userID)
	if err != nil || limit == nil {
		return err
	}
	used, err := m.works(ctx, userID, nil)
	if err != nil {
		return err
	}
	after, err := m.works(ctx, userID, bookIDs)
	if err != nil {
		return err
	}
	if after > used && after > *limit {
		log.Info("quota exceeded", "user", userID, "limit", *limit, "used", used, "after", after)
		return quotaError(*limit)
	}
	return nil
}

// CheckRoom implements tasks.Importer: a download of the item adds one work unless the user already has the series
// it was downloaded into before.
func (m *Manager) CheckRoom(ctx context.Context, userID int64, sourceID, itemID string) error {
	limit, err := m.quotaLimit(ctx, userID)
	if err != nil || limit == nil {
		return err
	}
	var sid int64
	m.db.QueryRowContext(ctx, `SELECT entity_id FROM source_link WHERE entity = 'series' AND source_id = ? AND item_id = ? LIMIT 1`, sourceID, itemID).Scan(&sid)
	if sid > 0 && m.hasSeries(ctx, userID, sid) {
		return nil
	}
	return m.NeedRoom(ctx, userID, 1)
}

// NeedRoom fails with quota_exceeded unless the user's library has room for n more works.
func (m *Manager) NeedRoom(ctx context.Context, userID int64, n int) error {
	limit, err := m.quotaLimit(ctx, userID)
	if err != nil || limit == nil {
		return err
	}
	used, err := m.works(ctx, userID, nil)
	if err != nil {
		return err
	}
	if used+n > *limit {
		log.Info("quota exceeded", "user", userID, "limit", *limit, "used", used, "adding", n)
		return quotaError(*limit)
	}
	return nil
}

// ---- adding and removing ----

// grant adds books to users' libraries without a quota check (imports the user asked for; scans for admins).
// The users are told with library.changed "added".
func (m *Manager) grant(ctx context.Context, userIDs []int64, bookIDs []int64) {
	if len(userIDs) == 0 || len(bookIDs) == 0 {
		return
	}
	now := time.Now().Unix()
	for _, u := range userIDs {
		var added []int64
		for _, b := range uniq(bookIDs) {
			res, err := m.db.ExecContext(ctx, `INSERT OR IGNORE INTO user_book (user_id, book_id, added_at) SELECT ?, id, ? FROM book WHERE id = ?`, u, now, b)
			if err != nil {
				log.Error("add to library failed", "user", u, "book", b, "err", err)
				continue
			}
			if n, _ := res.RowsAffected(); n > 0 {
				added = append(added, b)
			}
		}
		if len(added) > 0 {
			m.publishMembership(ctx, u, added, "added")
		}
	}
}

// admins lists the ids of admin users (a scan or the inbox adds its books to every admin's library).
func (m *Manager) admins(ctx context.Context) []int64 {
	ids, err := collectIDs(m.db.QueryContext(ctx, `SELECT id FROM user WHERE role = 'admin'`))
	if err != nil {
		log.Error("list admins failed", "err", err)
	}
	return ids
}

// owners is who gets the books a scan or import adds: the user who asked, or (0 = the system) every admin.
func (m *Manager) owners(ctx context.Context, userID int64) []int64 {
	if userID > 0 {
		return []int64{userID}
	}
	return m.admins(ctx)
}

// AddToLibrary implements tasks.Importer and POST /api/me/library for book ids: store books (not in the trash) join
// the user's library within the quota. Returns how many were new.
func (m *Manager) AddToLibrary(ctx context.Context, userID int64, bookIDs []int64) (int, error) {
	if len(bookIDs) == 0 {
		return 0, nil
	}
	ids, err := collectIDs(m.db.QueryContext(ctx, `SELECT b.id FROM book b WHERE b.deleted_at IS NULL AND b.id IN (`+placeholders(len(bookIDs))+`)
		AND NOT `+member, append(int64Args(bookIDs), userID)...))
	if err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		var n int
		m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM book b WHERE b.deleted_at IS NULL AND b.id IN (`+placeholders(len(bookIDs))+`)`, int64Args(bookIDs)...).Scan(&n)
		if n == 0 {
			return 0, errNoBook
		}
		return 0, nil // all already there
	}
	if err := m.checkQuota(ctx, userID, ids); err != nil {
		return 0, err
	}
	m.grant(ctx, []int64{userID}, ids)
	log.Info("added to library", "user", userID, "books", ids)
	return len(ids), nil
}

// AddSeriesToLibrary adds every store book of a series.
func (m *Manager) AddSeriesToLibrary(ctx context.Context, userID, seriesID int64) (int, error) {
	ids, err := collectIDs(m.db.QueryContext(ctx, `SELECT id FROM book WHERE series_id = ? AND deleted_at IS NULL`, seriesID))
	if err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, model.Errorf(model.CodeNotFound, "没有这个系列")
	}
	return m.AddToLibrary(ctx, userID, ids)
}

// RemoveFromLibrary takes books out of the user's library (the store, progress and annotations stay: adding a book
// back restores them). not_found when none of them was there.
func (m *Manager) RemoveFromLibrary(ctx context.Context, userID int64, bookIDs []int64) (int, error) {
	if len(bookIDs) == 0 {
		return 0, errNoBook
	}
	ids, err := collectIDs(m.db.QueryContext(ctx, `SELECT book_id FROM user_book WHERE user_id = ? AND book_id IN (`+placeholders(len(bookIDs))+`)`,
		append([]any{userID}, int64Args(bookIDs)...)...))
	if err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, errNoBook
	}
	// announce first: the event's audience is computed from the memberships about to go
	m.publishMembership(ctx, userID, ids, "removed")
	if _, err := m.db.ExecContext(ctx, `DELETE FROM user_book WHERE user_id = ? AND book_id IN (`+placeholders(len(ids))+`)`, append([]any{userID}, int64Args(ids)...)...); err != nil {
		return 0, err
	}
	log.Info("removed from library", "user", userID, "books", ids)
	return len(ids), nil
}

// RemoveSeriesFromLibrary removes every book of a series from the user's library.
func (m *Manager) RemoveSeriesFromLibrary(ctx context.Context, userID, seriesID int64) (int, error) {
	ids, err := collectIDs(m.db.QueryContext(ctx, `SELECT book_id FROM user_book ub JOIN book b ON b.id = ub.book_id WHERE ub.user_id = ? AND b.series_id = ?`, userID, seriesID))
	if err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, model.Errorf(model.CodeNotFound, "没有这个系列")
	}
	return m.RemoveFromLibrary(ctx, userID, ids)
}

// ---- store matches ("already on the server") ----

// StoreMatch implements tasks.Importer: the store book an item stands for (source link, then MD5, then ISBN) and the
// series downloaded from it. Not per user: SplitMatch says whether it is in the caller's library.
func (m *Manager) StoreMatch(ctx context.Context, it *model.SourceItem) *model.InLibrary {
	var bid, sid int64
	m.db.QueryRowContext(ctx, `SELECT sl.entity_id FROM source_link sl JOIN book b ON b.id = sl.entity_id AND b.deleted_at IS NULL
		WHERE sl.entity = 'book' AND sl.source_id = ? AND sl.item_id = ? AND sl.chapter_id = '' LIMIT 1`, it.SourceID, it.ID).Scan(&bid)
	m.db.QueryRowContext(ctx, `SELECT entity_id FROM source_link WHERE entity = 'series' AND source_id = ? AND item_id = ? LIMIT 1`, it.SourceID, it.ID).Scan(&sid)
	if bid == 0 && it.MD5 != "" {
		m.db.QueryRowContext(ctx, `SELECT f.book_id FROM book_file f JOIN book b ON b.id = f.book_id WHERE f.md5 = ? AND b.deleted_at IS NULL LIMIT 1`, strings.ToLower(it.MD5)).Scan(&bid)
	}
	if bid == 0 && it.ISBN != "" {
		if isbn := formats.CleanISBN(it.ISBN); isbn != "" {
			m.db.QueryRowContext(ctx, `SELECT id FROM book WHERE isbn = ? AND deleted_at IS NULL LIMIT 1`, isbn).Scan(&bid)
		}
	}
	if bid == 0 && sid == 0 {
		return nil
	}
	out := &model.InLibrary{}
	if bid > 0 {
		out.BookID = &bid
	}
	if sid > 0 {
		out.SeriesID = &sid
	}
	return out
}

// StoreChapter implements tasks.Importer: the store book holding a downloaded chapter (0 = none).
func (m *Manager) StoreChapter(ctx context.Context, sourceID, itemID, chapterID string) int64 {
	var id int64
	m.db.QueryRowContext(ctx, `SELECT sl.entity_id FROM source_link sl JOIN book b ON b.id = sl.entity_id AND b.deleted_at IS NULL
		WHERE sl.entity = 'book' AND sl.source_id = ? AND sl.item_id = ? AND sl.chapter_id = ? LIMIT 1`, sourceID, itemID, chapterID).Scan(&id)
	return id
}

// ChapterBook returns the book holding a downloaded chapter when it is in the user's library (0 = not there).
func (m *Manager) ChapterBook(ctx context.Context, userID int64, sourceID, itemID, chapterID string) int64 {
	if id := m.StoreChapter(ctx, sourceID, itemID, chapterID); id > 0 && m.IsMember(ctx, userID, id) {
		return id
	}
	return 0
}

// SplitMatch turns a store match into what the caller sees: inLibrary when the book (or a book of the series) is in
// their library, else inStore with the title for the add button. nil, nil for no match.
func (m *Manager) SplitMatch(ctx context.Context, userID int64, mt *model.InLibrary) (*model.InLibrary, *model.InStore) {
	if mt == nil {
		return nil, nil
	}
	lib := &model.InLibrary{}
	if mt.BookID != nil && m.IsMember(ctx, userID, *mt.BookID) {
		lib.BookID = mt.BookID
	}
	if mt.SeriesID != nil && m.hasSeries(ctx, userID, *mt.SeriesID) {
		lib.SeriesID = mt.SeriesID
	}
	if lib.BookID != nil || lib.SeriesID != nil {
		return lib, nil
	}
	st := &model.InStore{BookID: mt.BookID, SeriesID: mt.SeriesID}
	if mt.BookID != nil {
		m.db.QueryRowContext(ctx, `SELECT title FROM book WHERE id = ?`, *mt.BookID).Scan(&st.Title)
	} else {
		m.db.QueryRowContext(ctx, `SELECT name FROM series WHERE id = ?`, *mt.SeriesID).Scan(&st.Title)
	}
	return nil, st
}

// ---- events (docs/MULTIUSER.md §1 Privacy) ----

// publishChanged sends library.changed to the admins in full and to every other user who has some of the books (or a
// book of the series) with only those ids. Call it while the memberships still exist (before a purge).
func (m *Manager) publishChanged(ctx context.Context, libID int64, bookIDs, seriesIDs []int64, change string) {
	bookIDs, seriesIDs = uniq(bookIDs), uniq(seriesIDs)
	if len(bookIDs) == 0 && len(seriesIDs) == 0 {
		return
	}
	ev := func(books, series []int64) model.Event {
		return model.Event{Type: "library.changed", Data: map[string]any{"libraryId": libID, "bookIds": books, "seriesIds": series, "change": change}}
	}
	m.hub.PublishTo(tasks.To(true), ev(bookIDs, seriesIDs))
	type sets struct{ books, series []int64 }
	per := map[int64]*sets{}
	at := func(u int64) *sets {
		if per[u] == nil {
			per[u] = &sets{books: []int64{}, series: []int64{}}
		}
		return per[u]
	}
	if len(bookIDs) > 0 {
		rows, err := m.db.QueryContext(ctx, `SELECT ub.user_id, ub.book_id FROM user_book ub JOIN user u ON u.id = ub.user_id AND u.role != 'admin'
			WHERE ub.book_id IN (`+placeholders(len(bookIDs))+`)`, int64Args(bookIDs)...)
		if err == nil {
			for rows.Next() {
				var u, b int64
				rows.Scan(&u, &b)
				at(u).books = append(at(u).books, b)
			}
			rows.Close()
		}
	}
	if len(seriesIDs) > 0 {
		rows, err := m.db.QueryContext(ctx, `SELECT DISTINCT ub.user_id, b.series_id FROM user_book ub JOIN user u ON u.id = ub.user_id AND u.role != 'admin'
			JOIN book b ON b.id = ub.book_id WHERE b.series_id IN (`+placeholders(len(seriesIDs))+`)`, int64Args(seriesIDs)...)
		if err == nil {
			for rows.Next() {
				var u, s int64
				rows.Scan(&u, &s)
				at(u).series = append(at(u).series, s)
			}
			rows.Close()
		}
	}
	for u, s := range per {
		m.hub.PublishTo(tasks.To(false, u), ev(s.books, s.series))
	}
}

// publishMembership tells one user that books joined or left their library (library.changed, one event per folder
// library).
func (m *Manager) publishMembership(ctx context.Context, userID int64, bookIDs []int64, change string) {
	rows, err := m.db.QueryContext(ctx, `SELECT id, library_id, series_id FROM book WHERE id IN (`+placeholders(len(bookIDs))+`)`, int64Args(bookIDs)...)
	if err != nil {
		log.Warn("membership event", "err", err)
		return
	}
	type sets struct{ books, series []int64 }
	by := map[int64]*sets{}
	for rows.Next() {
		var id, lib int64
		var sid sql.NullInt64
		rows.Scan(&id, &lib, &sid)
		if by[lib] == nil {
			by[lib] = &sets{books: []int64{}, series: []int64{}}
		}
		by[lib].books = append(by[lib].books, id)
		if sid.Valid {
			by[lib].series = append(by[lib].series, sid.Int64)
		}
	}
	rows.Close()
	for lib, s := range by {
		m.hub.PublishTo(tasks.To(false, userID), model.Event{Type: "library.changed",
			Data: map[string]any{"libraryId": lib, "bookIds": s.books, "seriesIds": uniq(s.series), "change": change}})
	}
}

// publishIngestTo: ingest.changed goes to the admins (the whole queue) and to the item's user (their own items).
func (m *Manager) publishIngestTo(ctx context.Context, owner int64, itemID any) {
	var n int
	m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ingest_item WHERE status = 'pending'`).Scan(&n)
	m.hub.PublishTo(tasks.To(true), model.Event{Type: "ingest.changed", Data: map[string]any{"pending": n, "itemId": itemID}})
	if owner > 0 && !m.isAdmin(ctx, owner) {
		m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ingest_item WHERE status = 'pending' AND user_id = ?`, owner).Scan(&n)
		m.hub.PublishTo(tasks.To(false, owner), model.Event{Type: "ingest.changed", Data: map[string]any{"pending": n, "itemId": itemID}})
	}
}

func (m *Manager) isAdmin(ctx context.Context, userID int64) bool {
	var role string
	m.db.QueryRowContext(ctx, `SELECT role FROM user WHERE id = ?`, userID).Scan(&role)
	return role == "admin"
}

// LibrariesFor is the folder libraries as a user sees them: book and series counts over the user's books (the store
// counts are for admin routes).
func (m *Manager) LibrariesFor(ctx context.Context, userID int64) ([]model.Library, error) {
	libs, err := m.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	for i := range libs {
		m.countFor(ctx, userID, &libs[i])
	}
	return libs, nil
}

// LibraryFor is Library with the user's counts.
func (m *Manager) LibraryFor(ctx context.Context, userID, id int64) (*model.Library, error) {
	l, err := m.Library(ctx, id)
	if err != nil {
		return nil, err
	}
	m.countFor(ctx, userID, l)
	return l, nil
}

func (m *Manager) countFor(ctx context.Context, userID int64, l *model.Library) {
	m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM book b WHERE b.library_id = ? AND b.deleted_at IS NULL AND `+member, l.ID, userID).Scan(&l.BookCount)
	m.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT b.series_id) FROM book b WHERE b.library_id = ? AND b.deleted_at IS NULL AND b.series_id IS NOT NULL AND `+member,
		l.ID, userID).Scan(&l.SeriesCount)
}
