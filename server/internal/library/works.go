package library

import (
	"context"
	"database/sql"
	"strconv"
	"time"

	"bookhub/internal/model"
)

// Works lists a shelf by work (docs/DESIGN.md §3 "Works, volumes and chapters"): a book without a series is a work,
// a series is one work however many volumes or chapters it has — a comic never shows as its chapters. Filters apply
// to the books; a series is listed when any of its books matches, and its reading state is that of all its books
// (unread: none started; finished: all finished; reading: the rest).
type WorkQuery struct {
	Library, Kind, Person, Tag, Genre, Collection, Status, Format, Sort, Order string
	Offset, Limit                                                              int
}

func (m *Manager) Works(ctx context.Context, userID int64, q WorkQuery) (*model.Paged[model.ShelfItem], error) {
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
	if q.Collection != "" {
		cid, err := strconv.ParseInt(q.Collection, 10, 64)
		if err != nil {
			return nil, model.Errorf(model.CodeBadRequest, "collection 需要是编号")
		}
		c, a, _, err := m.collectionCond(ctx, userID, cid)
		if err != nil {
			return nil, err
		}
		w.add(c, a...)
	}
	having := ""
	switch q.Status {
	case "":
	case "unread":
		having = "HAVING started = 0"
	case "reading":
		having = "HAVING started > 0 AND fin < n"
	case "finished":
		having = "HAVING fin = n"
	default:
		return nil, model.Errorf(model.CodeBadRequest, "status 只能是 unread、reading 或 finished")
	}
	desc := q.Order == "desc" || (q.Order == "" && q.Sort != "title")
	dir := "ASC"
	if desc {
		dir = "DESC"
	}
	var orderBy string
	switch q.Sort {
	case "", "added":
		orderBy = "added " + dir + ", wid " + dir
	case "updated":
		orderBy = "updated " + dir + ", wid " + dir
	case "title":
		orderBy = "name " + dir + ", wid"
	case "recent":
		orderBy = "lastread IS NULL, lastread " + dir + ", added DESC"
	default:
		return nil, model.Errorf(model.CodeBadRequest, "sort 只能是 added、title、updated 或 recent")
	}
	inner := `SELECT b.series_id IS NOT NULL AS isser, COALESCE(b.series_id, b.id) AS wid,
		MAX(b.added_at) AS added, MAX(b.updated_at) AS updated, MAX(rp.updated_at) AS lastread,
		MIN(CASE WHEN b.series_id IS NULL THEN b.sort_title ELSE s.sort_name END) AS name,
		SUM(CASE WHEN rp.finished = 1 THEN 1 ELSE 0 END) AS fin,
		SUM(CASE WHEN rp.finished = 1 OR rp.percentage > 0 THEN 1 ELSE 0 END) AS started,
		COUNT(*) AS n
		FROM book b LEFT JOIN series s ON s.id = b.series_id
		LEFT JOIN read_progress rp ON rp.book_id = b.id AND rp.user_id = ?
		WHERE ` + w.sql() + ` GROUP BY isser, wid ` + having
	args := append([]any{userID}, w.args...)
	var total int
	if err := m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (`+inner+`)`, args...).Scan(&total); err != nil {
		return nil, err
	}
	rows, err := m.db.QueryContext(ctx, `SELECT isser, wid, added FROM (`+inner+`) ORDER BY `+orderBy+` LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, err
	}
	type work struct {
		series bool
		id     int64
		added  int64
	}
	var list []work
	var bookIDs, seriesIDs []int64
	for rows.Next() {
		var wk work
		var added sql.NullInt64
		if err := rows.Scan(&wk.series, &wk.id, &added); err != nil {
			rows.Close()
			return nil, err
		}
		wk.added = added.Int64
		list = append(list, wk)
		if wk.series {
			seriesIDs = append(seriesIDs, wk.id)
		} else {
			bookIDs = append(bookIDs, wk.id)
		}
	}
	rows.Close()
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
	items := []model.ShelfItem{}
	for _, wk := range list {
		it := model.ShelfItem{AddedAt: time.Unix(wk.added, 0).UTC()}
		if wk.series {
			it.Series = seriesBy[wk.id]
		} else {
			it.Book = bookBy[wk.id]
		}
		if it.Series != nil || it.Book != nil {
			items = append(items, it)
		}
	}
	return &model.Paged[model.ShelfItem]{Items: items, Total: total, Offset: offset, Limit: limit}, nil
}
