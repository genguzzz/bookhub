package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"bookhub/internal/covers"
	"bookhub/internal/formats"
	"bookhub/internal/metadata"
	"bookhub/internal/model"
	"bookhub/internal/tasks"
)

// BookPatch is PATCH /api/books/{id}. raw (the decoded body keys) tells which fields were sent, so
// null clears a field.
type BookPatch struct {
	Title            *string   `json:"title"`
	Subtitle         *string   `json:"subtitle"`
	SortTitle        *string   `json:"sortTitle"`
	Description      *string   `json:"description"`
	Language         *string   `json:"language"`
	Publisher        *string   `json:"publisher"`
	PublishedDate    *string   `json:"publishedDate"`
	ISBN             *string   `json:"isbn"`
	ReadingDirection *string   `json:"readingDirection"`
	SeriesID         *int64    `json:"seriesId"`
	SeriesName       *string   `json:"seriesName"`
	SeriesIndex      *float64  `json:"seriesIndex"`
	Authors          *[]string `json:"authors"`
	People           *[]struct {
		Name string `json:"name"`
		Role string `json:"role"`
	} `json:"people"`
	Tags         *[]string `json:"tags"`
	LockedFields *[]string `json:"lockedFields"`
}

var lockable = []string{"title", "subtitle", "sortTitle", "description", "language", "publisher", "publishedDate", "isbn", "readingDirection", "series", "authors", "tags", "cover"}

