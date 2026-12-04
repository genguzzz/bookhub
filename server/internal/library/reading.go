package library

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"bookhub/internal/model"
)

// ---- progress (docs/DESIGN.md §10): last writer wins by the client's updatedAt (ms) ----

type ProgressPut struct {
	FileID     int64           `json:"fileId"`
	Locator    json.RawMessage `json:"locator"`
	Percentage float64         `json:"percentage"`
	Finished   *bool           `json:"finished"`
	Device     string          `json:"device"`
	UpdatedAt  time.Time       `json:"updatedAt"`
}

type ProgressPutResult struct {
	Accepted bool            `json:"accepted"`
	Progress *model.Progress `json:"progress"`
}

func (m *Manager) bookExists(ctx context.Context, id int64) error {
	var n int
	m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM book WHERE id = ?`, id).Scan(&n)
	if n == 0 {
		return model.Errorf(model.CodeNotFound, "未找到这本书")
	}
	return nil
}

func (m *Manager) Progress(ctx context.Context, userID, bookID int64) (*model.Progress, error) {
	var p model.Progress
	var loc string
	var upd int64
	err := m.db.QueryRowContext(ctx, `SELECT book_id, book_file_id, locator, percentage, finished, device, updated_at FROM read_progress WHERE user_id = ? AND book_id = ?`, userID, bookID).
		Scan(&p.BookID, &p.FileID, &loc, &p.Percentage, &p.Finished, &p.Device, &upd)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, m.bookExists(ctx, bookID)
	}
	if err != nil {
		return nil, err
	}
	p.Locator = json.RawMessage(loc)
	p.UpdatedAt = time.UnixMilli(upd).UTC()
	return &p, nil
}

func validLocator(raw json.RawMessage) error {
	var l struct {
		Type     string   `json:"type"`
		Fraction *float64 `json:"fraction"`
	}
	if len(bytes.TrimSpace(raw)) == 0 || json.Unmarshal(raw, &l) != nil || (l.Type != "cfi" && l.Type != "page") || l.Fraction == nil {
		return model.Errorf(model.CodeBadRequest, "locator 格式不正确（需要 type 为 cfi 或 page，并带 fraction）")
	}
	return nil
}

func (m *Manager) SaveProgress(ctx context.Context, userID, bookID int64, in ProgressPut) (*ProgressPutResult, error) {
	if err := validLocator(in.Locator); err != nil {
		return nil, err
	}
	var fileBook int64
	if err := m.db.QueryRowContext(ctx, `SELECT book_id FROM book_file WHERE id = ?`, in.FileID).Scan(&fileBook); err != nil || fileBook != bookID {
		return nil, model.Errorf(model.CodeBadRequest, "fileId 不属于这本书")
	}
	if in.Percentage < 0 || in.Percentage > 1 {
		return nil, model.Errorf(model.CodeBadRequest, "percentage 需要在 0 到 1 之间")
	}
	if in.UpdatedAt.IsZero() {
		in.UpdatedAt = time.Now()
	}
	upd := in.UpdatedAt.UnixMilli()
	finished := in.Percentage >= 0.999
	if in.Finished != nil {
		finished = *in.Finished
	}
	res, err := m.db.ExecContext(ctx, `INSERT INTO read_progress (user_id, book_id, book_file_id, locator, percentage, finished, device, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id, book_id) DO UPDATE SET book_file_id = excluded.book_file_id, locator = excluded.locator, percentage = excluded.percentage,
		finished = excluded.finished, device = excluded.device, updated_at = excluded.updated_at WHERE excluded.updated_at >= read_progress.updated_at`,
		userID, bookID, in.FileID, string(in.Locator), in.Percentage, finished, in.Device, upd)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	p, err := m.Progress(ctx, userID, bookID)
	if err != nil {
		return nil, err
	}
	if n > 0 {
		m.hub.Publish(userID, model.Event{Type: "progress.updated", Data: map[string]any{"bookId": bookID, "percentage": p.Percentage, "device": p.Device, "updatedAt": p.UpdatedAt}})
	}
	return &ProgressPutResult{Accepted: n > 0, Progress: p}, nil
}

func (m *Manager) ClearProgress(ctx context.Context, userID, bookID int64) error {
	_, err := m.db.ExecContext(ctx, `DELETE FROM read_progress WHERE user_id = ? AND book_id = ?`, userID, bookID)
	if err == nil {
		m.hub.Publish(userID, model.Event{Type: "progress.updated", Data: map[string]any{"bookId": bookID, "percentage": 0, "device": "", "updatedAt": time.Now().UTC()}})
	}
	return err
}

// SetFinished marks a book read/unread, keeping the locator (a new one points at the start).
func (m *Manager) SetFinished(ctx context.Context, userID, bookID int64, finished bool) (*model.Progress, error) {
	p, err := m.Progress(ctx, userID, bookID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		var fileID int64
		var engine string
		if err := m.db.QueryRowContext(ctx, `SELECT id, format FROM book_file WHERE book_id = ? AND status = 'ok' ORDER BY id LIMIT 1`, bookID).Scan(&fileID, &engine); err != nil {
			return nil, model.Errorf(model.CodeConflict, "这本书没有可读的文件")
		}
		frac := 0.0
		if finished {
			frac = 1
		}
		loc, _ := json.Marshal(map[string]any{"type": "page", "page": 0, "pages": 1, "fraction": frac})
		p = &model.Progress{BookID: bookID, FileID: fileID, Locator: loc, Percentage: frac}
	}
	pct := p.Percentage
	if finished {
		pct = 1
	}
	if _, err := m.db.ExecContext(ctx, `INSERT INTO read_progress (user_id, book_id, book_file_id, locator, percentage, finished, device, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id, book_id) DO UPDATE SET finished = excluded.finished, percentage = excluded.percentage, updated_at = excluded.updated_at`,
		userID, bookID, p.FileID, string(p.Locator), pct, finished, p.Device, time.Now().UnixMilli()); err != nil {
		return nil, err
	}
	p, err = m.Progress(ctx, userID, bookID)
	if err == nil {
		m.hub.Publish(userID, model.Event{Type: "progress.updated", Data: map[string]any{"bookId": bookID, "percentage": p.Percentage, "device": p.Device, "updatedAt": p.UpdatedAt}})
	}
	return p, err
}

// ---- annotations ----

type AnnotationInput struct {
	FileID  int64           `json:"fileId"`
	Kind    string          `json:"kind"`
	Locator json.RawMessage `json:"locator"`
	Text    *string         `json:"text"`
	Note    *string         `json:"note"`
	Color   *string         `json:"color"`
	Style   *string         `json:"style"`
	Chapter *string         `json:"chapter"`
}

type AnnotationPatch struct {
	Note  *string `json:"note"`
	Color *string `json:"color"`
	Style *string `json:"style"`
}

var colors = []string{"yellow", "red", "green", "blue", "purple"}
var styles = []string{"highlight", "underline", "squiggly"}

const annCols = `id, book_id, book_file_id, kind, locator, text, note, color, style, chapter, created_at, updated_at`

func scanAnnotation(sc interface{ Scan(...any) error }) (*model.Annotation, error) {
	var a model.Annotation
	var loc string
	var text, note, color, style, chapter sql.NullString
	var created, updated int64
	if err := sc.Scan(&a.ID, &a.BookID, &a.FileID, &a.Kind, &loc, &text, &note, &color, &style, &chapter, &created, &updated); err != nil {
		return nil, err
	}
	a.Locator = json.RawMessage(loc)
	a.Text, a.Note, a.Color, a.Style, a.Chapter = strp(text), strp(note), strp(color), strp(style), strp(chapter)
	a.CreatedAt, a.UpdatedAt = unix(created), unix(updated)
	return &a, nil
}

func (m *Manager) Annotations(ctx context.Context, userID, bookID int64) ([]model.Annotation, error) {
	if err := m.bookExists(ctx, bookID); err != nil {
		return nil, err
	}
	rows, err := m.db.QueryContext(ctx, `SELECT `+annCols+` FROM annotation WHERE user_id = ? AND book_id = ? ORDER BY created_at, id`, userID, bookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Annotation{}
	for rows.Next() {
		a, err := scanAnnotation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, nil
}

type AnnotationWithTitle struct {
	model.Annotation
	BookTitle string `json:"bookTitle"`
}

func (m *Manager) AllAnnotations(ctx context.Context, userID int64, offset, limit int) (*model.Paged[AnnotationWithTitle], error) {
	offset, limit = pageArgs(offset, limit)
	var total int
	m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM annotation WHERE user_id = ?`, userID).Scan(&total)
	rows, err := m.db.QueryContext(ctx, `SELECT a.id, a.book_id, a.book_file_id, a.kind, a.locator, a.text, a.note, a.color, a.style, a.chapter, a.created_at, a.updated_at, b.title
		FROM annotation a JOIN book b ON b.id = a.book_id WHERE a.user_id = ? ORDER BY a.updated_at DESC, a.id DESC LIMIT ? OFFSET ?`, userID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []AnnotationWithTitle{}
	for rows.Next() {
		var a model.Annotation
		var loc, title string
		var text, note, color, style, chapter sql.NullString
		var created, updated int64
		if err := rows.Scan(&a.ID, &a.BookID, &a.FileID, &a.Kind, &loc, &text, &note, &color, &style, &chapter, &created, &updated, &title); err != nil {
			return nil, err
		}
		a.Locator = json.RawMessage(loc)
		a.Text, a.Note, a.Color, a.Style, a.Chapter = strp(text), strp(note), strp(color), strp(style), strp(chapter)
		a.CreatedAt, a.UpdatedAt = unix(created), unix(updated)
		items = append(items, AnnotationWithTitle{Annotation: a, BookTitle: title})
	}
	return &model.Paged[AnnotationWithTitle]{Items: items, Total: total, Offset: offset, Limit: limit}, nil
}

