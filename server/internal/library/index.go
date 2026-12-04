package library

import (
	"context"
	"database/sql"
	"strings"
	"unicode/utf8"
)

// Index rebuilds the book_fts row of one book (title, subtitle, series, people, tags, publisher,
// isbn, description, pinyin). Trashed books are removed from the index.
func (m *Manager) Index(ctx context.Context, bookID int64) error {
	var title, series string
	var subtitle, publisher, isbn, desc sql.NullString
	var deleted sql.NullInt64
	err := m.db.QueryRowContext(ctx, `SELECT b.title, b.subtitle, COALESCE(s.name, ''), b.publisher, b.isbn, b.description, b.deleted_at
		FROM book b LEFT JOIN series s ON s.id = b.series_id WHERE b.id = ?`, bookID).
		Scan(&title, &subtitle, &series, &publisher, &isbn, &desc, &deleted)
	if err == sql.ErrNoRows || deleted.Valid {
		_, err := m.db.ExecContext(ctx, `DELETE FROM book_fts WHERE rowid = ?`, bookID)
		return err
	}
	if err != nil {
		return err
	}
	var people, tags []string
	if rows, err := m.db.QueryContext(ctx, `SELECT p.name FROM book_person bp JOIN person p ON p.id = bp.person_id WHERE bp.book_id = ? ORDER BY bp.position`, bookID); err == nil {
		for rows.Next() {
			var n string
			rows.Scan(&n)
			people = append(people, n)
		}
		rows.Close()
	}
	if rows, err := m.db.QueryContext(ctx, `SELECT t.name FROM book_tag bt JOIN tag t ON t.id = bt.tag_id WHERE bt.book_id = ?`, bookID); err == nil {
		for rows.Next() {
			var n string
			rows.Scan(&n)
			tags = append(tags, n)
		}
		rows.Close()
	}
	var py []string
	for _, s := range append([]string{title, series}, people...) {
		if full, ini := pinyinForms(s); full != "" {
			py = append(py, full, ini)
		}
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM book_fts WHERE rowid = ?`, bookID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO book_fts (rowid, title, subtitle, series, people, tags, publisher, isbn, description, pinyin) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		bookID, title, subtitle.String, series, strings.Join(people, " "), strings.Join(tags, " "), publisher.String, isbn.String, desc.String, strings.Join(py, " ")); err != nil {
		return err
	}
	return tx.Commit()
}

// IndexAll rebuilds the whole index (used after migrations that change book_fts).
func (m *Manager) IndexAll(ctx context.Context) error {
	ids, err := collectIDs(m.db.QueryContext(ctx, `SELECT id FROM book WHERE deleted_at IS NULL`))
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := m.Index(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

var ftsCols = []string{"title", "subtitle", "series", "people", "tags", "publisher", "isbn", "description", "pinyin"}

// matchClause turns a user query into a WHERE clause over book_fts plus its arguments:
// terms of 3+ characters use the trigram index (phrase match), shorter terms a LIKE scan.
func matchClause(q string) (string, []any) {
	var long []string
	var conds []string
	var args []any
	for _, term := range strings.Fields(q) {
		if utf8.RuneCountInString(term) >= 3 {
			long = append(long, `"`+strings.ReplaceAll(term, `"`, `""`)+`"`)
			continue
		}
		var ors []string
		for _, c := range ftsCols {
			ors = append(ors, "book_fts."+c+" LIKE ?")
			args = append(args, "%"+escapeLike(term)+"%")
		}
		conds = append(conds, "("+strings.Join(ors, " OR ")+")")
	}
	if len(long) > 0 {
		conds = append([]string{"book_fts MATCH ?"}, conds...)
		args = append([]any{strings.Join(long, " AND ")}, args...)
	}
	return strings.Join(conds, " AND "), args
}

func escapeLike(s string) string {
	// LIKE without ESCAPE treats % and _ as wildcards; users rarely search for them, keep them literal-ish
	return strings.NewReplacer("%", "", "_", "").Replace(s)
}