func (m *Manager) UpdateBook(ctx context.Context, userID, id int64, p BookPatch, raw map[string]json.RawMessage) (*model.Book, error) {
	var libID int64
	var kind, lockedJSON string
	err := m.db.QueryRowContext(ctx, `SELECT library_id, kind, locked_fields FROM book WHERE id = ?`, id).Scan(&libID, &kind, &lockedJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.Errorf(model.CodeNotFound, "未找到这本书")
	}
	if err != nil {
		return nil, err
	}
	locked := jsonList(lockedJSON)
	has := func(k string) bool { _, ok := raw[k]; return ok }
	lock := func(f string) {
		if !contains(locked, f) {
			locked = append(locked, f)
		}
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	str := func(key, col string, v *string, required bool) error {
		if !has(key) {
			return nil
		}
		if required && (v == nil || strings.TrimSpace(*v) == "") {
			return model.Errorf(model.CodeBadRequest, "%s 不能为空", key)
		}
		var val any
		if v != nil {
			val = nullStr(*v)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE book SET `+col+` = ? WHERE id = ?`, val, id); err != nil {
			return err
		}
		lock(key)
		return nil
	}
	if err := str("title", "title", p.Title, true); err != nil {
		return nil, err
	}
	if has("title") && !has("sortTitle") && !contains(locked, "sortTitle") {
		tx.ExecContext(ctx, `UPDATE book SET sort_title = ? WHERE id = ?`, sortKey(*p.Title), id)
	}
	if err := str("sortTitle", "sort_title", p.SortTitle, true); err != nil {
		return nil, err
	}
	for _, f := range []struct {
		key, col string
		v        *string
	}{{"subtitle", "subtitle", p.Subtitle}, {"description", "description", p.Description}, {"language", "language", p.Language},
		{"publisher", "publisher", p.Publisher}, {"publishedDate", "published_date", p.PublishedDate}} {
		if err := str(f.key, f.col, f.v, false); err != nil {
			return nil, err
		}
	}
	if has("isbn") {
		v := ""
		if p.ISBN != nil {
			v = formats.CleanISBN(*p.ISBN)
			if v == "" && strings.TrimSpace(*p.ISBN) != "" {
				return nil, model.Errorf(model.CodeBadRequest, "ISBN 格式不正确")
			}
		}
		tx.ExecContext(ctx, `UPDATE book SET isbn = ? WHERE id = ?`, nullStr(v), id)
		if v != "" {
			setExternalID(ctx, tx, "book", id, "isbn", v)
		} else {
			tx.ExecContext(ctx, `DELETE FROM external_id WHERE entity = 'book' AND entity_id = ? AND provider = 'isbn'`, id)
		}
		lock("isbn")
	}
	if has("readingDirection") {
		if p.ReadingDirection == nil || (*p.ReadingDirection != "ltr" && *p.ReadingDirection != "rtl") {
			return nil, model.Errorf(model.CodeBadRequest, "readingDirection 只能是 ltr 或 rtl")
		}
		tx.ExecContext(ctx, `UPDATE book SET reading_direction = ? WHERE id = ?`, *p.ReadingDirection, id)
		lock("readingDirection")
	}
	if has("seriesId") || has("seriesName") || has("seriesIndex") {
		if has("seriesId") || has("seriesName") {
			var sid any
			switch {
			case p.SeriesID != nil:
				var n int
				tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM series WHERE id = ? AND library_id = ?`, *p.SeriesID, libID).Scan(&n)
				if n == 0 {
					return nil, model.Errorf(model.CodeBadRequest, "系列不存在或不在同一书库")
				}
				sid = *p.SeriesID
			case p.SeriesName != nil && strings.TrimSpace(*p.SeriesName) != "":
				id2, err := m.ensureSeries(ctx, tx, libID, model.Kind(kind), *p.SeriesName)
				if err != nil {
					return nil, err
				}
				sid = id2
			}
			tx.ExecContext(ctx, `UPDATE book SET series_id = ? WHERE id = ?`, sid, id)
		}
		if has("seriesIndex") {
			var idx any
			if p.SeriesIndex != nil {
				idx = *p.SeriesIndex
			}
			tx.ExecContext(ctx, `UPDATE book SET series_index = ? WHERE id = ?`, idx, id)
		}
		lock("series")
	}
	if has("authors") || has("people") {
		var authors []string
		var others []model.PersonRef
		if p.People != nil {
			for _, pp := range *p.People {
				if pp.Role == "author" {
					authors = append(authors, pp.Name)
				} else {
					others = append(others, model.PersonRef{Name: pp.Name, Role: pp.Role})
				}
			}
		} else {
			// keep the non-author people when only authors are sent
			rows, err := tx.QueryContext(ctx, `SELECT p.name, bp.role FROM book_person bp JOIN person p ON p.id = bp.person_id WHERE bp.book_id = ? AND bp.role != 'author' ORDER BY bp.position`, id)
			if err == nil {
				for rows.Next() {
					var pr model.PersonRef
					rows.Scan(&pr.Name, &pr.Role)
					others = append(others, pr)
				}
				rows.Close()
			}
		}
		if p.Authors != nil {
			authors = *p.Authors
		}
		if err := setPeople(ctx, tx, id, authors, others); err != nil {
			return nil, err
		}
		lock("authors")
	}
	if has("tags") {
		var tags []string
		if p.Tags != nil {
			tags = *p.Tags
		}
		if err := setTags(ctx, tx, id, tags); err != nil {
			return nil, err
		}
		lock("tags")
	}
	if has("lockedFields") {
		locked = []string{}
		if p.LockedFields != nil {
			for _, f := range *p.LockedFields {
				if !contains(lockable, f) {
					return nil, model.Errorf(model.CodeBadRequest, "不能锁定字段：%s", f)
				}
				locked = append(locked, f)
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE book SET locked_fields = ?, updated_at = ? WHERE id = ?`, toJSON(locked), time.Now().Unix(), id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if err := m.Index(ctx, id); err != nil {
		return nil, err
	}
	m.publishBook(ctx, id, "updated")
	if userID == 0 {
		return nil, nil
	}
	return m.Book(ctx, userID, id)
}

func (m *Manager) publishBook(ctx context.Context, id int64, change string) {
	var lib int64
	var sid sql.NullInt64
	m.db.QueryRowContext(ctx, `SELECT library_id, series_id FROM book WHERE id = ?`, id).Scan(&lib, &sid)
	series := []int64{}
	if sid.Valid {
		series = append(series, sid.Int64)
	}
	m.hub.Publish(0, model.Event{Type: "library.changed", Data: map[string]any{"libraryId": lib, "bookIds": []int64{id}, "seriesIds": series, "change": change}})
}

// DeleteBook moves a book to the trash, or (files=true) deletes it and its files from disk.
func (m *Manager) DeleteBook(ctx context.Context, id int64, files bool) error {
	if err := m.bookExists(ctx, id); err != nil {
		return err
	}
	if !files {
		now := time.Now().Unix()
		if _, err := m.db.ExecContext(ctx, `UPDATE book SET deleted_at = ?, updated_at = ? WHERE id = ?`, now, now, id); err != nil {
			return err
		}
		m.Index(ctx, id)
		m.publishBook(ctx, id, "removed")
		return nil
	}
	return m.purge(ctx, id, true)
}

// purge removes a book from the DB; deleteFiles also removes its files from disk.
func (m *Manager) purge(ctx context.Context, id int64, deleteFiles bool) error {
	fs, err := m.files(ctx, id)
	if err != nil {
		return err
	}
	if deleteFiles && len(fs) > 0 {
		st, err := m.storageOf(ctx, &fs[0])
		if err != nil {
			return err
		}
		for _, f := range fs {
			if err := st.remove(ctx, f.Path); err != nil {
				var ue *model.UserError
				if errors.As(err, &ue) {
					return err
				}
				return model.Errorf(model.CodeInternal, "未能删除文件：%s", f.Path).Wrap(err)
			}
			if st.kind() == StorageOpenList {
				m.dropCached(f)
			}
			log.Info("file deleted", "path", f.Path, "book", id, "storage", st.kind())
		}
	}
	m.publishBook(ctx, id, "removed")
	for _, q := range []string{`DELETE FROM book_fts WHERE rowid = ?`, `DELETE FROM source_link WHERE entity = 'book' AND entity_id = ?`,
		`DELETE FROM external_id WHERE entity = 'book' AND entity_id = ?`, `DELETE FROM book WHERE id = ?`} {
		if _, err := m.db.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	return nil
}

type TrashItem struct {
	model.BookSummary
	DeletedAt time.Time `json:"deletedAt"`
}

func (m *Manager) Trash(ctx context.Context, userID int64, offset, limit int) (*model.Paged[TrashItem], error) {
	offset, limit = pageArgs(offset, limit)
	var total int
	m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM book WHERE deleted_at IS NOT NULL`).Scan(&total)
	rows, err := m.db.QueryContext(ctx, `SELECT id, deleted_at FROM book WHERE deleted_at IS NOT NULL ORDER BY deleted_at DESC, id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, err
	}
	var ids []int64
	del := map[int64]int64{}
	for rows.Next() {
		var id, d int64
		rows.Scan(&id, &d)
		ids = append(ids, id)
		del[id] = d
	}
	rows.Close()
	sums, err := m.Summaries(ctx, userID, ids)
	if err != nil {
		return nil, err
	}
	items := []TrashItem{}
	for _, s := range sums {
		items = append(items, TrashItem{BookSummary: s, DeletedAt: unix(del[s.ID])})
	}
	return &model.Paged[TrashItem]{Items: items, Total: total, Offset: offset, Limit: limit}, nil
}

func (m *Manager) Restore(ctx context.Context, userID, id int64) (*model.BookSummary, error) {
	res, err := m.db.ExecContext(ctx, `UPDATE book SET deleted_at = NULL, updated_at = ? WHERE id = ? AND deleted_at IS NOT NULL`, time.Now().Unix(), id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, model.Errorf(model.CodeNotFound, "回收站里没有这本书")
	}
	m.Index(ctx, id)
	m.publishBook(ctx, id, "added")
	s, err := m.Summaries(ctx, userID, []int64{id})
	if err != nil || len(s) == 0 {
		return nil, err
	}
	return &s[0], nil
}

// PurgeTrash deletes trashed books from the DB (all when ids is empty). Files of books the user
// trashed are deleted from disk; books whose files are already missing just disappear.
func (m *Manager) PurgeTrash(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		var err error
		if ids, err = collectIDs(m.db.QueryContext(ctx, `SELECT id FROM book WHERE deleted_at IS NOT NULL`)); err != nil {
			return err
		}
	}
	for _, id := range ids {
		var status string
		var deleted sql.NullInt64
		if err := m.db.QueryRowContext(ctx, `SELECT status, deleted_at FROM book WHERE id = ?`, id).Scan(&status, &deleted); err != nil || !deleted.Valid {
			continue
		}
		if err := m.purge(ctx, id, status != "missing"); err != nil {
			return err
		}
	}
	return nil
}

// ---- covers ----

// SetCover stores an uploaded / client-rendered / downloaded image as the book's cover. Uploads lock
// the cover; a client-rendered cover (PDF page 1) only fills a missing one.
func (m *Manager) SetCover(ctx context.Context, bookID int64, data []byte, source string) (*model.CoverRef, error) {
	var cover sql.NullInt64
	var locked string
	if err := m.db.QueryRowContext(ctx, `SELECT cover_id, locked_fields FROM book WHERE id = ?`, bookID).Scan(&cover, &locked); err != nil {
		return nil, model.Errorf(model.CodeNotFound, "未找到这本书")
	}
	if len(data) > 16<<20 {
		return nil, model.Errorf(model.CodeTooLarge, "封面图片太大（最多 16 MB）")
	}
	if source == "client" && cover.Valid {
		c, err := m.covers.Get(ctx, cover.Int64)
		if err != nil {
			return nil, err
		}
		return coverRefOf(c), nil
	}
	id, err := m.covers.Save(ctx, data, "", source)
	if err != nil {
		return nil, err
	}
	lk := jsonList(locked)
	if source != "client" && !contains(lk, "cover") {
		lk = append(lk, "cover")
	}
	if _, err := m.db.ExecContext(ctx, `UPDATE book SET cover_id = ?, locked_fields = ?, updated_at = ? WHERE id = ?`, id, toJSON(lk), time.Now().Unix(), bookID); err != nil {
		return nil, err
	}
	m.publishBook(ctx, bookID, "updated")
	c, err := m.covers.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	return coverRefOf(c), nil
}

func (m *Manager) SetCoverURL(ctx context.Context, bookID int64, u string) (*model.CoverRef, error) {
	data, err := m.httpGet(ctx, "", u)
	if err != nil {
		return nil, model.Errorf(model.CodeBadRequest, "未能下载封面：%v", err).Wrap(err)
	}
	return m.SetCover(ctx, bookID, data, "upload")
}

// ResetCover goes back to the embedded cover (or none) and unlocks the field.
func (m *Manager) ResetCover(ctx context.Context, bookID int64) error {
	fs, err := m.files(ctx, bookID)
	if err != nil {
		return err
	}
	var locked string
	if err := m.db.QueryRowContext(ctx, `SELECT locked_fields FROM book WHERE id = ?`, bookID).Scan(&locked); err != nil {
		return model.Errorf(model.CodeNotFound, "未找到这本书")
	}
	var cid any
	for _, f := range fs {
		ff := formats.ByID(f.Format)
		if ff == nil || f.Status != "ok" {
			continue
		}
		if id := m.findCover(ctx, candidate{path: f.Path, folder: f.Format == "folder"}, ff); id > 0 {
			cid = id
			break
		}
	}
	lk := []string{}
	for _, f := range jsonList(locked) {
		if f != "cover" {
			lk = append(lk, f)
		}
	}
	if _, err := m.db.ExecContext(ctx, `UPDATE book SET cover_id = ?, locked_fields = ?, updated_at = ? WHERE id = ?`, cid, toJSON(lk), time.Now().Unix(), bookID); err != nil {
		return err
	}
	m.publishBook(ctx, bookID, "updated")
	return nil
}

// ---- series ----

type SeriesPatch struct {
	Name         *string   `json:"name"`
	SortName     *string   `json:"sortName"`
	OriginalName *string   `json:"originalName"`
	Description  *string   `json:"description"`
	Status       *string   `json:"status"`
	TotalCount   *int      `json:"totalCount"`
	Tags         *[]string `json:"tags"`
	LockedFields *[]string `json:"lockedFields"`
}

func (m *Manager) UpdateSeries(ctx context.Context, userID, id int64, p SeriesPatch, raw map[string]json.RawMessage) (*model.Series, error) {
	var libID int64
	var lockedJSON string
	if err := m.db.QueryRowContext(ctx, `SELECT library_id, locked_fields FROM series WHERE id = ?`, id).Scan(&libID, &lockedJSON); err != nil {
		return nil, model.Errorf(model.CodeNotFound, "没有这个系列")
	}
	locked := jsonList(lockedJSON)
	has := func(k string) bool { _, ok := raw[k]; return ok }
	lock := func(f string) {
		if !contains(locked, f) {
			locked = append(locked, f)
		}
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if has("name") {
		if p.Name == nil || strings.TrimSpace(*p.Name) == "" {
			return nil, model.Errorf(model.CodeBadRequest, "系列名称不能为空")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE series SET name = ? WHERE id = ?`, strings.TrimSpace(*p.Name), id); err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return nil, model.Errorf(model.CodeConflict, "同一书库里已有同名系列")
			}
			return nil, err
		}
		if !has("sortName") {
			tx.ExecContext(ctx, `UPDATE series SET sort_name = ? WHERE id = ?`, sortKey(*p.Name), id)
		}
		lock("name")
	}
	for _, f := range []struct {
		key, col string
		v        *string
	}{{"sortName", "sort_name", p.SortName}, {"originalName", "original_name", p.OriginalName}, {"description", "description", p.Description}} {
		if has(f.key) {
			var v any
			if f.v != nil {
				v = nullStr(*f.v)
			}
			if f.key == "sortName" && v == nil {
				return nil, model.Errorf(model.CodeBadRequest, "sortName 不能为空")
			}
			tx.ExecContext(ctx, `UPDATE series SET `+f.col+` = ? WHERE id = ?`, v, id)
			lock(f.key)
		}
	}
	if has("status") {
		if p.Status == nil || (*p.Status != "ongoing" && *p.Status != "completed" && *p.Status != "unknown") {
			return nil, model.Errorf(model.CodeBadRequest, "status 只能是 ongoing、completed 或 unknown")
		}
		tx.ExecContext(ctx, `UPDATE series SET status = ? WHERE id = ?`, *p.Status, id)
		lock("status")
	}
	if has("totalCount") {
		var v any
		if p.TotalCount != nil {
			v = *p.TotalCount
		}
		tx.ExecContext(ctx, `UPDATE series SET total_count = ? WHERE id = ?`, v, id)
		lock("totalCount")
	}
	if has("tags") {
		tx.ExecContext(ctx, `DELETE FROM series_tag WHERE series_id = ?`, id)
		if p.Tags != nil {
			for _, t := range *p.Tags {
				if t = strings.TrimSpace(t); t == "" {
					continue
				}
				tx.ExecContext(ctx, `INSERT OR IGNORE INTO tag (name) VALUES (?)`, t)
				tx.ExecContext(ctx, `INSERT OR IGNORE INTO series_tag (series_id, tag_id) SELECT ?, id FROM tag WHERE name = ?`, id, t)
			}
		}
		setSeriesGenres(ctx, tx, id)
		lock("tags")
	}
	if has("lockedFields") {
		locked = []string{}
		if p.LockedFields != nil {
			locked = *p.LockedFields
		}
	}
	tx.ExecContext(ctx, `UPDATE series SET locked_fields = ?, updated_at = ? WHERE id = ?`, toJSON(locked), time.Now().Unix(), id)
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	ids, _ := collectIDs(m.db.QueryContext(ctx, `SELECT id FROM book WHERE series_id = ?`, id))
	for _, b := range ids {
		m.Index(ctx, b)
	}
	m.hub.Publish(0, model.Event{Type: "library.changed", Data: map[string]any{"libraryId": libID, "bookIds": ids, "seriesIds": []int64{id}, "change": "updated"}})
	return m.Series(ctx, userID, id)
}