func checkEnum(field string, v *string, allowed []string) error {
	if v != nil && *v != "" && !contains(allowed, *v) {
		return model.Errorf(model.CodeBadRequest, "%s 只能是 %s", field, strings.Join(allowed, "、"))
	}
	return nil
}

func (m *Manager) CreateAnnotation(ctx context.Context, userID, bookID int64, in AnnotationInput) (*model.Annotation, error) {
	if in.Kind != "bookmark" && in.Kind != "highlight" && in.Kind != "note" {
		return nil, model.Errorf(model.CodeBadRequest, "kind 只能是 bookmark、highlight 或 note")
	}
	if err := validLocator(in.Locator); err != nil {
		return nil, err
	}
	if err := checkEnum("color", in.Color, colors); err != nil {
		return nil, err
	}
	if err := checkEnum("style", in.Style, styles); err != nil {
		return nil, err
	}
	var fileBook int64
	if err := m.db.QueryRowContext(ctx, `SELECT book_id FROM book_file WHERE id = ?`, in.FileID).Scan(&fileBook); err != nil || fileBook != bookID {
		return nil, model.Errorf(model.CodeBadRequest, "fileId 不属于这本书")
	}
	now := time.Now().Unix()
	res, err := m.db.ExecContext(ctx, `INSERT INTO annotation (user_id, book_id, book_file_id, kind, locator, text, note, color, style, chapter, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, userID, bookID, in.FileID, in.Kind, string(in.Locator), in.Text, in.Note, in.Color, in.Style, in.Chapter, now, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return m.annotation(ctx, userID, id)
}

func (m *Manager) annotation(ctx context.Context, userID, id int64) (*model.Annotation, error) {
	a, err := scanAnnotation(m.db.QueryRowContext(ctx, `SELECT `+annCols+` FROM annotation WHERE id = ? AND user_id = ?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.Errorf(model.CodeNotFound, "没有这条笔记")
	}
	return a, err
}