// ---- metadata (manual match) ----

func (m *Manager) metadataQuery(ctx context.Context, bookID int64, query string) (metadata.Query, error) {
	var q metadata.Query
	var isbn, lang sql.NullString
	var kind string
	err := m.db.QueryRowContext(ctx, `SELECT title, isbn, language, kind FROM book WHERE id = ?`, bookID).Scan(&q.Title, &isbn, &lang, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return q, model.Errorf(model.CodeNotFound, "未找到这本书")
	}
	if err != nil {
		return q, err
	}
	q.Kind = model.Kind(kind)
	q.Language = lang.String
	if q.Language == "" && hasHan(q.Title) {
		q.Language = "zh"
	}
	var sname sql.NullString
	m.db.QueryRowContext(ctx, `SELECT s.name FROM book b JOIN series s ON s.id = b.series_id WHERE b.id = ?`, bookID).Scan(&sname)
	if q.Kind == model.KindComic && sname.Valid {
		q.Title = sname.String // comics are matched as a series (Bangumi / AniList subjects)
	}
	if query = strings.TrimSpace(query); query != "" {
		q.Title = query
		return q, nil
	}
	q.ISBN = isbn.String
	m.db.QueryRowContext(ctx, `SELECT p.name FROM book_person bp JOIN person p ON p.id = bp.person_id WHERE bp.book_id = ? AND bp.role = 'author' ORDER BY bp.position LIMIT 1`, bookID).Scan(&q.Author)
	return q, nil
}

func (m *Manager) MetadataSearch(ctx context.Context, bookID int64, query string, providers []string) ([]model.ProviderResult, error) {
	q, err := m.metadataQuery(ctx, bookID, query)
	if err != nil {
		return nil, err
	}
	return m.meta.Search(ctx, q, providers), nil
}

var applyFields = []string{"title", "subtitle", "authors", "description", "publisher", "publishedDate", "isbn", "series", "tags", "cover", "language"}

// MetadataApply copies the chosen fields of a provider candidate into the book and locks them.
func (m *Manager) MetadataApply(ctx context.Context, userID, bookID int64, provider, candidateID string, fields []string) (*model.Book, error) {
	if err := m.bookExists(ctx, bookID); err != nil {
		return nil, err
	}
	if len(fields) == 0 {
		return nil, model.Errorf(model.CodeBadRequest, "请选择要使用的字段")
	}
	for _, f := range fields {
		if !contains(applyFields, f) {
			return nil, model.Errorf(model.CodeBadRequest, "不能应用字段：%s", f)
		}
	}
	c, err := m.meta.Get(ctx, provider, candidateID)
	if err != nil {
		return nil, err
	}
	p := BookPatch{}
	raw := map[string]json.RawMessage{}
	set := func(key string) { raw[key] = nil }
	for _, f := range fields {
		switch f {
		case "title":
			if c.Title != "" {
				p.Title = &c.Title
				set("title")
			}
		case "subtitle":
			p.Subtitle = c.Subtitle
			set("subtitle")
		case "authors":
			if len(c.Authors) > 0 {
				p.Authors = &c.Authors
				set("authors")
			}
		case "description":
			if c.Description != nil {
				p.Description = c.Description
				set("description")
			}
		case "publisher":
			if c.Publisher != nil {
				p.Publisher = c.Publisher
				set("publisher")
			}
		case "publishedDate":
			if c.PublishedDate != nil {
				p.PublishedDate = c.PublishedDate
				set("publishedDate")
			}
		case "isbn":
			if c.ISBN != nil {
				p.ISBN = c.ISBN
				set("isbn")
			}
		case "language":
			if c.Language != nil {
				p.Language = c.Language
				set("language")
			}
		case "series":
			if c.Series != nil {
				p.SeriesName = &c.Series.Name
				p.SeriesIndex = c.Series.Index
				set("seriesName")
				if c.Series.Index != nil {
					set("seriesIndex")
				}
			}
		case "tags":
			if len(c.Tags) > 0 {
				p.Tags = &c.Tags
				set("tags")
			}
		}
	}
	if contains(fields, "cover") && c.CoverURL != nil && *c.CoverURL != "" {
		data, err := m.httpGet(ctx, provider, *c.CoverURL)
		if err != nil {
			return nil, model.Errorf(model.CodeSourceError, "未能下载封面：%v", err).WithAction(model.ActionRetry, "重试").Wrap(err)
		}
		if _, err := m.SetCover(ctx, bookID, data, "upload"); err != nil {
			return nil, err
		}
		m.db.ExecContext(ctx, `UPDATE cover SET source = 'provider' WHERE id = (SELECT cover_id FROM book WHERE id = ?)`, bookID)
	}
	if _, err := m.UpdateBook(ctx, userID, bookID, p, raw); err != nil {
		return nil, err
	}
	setExternalID(ctx, m.db, "book", bookID, provider, c.ID)
	log.Info("metadata applied", "book", bookID, "provider", provider, "candidate", c.ID, "fields", fields)
	return m.Book(ctx, userID, bookID)
}