func (m *Manager) UpdateAnnotation(ctx context.Context, userID, id int64, in AnnotationPatch) (*model.Annotation, error) {
	if _, err := m.annotation(ctx, userID, id); err != nil {
		return nil, err
	}
	if err := checkEnum("color", in.Color, colors); err != nil {
		return nil, err
	}
	if err := checkEnum("style", in.Style, styles); err != nil {
		return nil, err
	}
	set := func(col string, v *string) {
		if v != nil {
			m.db.ExecContext(ctx, `UPDATE annotation SET `+col+` = ? WHERE id = ?`, nullStr(*v), id)
		}
	}
	set("note", in.Note)
	set("color", in.Color)
	set("style", in.Style)
	m.db.ExecContext(ctx, `UPDATE annotation SET updated_at = ? WHERE id = ?`, time.Now().Unix(), id)
	return m.annotation(ctx, userID, id)
}

func (m *Manager) DeleteAnnotation(ctx context.Context, userID, id int64) error {
	res, err := m.db.ExecContext(ctx, `DELETE FROM annotation WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return model.Errorf(model.CodeNotFound, "没有这条笔记")
	}
	return nil
}

// ---- reader settings: stored as the client sends them (shape owned by shared/reader-protocol.ts) ----

func (m *Manager) ReaderSettings(ctx context.Context, userID, bookID int64) (json.RawMessage, *time.Time, error) {
	var s string
	var upd int64
	err := m.db.QueryRowContext(ctx, `SELECT settings, updated_at FROM reader_settings WHERE user_id = ? AND book_id = ?`, userID, bookID).Scan(&s, &upd)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	t := unix(upd)
	return json.RawMessage(s), &t, nil
}

func (m *Manager) SaveReaderSettings(ctx context.Context, userID, bookID int64, raw json.RawMessage) error {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return model.Errorf(model.CodeBadRequest, "阅读设置需要是 JSON 对象")
	}
	if bookID != 0 {
		if err := m.bookExists(ctx, bookID); err != nil {
			return err
		}
	}
	_, err := m.db.ExecContext(ctx, `INSERT INTO reader_settings (user_id, book_id, settings, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (user_id, book_id) DO UPDATE SET settings = excluded.settings, updated_at = excluded.updated_at`, userID, bookID, string(raw), time.Now().Unix())
	return err
}

func (m *Manager) DeleteReaderSettings(ctx context.Context, userID, bookID int64) error {
	_, err := m.db.ExecContext(ctx, `DELETE FROM reader_settings WHERE user_id = ? AND book_id = ?`, userID, bookID)
	return err
}