type refreshPayload struct {
	BookID int64 `json:"bookId"`
}

// Refresh re-reads a book's files (embedded metadata, cover) as a task; locked fields are kept.
func (m *Manager) Refresh(ctx context.Context, userID, bookID int64) (*model.Task, error) {
	var title string
	if err := m.db.QueryRowContext(ctx, `SELECT title FROM book WHERE id = ?`, bookID).Scan(&title); err != nil {
		return nil, model.Errorf(model.CodeNotFound, "未找到这本书")
	}
	return m.tasks.Submit(ctx, model.TaskMetadata, "刷新《"+title+"》", userID, refreshPayload{BookID: bookID}, nil, nil)
}

func (m *Manager) runRefresh(ctx context.Context, h *tasks.Handle, raw json.RawMessage) error {
	var p refreshPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	fs, err := m.files(ctx, p.BookID)
	if err != nil {
		return err
	}
	if len(fs) == 0 {
		return tasks.Fail(model.CodeNotFound, "这本书没有文件")
	}
	l, err := m.libraryRow(ctx, fs[0].LibraryID)
	if err != nil {
		return err
	}
	st := m.storageFor(l)
	var paths []string
	lock := m.lockScan(l.ID)
	lock.Lock()
	var cands []candidate
	known := map[string]*knownFile{}
	present := map[string]bool{}
	for _, f := range fs {
		c, err := st.stat(ctx, f.Path)
		if err != nil {
			continue
		}
		paths = append(paths, f.Path)
		present[f.Path] = true
		cands = append(cands, c)
		known[f.Path] = &knownFile{id: f.ID, bookID: f.BookID, path: f.Path, size: f.Size, mtime: f.Mtime, pmd5: f.PartialMD5, status: f.Status}
	}
	res, err := m.reconcile(ctx, l, st, func(p string) bool { return present[p] }, cands, known, true, nil, h)
	lock.Unlock()
	if err != nil {
		return err
	}
	h.Result(func(r *model.TaskResult) { r.BookIDs = []int64{p.BookID} })
	h.Message(fmt.Sprintf("已重新读取 %d 个文件", len(paths)) + map[bool]string{true: "，部分文件无法读取", false: ""}[res.failed > 0])
	return nil
}

// ---- update check (new chapters at the linked source) ----

type updatePayload struct {
	SeriesID int64 `json:"seriesId"`
}

func (m *Manager) CheckUpdates(ctx context.Context, userID, seriesID int64) (*model.Task, error) {
	var name string
	if err := m.db.QueryRowContext(ctx, `SELECT name FROM series WHERE id = ?`, seriesID).Scan(&name); err != nil {
		return nil, model.Errorf(model.CodeNotFound, "没有这个系列")
	}
	var n int
	m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM source_link WHERE entity = 'series' AND entity_id = ?`, seriesID).Scan(&n)
	if n == 0 {
		return nil, model.Errorf(model.CodeConflict, "这个系列不是从在线来源下载的，无法检查更新")
	}
	return m.tasks.Submit(ctx, model.TaskUpdateCheck, "检查更新 "+name, userID, updatePayload{SeriesID: seriesID}, nil, nil)
}

func (m *Manager) runUpdateCheck(ctx context.Context, h *tasks.Handle, raw json.RawMessage) error {
	var p updatePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	links := m.sourceLinks(ctx, "series", p.SeriesID)
	sid := p.SeriesID
	h.Result(func(r *model.TaskResult) { r.SeriesID = &sid })
	var msgs []string
	for _, l := range links {
		src, ok := m.sources.Get(l.SourceID)
		if !ok {
			return tasks.Fail(model.CodeNotFound, "来源「%s」已不存在", l.SourceID)
		}
		h.Message("正在查询 " + l.SourceName)
		d, err := src.Detail(ctx, l.ItemID)
		if err != nil {
			return err
		}
		have := map[string]bool{}
		rows, err := m.db.QueryContext(ctx, `SELECT chapter_id FROM source_link WHERE entity = 'book' AND source_id = ? AND item_id = ?`, l.SourceID, l.ItemID)
		if err == nil {
			for rows.Next() {
				var c string
				rows.Scan(&c)
				have[c] = true
			}
			rows.Close()
		}
		var fresh []string
		for _, c := range d.Chapters {
			if !have[c.ID] {
				fresh = append(fresh, c.Title)
			}
		}
		m.db.ExecContext(ctx, `UPDATE source_link SET checked_at = ? WHERE entity = 'series' AND entity_id = ? AND source_id = ?`, time.Now().Unix(), p.SeriesID, l.SourceID)
		if len(fresh) == 0 {
			msgs = append(msgs, l.SourceName+"：没有新章节")
		} else {
			show := fresh
			if len(show) > 3 {
				show = show[len(show)-3:]
			}
			msgs = append(msgs, fmt.Sprintf("%s：有 %d 个未下载章节（%s）", l.SourceName, len(fresh), strings.Join(show, "、")))
		}
	}
	h.Message(strings.Join(msgs, "；"))
	return nil
}

// ChapterBook returns the book holding a downloaded chapter (0 = not downloaded).
func (m *Manager) ChapterBook(ctx context.Context, sourceID, itemID, chapterID string) int64 {
	var id int64
	m.db.QueryRowContext(ctx, `SELECT sl.entity_id FROM source_link sl JOIN book b ON b.id = sl.entity_id AND b.deleted_at IS NULL
		WHERE sl.entity = 'book' AND sl.source_id = ? AND sl.item_id = ? AND sl.chapter_id = ? LIMIT 1`, sourceID, itemID, chapterID).Scan(&id)
	return id
}

// InLibrary matches a source item against the library: source link, then MD5, then ISBN.
func (m *Manager) InLibrary(ctx context.Context, it *model.SourceItem) *model.InLibrary {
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

func coverRefOf(c *covers.Cover) *model.CoverRef {
	return covers.Ref(c.ID, c.Hash, c.Width, c.Height, c.Color)
}
