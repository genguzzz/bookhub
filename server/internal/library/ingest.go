package library

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"bookhub/internal/formats"
	"bookhub/internal/model"
	"bookhub/internal/tasks"
)

// ingestProposal is stored in ingest_item.detected: what import will apply (embedded metadata,
// filled from the source item, edited by the user via PATCH /api/ingest/{id}).
type ingestProposal struct {
	model.IngestDetected
	Edited    []string `json:"edited,omitempty"`    // fields the user changed or the download's source item set: applied and locked on import
	ChapterID string   `json:"chapterId,omitempty"` // comic chapter downloads
	SourceURL string   `json:"sourceUrl,omitempty"`
}

func (p *ingestProposal) title() string {
	if p.Title != nil {
		return *p.Title
	}
	return ""
}

func ptr[T any](v T) *T { return &v }

func nonEmpty(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	s = strings.TrimSpace(s)
	return &s
}

// CreateIngestItem implements tasks.Importer: records a verified staging file in the "Pending import" queue.
func (m *Manager) CreateIngestItem(ctx context.Context, in tasks.IngestInput) (int64, error) {
	st, err := os.Stat(in.StagingPath)
	if err != nil {
		return 0, err
	}
	f := formats.ByID(in.FormatID)
	if f == nil {
		return 0, fmt.Errorf("unknown format %q", in.FormatID)
	}
	e, err := f.Extract(in.StagingPath)
	if err != nil {
		log.Warn("ingest: metadata extraction failed", "path", in.StagingPath, "err", err)
		e = &formats.Extracted{}
	}
	p := ingestProposal{}
	p.Title = nonEmpty(e.Title)
	p.Authors = e.Authors
	p.Series = nonEmpty(e.Series)
	p.SeriesIndex = e.SeriesIndex
	p.Language = nonEmpty(e.Language)
	p.ISBN = nonEmpty(e.ISBN)
	if e.PageCount > 0 {
		p.PageCount = ptr(e.PageCount)
	}
	if in.Series != "" {
		p.Series = nonEmpty(in.Series)
		p.SeriesIndex = in.SeriesIndex
	}
	p.ChapterID = in.ChapterID
	// A download is the item the user picked by its title and authors, so those win over the file's own
	// metadata (a PDF's embedded Title is often a placeholder such as "Cover" or "Microsoft Word - …"); the
	// file's metadata fills what the source leaves empty. A comic chapter's own title wins over both.
	if t := nonEmpty(in.Title); t != nil {
		p.Title = t
	}
	if d := in.SourceItem; d != nil {
		// applied on import like a user edit and locked, so a rescan of the file does not bring "Cover" back
		if t := nonEmpty(d.Title); t != nil && in.Title == "" && in.Series == "" {
			if *t != e.Title {
				p.Edited = append(p.Edited, "title")
			}
			p.Title = t
		}
		if len(d.Authors) > 0 {
			if strings.Join(d.Authors, "\x00") != strings.Join(e.Authors, "\x00") {
				p.Edited = append(p.Edited, "authors")
			}
			p.Authors = d.Authors
		}
		if p.Language == nil && d.Language != nil {
			p.Language = nonEmpty(*d.Language)
		}
		if d.URL != nil {
			p.SourceURL = *d.URL
		}
	}
	if p.Title == nil {
		p.Title = ptr(stem(in.StagingPath))
	}
	if p.Authors == nil {
		p.Authors = []string{}
	}
	sum, err := FileMD5(in.StagingPath)
	if err != nil {
		return 0, err
	}
	var libID *int64
	if in.LibraryID != nil {
		libID = in.LibraryID
	} else {
		var id int64
		if m.db.QueryRowContext(ctx, `SELECT id FROM library WHERE kind = ? ORDER BY id LIMIT 1`, string(f.Kind)).Scan(&id) == nil {
			libID = &id
		}
	}
	var target any
	if libID != nil {
		if l, err := m.libraryRow(ctx, *libID); err == nil {
			target = m.renderPattern(l, &p, f)
		}
	}
	var src any
	if in.Source != nil {
		src = toJSON(in.Source)
	}
	var owner any
	if in.UserID > 0 {
		owner = in.UserID
	}
	res, err := m.db.ExecContext(ctx, `INSERT INTO ingest_item (task_id, user_id, origin, staging_path, filename, format, size, md5, detected, source, library_id, target_path, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'pending', ?)`,
		in.TaskID, owner, in.Origin, in.StagingPath, filepath.Base(in.StagingPath), f.ID, st.Size(), sum, toJSON(p), src, libID, target, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	m.publishIngest(ctx, id)
	return id, nil
}

func (m *Manager) publishIngest(ctx context.Context, itemID int64) {
	var owner int64
	m.db.QueryRowContext(ctx, `SELECT COALESCE(user_id, 0) FROM ingest_item WHERE id = ?`, itemID).Scan(&owner)
	var item any
	if itemID > 0 {
		item = itemID
	}
	m.publishIngestTo(ctx, owner, item)
}

// renderPattern builds the target path (relative to the library root) from the naming pattern.
func (m *Manager) renderPattern(l *libRow, p *ingestProposal, f *formats.Format) string {
	title := safeComponent(p.title())
	author := "未知作者"
	if len(p.Authors) > 0 && strings.TrimSpace(p.Authors[0]) != "" {
		author = safeComponent(p.Authors[0])
	}
	series := title
	if p.Series != nil {
		series = safeComponent(*p.Series)
	}
	index := ""
	if p.SeriesIndex != nil {
		index = strconv.FormatFloat(*p.SeriesIndex, 'f', -1, 64)
	}
	ext := strings.TrimPrefix(f.Extensions[0], ".")
	lang := ""
	if p.Language != nil {
		lang = *p.Language
	}
	r := strings.NewReplacer("{author}", author, "{title}", title, "{series}", series, "{index}", index, "{ext}", ext, "{language}", safeComponent(lang))
	out := r.Replace(l.pattern())
	out = strings.ReplaceAll(out, " - .", ".") // {index} empty
	return filepath.Clean(out)
}

type ingestRow struct {
	id, owner             int64
	taskID, libraryID     sql.NullInt64
	origin, staging, name string
	format, status        string
	size                  int64
	md5, source, meta     sql.NullString
	detected              string
	target, message       sql.NullString
	created               int64
	proposal              ingestProposal
}

const ingestCols = `id, task_id, origin, staging_path, filename, format, size, md5, detected, source, metadata, library_id, target_path, status, message, created_at, COALESCE(user_id, 0)`

func scanIngest(sc interface{ Scan(...any) error }) (*ingestRow, error) {
	var r ingestRow
	if err := sc.Scan(&r.id, &r.taskID, &r.origin, &r.staging, &r.name, &r.format, &r.size, &r.md5, &r.detected, &r.source, &r.meta, &r.libraryID, &r.target, &r.status, &r.message, &r.created, &r.owner); err != nil {
		return nil, err
	}
	json.Unmarshal([]byte(r.detected), &r.proposal)
	return &r, nil
}

func (m *Manager) ingestRow(ctx context.Context, id int64) (*ingestRow, error) {
	r, err := scanIngest(m.db.QueryRowContext(ctx, `SELECT `+ingestCols+` FROM ingest_item WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.Errorf(model.CodeNotFound, "没有这个待入库项")
	}
	return r, err
}

func (m *Manager) toIngestItem(ctx context.Context, r *ingestRow) model.IngestItem {
	it := model.IngestItem{ID: r.id, Filename: r.name, Format: r.format, Size: r.size, Origin: r.origin,
		Detected: r.proposal.IngestDetected, Status: r.status, Message: strp(r.message), CreatedAt: unix(r.created),
		TargetPath: strp(r.target)}
	if it.Detected.Authors == nil {
		it.Detected.Authors = []string{}
	}
	if r.taskID.Valid {
		it.TaskID = &r.taskID.Int64
	}
	if r.libraryID.Valid {
		it.LibraryID = &r.libraryID.Int64
	}
	if r.source.Valid {
		json.Unmarshal([]byte(r.source.String), &it.Source)
	}
	if r.meta.Valid {
		json.Unmarshal([]byte(r.meta.String), &it.Metadata)
	}
	if f := formats.ByID(r.format); f != nil && f.Cover != nil && r.status == "pending" {
		u := fmt.Sprintf("/api/ingest/%d/cover", r.id)
		it.CoverURL = &u
	}
	if r.status == "pending" {
		var bid int64
		var title string
		err := m.db.QueryRowContext(ctx, `SELECT b.id, b.title FROM book_file f JOIN book b ON b.id = f.book_id WHERE f.md5 = ? AND b.deleted_at IS NULL LIMIT 1`, r.md5.String).Scan(&bid, &title)
		if err != nil && r.proposal.ISBN != nil {
			err = m.db.QueryRowContext(ctx, `SELECT id, title FROM book WHERE isbn = ? AND deleted_at IS NULL LIMIT 1`, *r.proposal.ISBN).Scan(&bid, &title)
		}
		if err == nil {
			it.DuplicateOf = &model.BookRef{BookID: bid, Title: title}
		}
	}
	return it
}

// DuplicateOf implements tasks.Importer.
func (m *Manager) DuplicateOf(ctx context.Context, itemID int64) *model.BookRef {
	it, err := m.IngestItem(ctx, itemID)
	if err != nil {
		return nil
	}
	return it.DuplicateOf
}

// IngestItems lists the queue: userID > 0 only that user's uploads and downloads (non-admins), else everything.
func (m *Manager) IngestItems(ctx context.Context, userID int64, status string) ([]model.IngestItem, error) {
	if status == "" {
		status = "pending"
	}
	rows, err := m.db.QueryContext(ctx, `SELECT `+ingestCols+` FROM ingest_item WHERE status = ? AND (? = 0 OR user_id = ?) ORDER BY id DESC LIMIT 500`, status, userID, userID)
	if err != nil {
		return nil, err
	}
	var list []*ingestRow
	for rows.Next() {
		r, err := scanIngest(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, r)
	}
	rows.Close()
	out := []model.IngestItem{}
	for _, r := range list {
		out = append(out, m.toIngestItem(ctx, r))
	}
	return out, nil
}

// CheckIngest answers not_found for an item of another user (admins reach every item).
func (m *Manager) CheckIngest(ctx context.Context, id, userID int64, admin bool) error {
	r, err := m.ingestRow(ctx, id)
	if err != nil {
		return err
	}
	if !admin && r.owner != userID {
		return model.Errorf(model.CodeNotFound, "没有这个待入库项")
	}
	return nil
}

func (m *Manager) IngestItem(ctx context.Context, id int64) (*model.IngestItem, error) {
	r, err := m.ingestRow(ctx, id)
	if err != nil {
		return nil, err
	}
	it := m.toIngestItem(ctx, r)
	return &it, nil
}

type IngestPatch struct {
	LibraryID   *int64    `json:"libraryId"`
	Title       *string   `json:"title"`
	Authors     *[]string `json:"authors"`
	Series      *string   `json:"series"`
	SeriesIndex *float64  `json:"seriesIndex"`
}

func (m *Manager) UpdateIngest(ctx context.Context, id int64, in IngestPatch, raw map[string]json.RawMessage) (*model.IngestItem, error) {
	r, err := m.ingestRow(ctx, id)
	if err != nil {
		return nil, err
	}
	if r.status != "pending" && r.status != "failed" {
		return nil, model.Errorf(model.CodeConflict, "这一项已经处理过了")
	}
	p := &r.proposal
	edit := func(f string) {
		if !contains(p.Edited, f) {
			p.Edited = append(p.Edited, f)
		}
	}
	if in.Title != nil {
		if strings.TrimSpace(*in.Title) == "" {
			return nil, model.Errorf(model.CodeBadRequest, "书名不能为空")
		}
		p.Title = nonEmpty(*in.Title)
		edit("title")
	}
	if in.Authors != nil {
		p.Authors = *in.Authors
		edit("authors")
	}
	if _, ok := raw["series"]; ok {
		p.Series = nil
		if in.Series != nil {
			p.Series = nonEmpty(*in.Series)
		}
		edit("series")
	}
	if _, ok := raw["seriesIndex"]; ok {
		p.SeriesIndex = in.SeriesIndex
		edit("series")
	}
	libID := r.libraryID
	if in.LibraryID != nil {
		if _, err := m.libraryRow(ctx, *in.LibraryID); err != nil {
			return nil, err
		}
		libID = sql.NullInt64{Int64: *in.LibraryID, Valid: true}
	}
	var target any
	if libID.Valid {
		if l, err := m.libraryRow(ctx, libID.Int64); err == nil {
			target = m.renderPattern(l, p, formats.ByID(r.format))
		}
	}
	var lib any
	if libID.Valid {
		lib = libID.Int64
	}
	if _, err := m.db.ExecContext(ctx, `UPDATE ingest_item SET detected = ?, library_id = ?, target_path = ? WHERE id = ?`, toJSON(p), lib, target, id); err != nil {
		return nil, err
	}
	m.publishIngest(ctx, id)
	return m.IngestItem(ctx, id)
}

func (m *Manager) RejectIngest(ctx context.Context, id int64) error {
	r, err := m.ingestRow(ctx, id)
	if err != nil {
		return err
	}
	if r.status != "pending" && r.status != "failed" {
		return model.Errorf(model.CodeConflict, "这一项已经处理过了")
	}
	if err := os.Remove(r.staging); err != nil && !os.IsNotExist(err) {
		log.Warn("reject: remove staging file failed", "path", r.staging, "err", err)
	}
	removeEmptyStaging(m.cfg.Path("staging"), filepath.Dir(r.staging))
	if _, err := m.db.ExecContext(ctx, `UPDATE ingest_item SET status = 'rejected', message = '已拒绝，文件已删除' WHERE id = ?`, id); err != nil {
		return err
	}
	m.publishIngest(ctx, id)
	return nil
}

// removeEmptyStaging removes dir (a folder under staging) when nothing but markers is left.
func removeEmptyStaging(stagingRoot, dir string) {
	if !within(stagingRoot, dir) || dir == stagingRoot {
		return
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		if e.Name() != ".done" && !e.IsDir() {
			return
		}
		if e.IsDir() {
			// page folders of a packed comic download
			if strings.HasPrefix(e.Name(), "ch") {
				continue
			}
			return
		}
	}
	os.RemoveAll(dir)
}

func (m *Manager) IngestCover(ctx context.Context, id int64) ([]byte, string, error) {
	r, err := m.ingestRow(ctx, id)
	if err != nil {
		return nil, "", err
	}
	f := formats.ByID(r.format)
	if f == nil || f.Cover == nil {
		return nil, "", model.Errorf(model.CodeNotFound, "没有封面")
	}
	data, ext, err := f.Cover(r.staging)
	if err != nil {
		return nil, "", model.Errorf(model.CodeNotFound, "没有封面").Wrap(err)
	}
	return data, formats.ImageMIME(ext), nil
}

// ---- approve / import ----

type importPayload struct {
	UserID        int64  `json:"userId,omitempty"` // whose library the books join (0 = every admin's)
	ItemID        int64  `json:"itemId"`
	LibraryID     *int64 `json:"libraryId,omitempty"`
	AddAsFormatOf *int64 `json:"addAsFormatOf,omitempty"`
}

// ApproveTask is POST /api/ingest/{id}/approve: the import runs as a task.
func (m *Manager) ApproveTask(ctx context.Context, userID, itemID int64, libraryID, addAsFormatOf *int64) (*model.Task, error) {
	r, err := m.ingestRow(ctx, itemID)
	if err != nil {
		return nil, err
	}
	if r.status != "pending" && r.status != "failed" {
		return nil, model.Errorf(model.CodeConflict, "这一项已经处理过了")
	}
	// the books join the library of who uploaded or downloaded the file, else of who approves it (0: the inbox)
	owner := r.owner
	if owner == 0 {
		owner = userID
	}
	if owner > 0 {
		if addAsFormatOf != nil {
			if err := m.RequireBook(ctx, owner, *addAsFormatOf); err != nil && !m.isAdmin(ctx, userID) {
				return nil, err
			}
		} else if err := m.NeedRoom(ctx, owner, 1); err != nil {
			return nil, err
		}
	}
	steps := []model.TaskStep{{Key: "import", Label: "入库", State: "pending"}, {Key: "metadata", Label: "元数据", State: "pending"}, {Key: "index", Label: "索引", State: "pending"}}
	return m.tasks.Submit(ctx, model.TaskImport, "入库《"+r.proposal.title()+"》", userID, importPayload{UserID: owner, ItemID: itemID, LibraryID: libraryID, AddAsFormatOf: addAsFormatOf}, nil, steps)
}

func (m *Manager) runImport(ctx context.Context, h *tasks.Handle, raw json.RawMessage) error {
	var p importPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	h.Step("import", "active")
	ids, err := m.Approve(ctx, p.UserID, p.ItemID, p.LibraryID, p.AddAsFormatOf)
	if err != nil {
		return err
	}
	h.Result(func(r *model.TaskResult) {
		r.BookIDs = ids
		r.IngestItemIDs = []int64{p.ItemID}
	})
	h.Step("import", "done")
	h.Step("metadata", "active")
	h.Message("正在补全元数据")
	m.Enrich(ctx, ids)
	h.Step("metadata", "done")
	h.Step("index", "active")
	if err := m.Reindex(ctx, ids); err != nil {
		return err
	}
	h.Step("index", "done")
	h.Message("已入库")
	return nil
}

// Approve implements tasks.Importer: moves the staging file into the library by the naming pattern
// (or next to the book it is another format of), scans it right away (the watcher later sees it
// unchanged), applies the user's edits and records the source link. The books join userID's library (0 = every
// admin's).
func (m *Manager) Approve(ctx context.Context, userID, itemID int64, libraryID *int64, addAsFormatOf *int64) ([]int64, error) {
	r, err := m.ingestRow(ctx, itemID)
	if err != nil {
		return nil, err
	}
	if r.status != "pending" && r.status != "failed" {
		return nil, model.Errorf(model.CodeConflict, "这一项已经处理过了")
	}
	f := formats.ByID(r.format)
	if f == nil {
		return nil, m.failIngest(ctx, r, model.Errorf(model.CodeUnsupportedFormat, "不支持的格式：%s", r.format))
	}
	if _, err := os.Stat(r.staging); err != nil {
		return nil, m.failIngest(ctx, r, model.Errorf(model.CodeNotFound, "待入库的文件已不存在"))
	}
	var l *libRow
	var dest string
	hints := map[string]int64{}
	if addAsFormatOf != nil {
		var libID int64
		var first string
		if err := m.db.QueryRowContext(ctx, `SELECT b.library_id, f.path FROM book b JOIN book_file f ON f.book_id = b.id WHERE b.id = ? ORDER BY f.id LIMIT 1`, *addAsFormatOf).Scan(&libID, &first); err != nil {
			return nil, model.Errorf(model.CodeNotFound, "要附加到的书不存在或没有文件")
		}
		if l, err = m.libraryRow(ctx, libID); err != nil {
			return nil, err
		}
		dest = filepath.Join(filepath.Dir(first), stem(first)+f.Extensions[0])
	} else {
		id := libraryID
		if id == nil && r.libraryID.Valid {
			id = &r.libraryID.Int64
		}
		if id == nil {
			return nil, model.Errorf(model.CodeBadRequest, "请选择要放入的书库").WithAction(model.ActionSettings, "打开设置")
		}
		if l, err = m.libraryRow(ctx, *id); err != nil {
			return nil, err
		}
		dest = filepath.Join(l.RootPath, m.renderPattern(l, &r.proposal, f))
	}
	st := m.storageFor(l)
	if !st.isDir(ctx, l.RootPath) {
		return nil, m.failIngest(ctx, r, model.Errorf(model.CodeNotFound, "书库文件夹不存在或无法访问：%s", l.RootPath))
	}
	dest = uniquePath(dest, func(p string) bool { return st.exists(ctx, p) })
	if !within(l.RootPath, dest) {
		return nil, m.failIngest(ctx, r, model.Errorf(model.CodeBadRequest, "命名规则生成的路径不在书库内"))
	}
	placed, err := st.put(ctx, r.staging, dest)
	if err != nil {
		return nil, m.failIngest(ctx, r, err)
	}
	if addAsFormatOf != nil {
		hints[dest] = *addAsFormatOf
	}
	res, err := m.scanPaths(ctx, l, []candidate{placed}, hints, userID)
	if err != nil {
		return nil, m.failIngest(ctx, r, err)
	}
	ids := uniq(append(res.added, res.updated...))
	m.grant(ctx, m.owners(ctx, userID), ids) // also a file added to a book that was there
	now := time.Now().Unix()
	for _, bid := range ids {
		m.db.ExecContext(ctx, `UPDATE book_file SET md5 = ? WHERE path = ?`, r.md5.String, dest)
		if err := m.applyProposal(ctx, l, bid, &r.proposal); err != nil {
			log.Error("apply ingest edits failed", "book", bid, "err", err)
		}
		if r.proposal.ChapterID != "" { // an online chapter download is a chapter whatever its file says
			m.db.ExecContext(ctx, `UPDATE book SET unit = 'chapter' WHERE id = ?`, bid)
		}
		if r.source.Valid {
			var src model.SourceRef
			if json.Unmarshal([]byte(r.source.String), &src) == nil && src.SourceID != "" {
				m.db.ExecContext(ctx, `INSERT INTO source_link (entity, entity_id, source_id, item_id, chapter_id, url, checked_at) VALUES ('book', ?, ?, ?, ?, ?, ?)
					ON CONFLICT (entity, entity_id, source_id) DO UPDATE SET item_id = excluded.item_id, chapter_id = excluded.chapter_id, url = excluded.url`,
					bid, src.SourceID, src.ItemID, r.proposal.ChapterID, nullStr(r.proposal.SourceURL), now)
				var sid sql.NullInt64
				m.db.QueryRowContext(ctx, `SELECT series_id FROM book WHERE id = ?`, bid).Scan(&sid)
				if sid.Valid && r.proposal.ChapterID != "" {
					m.db.ExecContext(ctx, `INSERT INTO source_link (entity, entity_id, source_id, item_id, url, checked_at) VALUES ('series', ?, ?, ?, ?, ?)
						ON CONFLICT (entity, entity_id, source_id) DO UPDATE SET item_id = excluded.item_id, url = excluded.url`,
						sid.Int64, src.SourceID, src.ItemID, nullStr(r.proposal.SourceURL), now)
				}
			}
		}
	}
	rel, _ := filepath.Rel(l.RootPath, dest)
	m.db.ExecContext(ctx, `UPDATE ingest_item SET status = 'imported', library_id = ?, target_path = ?, message = ? WHERE id = ?`, l.ID, rel, "已入库："+rel, r.id)
	removeEmptyStaging(m.cfg.Path("staging"), filepath.Dir(r.staging))
	m.publishIngest(ctx, r.id)
	log.Info("imported", "file", r.name, "library", l.Name, "path", rel, "books", ids)
	return ids, nil
}

func (m *Manager) failIngest(ctx context.Context, r *ingestRow, err error) error {
	ue := model.AsUserError(err)
	m.db.ExecContext(ctx, `UPDATE ingest_item SET status = 'failed', message = ? WHERE id = ?`, ue.Message, r.id)
	m.publishIngest(ctx, r.id)
	log.Warn("import failed", "file", r.name, "err", err)
	return err
}

// applyProposal applies the fields the user edited in the ingest queue and locks them.
func (m *Manager) applyProposal(ctx context.Context, l *libRow, bookID int64, p *ingestProposal) error {
	if len(p.Edited) == 0 {
		return nil
	}
	patch := BookPatch{}
	raw := map[string]json.RawMessage{}
	for _, f := range p.Edited {
		switch f {
		case "title":
			patch.Title = p.Title
			raw["title"] = nil
		case "authors":
			patch.Authors = &p.Authors
			raw["authors"] = nil
		case "series":
			patch.SeriesName = p.Series
			patch.SeriesIndex = p.SeriesIndex
			raw["seriesName"], raw["seriesIndex"] = nil, nil
		}
	}
	_, err := m.UpdateBook(ctx, 0, bookID, patch, raw)
	return err
}

func uniquePath(p string, exists func(string) bool) string {
	if !exists(p) {
		return p
	}
	ext := filepath.Ext(p)
	base := strings.TrimSuffix(p, ext)
	for i := 2; ; i++ {
		c := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if !exists(c) {
			return c
		}
	}
}

func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	// different filesystem: copy then remove
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	return os.Remove(src)
}

// FillFromSource implements tasks.Importer (the download's Metadata step): empty, unlocked fields of the
// imported books are filled from the source item the user picked. Online metadata providers are a
// separate, explicit action ("Match metadata"), never applied automatically.
func (m *Manager) FillFromSource(ctx context.Context, bookIDs []int64, d *model.SourceDetail) error {
	if d == nil {
		return nil
	}
	for _, id := range bookIDs {
		var desc, pub, lang, date sql.NullString
		var cover sql.NullInt64
		var locked string
		var kind string
		if err := m.db.QueryRowContext(ctx, `SELECT description, publisher, language, published_date, cover_id, locked_fields, kind FROM book WHERE id = ?`, id).
			Scan(&desc, &pub, &lang, &date, &cover, &locked, &kind); err != nil {
			return err
		}
		lk := jsonList(locked)
		fill := func(field, col string, cur sql.NullString, v *string) {
			if v != nil && *v != "" && (!cur.Valid || cur.String == "") && !contains(lk, field) {
				m.db.ExecContext(ctx, `UPDATE book SET `+col+` = ? WHERE id = ?`, *v, id)
			}
		}
		if kind == string(model.KindEbook) {
			fill("description", "description", desc, d.Description)
		}
		fill("publisher", "publisher", pub, d.Publisher)
		fill("language", "language", lang, d.Language)
		if d.Year != nil {
			y := strconv.Itoa(*d.Year)
			fill("publishedDate", "published_date", date, &y)
		}
		var nAuthors, nTags int
		m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM book_person WHERE book_id = ? AND role = 'author'`, id).Scan(&nAuthors)
		m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM book_tag WHERE book_id = ?`, id).Scan(&nTags)
		if nAuthors == 0 && len(d.Authors) > 0 && !contains(lk, "authors") {
			setPeople(ctx, m.db, id, d.Authors, nil)
		}
		if nTags == 0 && len(d.Tags) > 0 && !contains(lk, "tags") {
			setTags(ctx, m.db, id, d.Tags)
		}
		if !cover.Valid && d.CoverURL != nil && *d.CoverURL != "" && !contains(lk, "cover") {
			data, err := m.fetchSourceCover(ctx, d.SourceID, *d.CoverURL)
			if err != nil {
				log.Warn("source cover not fetched", "book", id, "source", d.SourceID, "err", err)
				continue
			}
			if cid, err := m.covers.Save(ctx, data, "", "provider"); err == nil {
				m.db.ExecContext(ctx, `UPDATE book SET cover_id = ? WHERE id = ?`, cid, id)
			}
		}
		if kind == string(model.KindComic) {
			// series description from the source item
			if d.Description != nil {
				m.db.ExecContext(ctx, `UPDATE series SET description = ? WHERE id = (SELECT series_id FROM book WHERE id = ?) AND (description IS NULL OR description = '')
					AND locked_fields NOT LIKE '%"description"%'`, *d.Description, id)
			}
		}
	}
	return nil
}

// fetchSourceCover loads a source's cover: the source's own proxy (/api/sources/{id}/cover?ref=)
// or an https URL through the configured proxy.
func (m *Manager) fetchSourceCover(ctx context.Context, sourceID, u string) ([]byte, error) {
	if strings.HasPrefix(u, "/api/sources/") {
		pu, err := url.Parse(u)
		if err != nil {
			return nil, err
		}
		ref := pu.Query().Get("ref")
		if ref == "" {
			return nil, errors.New("cover url without ref")
		}
		src, ok := m.sources.Get(sourceID)
		if !ok {
			return nil, errors.New("unknown source")
		}
		cf, ok := src.(model.CoverFetcher)
		if !ok {
			return nil, errors.New("source has no cover fetcher")
		}
		rc, _, err := cf.FetchCover(ctx, ref)
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		return io.ReadAll(io.LimitReader(rc, 16<<20))
	}
	return m.httpGet(ctx, sourceID, u)
}

func (m *Manager) httpGet(ctx context.Context, proxyID, u string) ([]byte, error) {
	if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
		return nil, model.Errorf(model.CodeBadRequest, "只支持 http(s) 地址")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (bookhub)")
	cl := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{Proxy: m.cfg.ProxyFunc(proxyID)}}
	resp, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 16<<20))
}

// Reindex implements tasks.Importer (Index step).
func (m *Manager) Reindex(ctx context.Context, bookIDs []int64) error {
	byLib := map[int64][]int64{}
	for _, id := range bookIDs {
		if err := m.Index(ctx, id); err != nil {
			return err
		}
		var lib int64
		m.db.QueryRowContext(ctx, `SELECT library_id FROM book WHERE id = ?`, id).Scan(&lib)
		byLib[lib] = append(byLib[lib], id)
	}
	for lib, ids := range byLib {
		series := []int64{}
		for _, id := range ids {
			var s sql.NullInt64
			m.db.QueryRowContext(ctx, `SELECT series_id FROM book WHERE id = ?`, id).Scan(&s)
			if s.Valid {
				series = append(series, s.Int64)
			}
		}
		m.publishChanged(ctx, lib, ids, series, "updated")
	}
	return nil
}

// ---- inbox (drop folder) and upload ----

func (m *Manager) startInbox() {
	dir := m.cfg.Path("inbox")
	w, err := newWatcher(dir, false, func(string) { m.processInbox() })
	if err != nil {
		log.Error("inbox watch failed: files dropped into the inbox are picked up at the next start", "dir", dir, "err", err)
	} else {
		m.mu.Lock()
		m.inbox = w
		m.mu.Unlock()
	}
	m.processInbox()
}

func randID() string {
	b := make([]byte, 4)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// processInbox moves every file in data/inbox into staging and queues it for import.
func (m *Manager) processInbox() {
	dir := m.cfg.Path("inbox")
	ents, err := os.ReadDir(dir)
	if err != nil {
		log.Error("inbox unreadable", "dir", dir, "err", err)
		return
	}
	for _, e := range ents {
		if e.IsDir() || isHidden(e.Name()) || strings.HasSuffix(e.Name(), ".part") {
			continue
		}
		sdir := m.cfg.Path("staging", fmt.Sprintf("inbox-%d-%s", time.Now().Unix(), randID()))
		os.MkdirAll(sdir, 0o755)
		dst := filepath.Join(sdir, e.Name())
		if err := moveFile(filepath.Join(dir, e.Name()), dst); err != nil {
			log.Error("inbox: move failed", "file", e.Name(), "err", err)
			continue
		}
		if _, err := m.IngestFile(m.ctx, dst, "inbox", nil, 0); err != nil {
			log.Warn("inbox: file not accepted", "file", e.Name(), "err", err)
		}
	}
}

// IngestFile detects a staged file and adds it to the ingest queue; when the target library has
// auto_import the import task starts at once. Unrecognised files become failed items with the reason.
func (m *Manager) IngestFile(ctx context.Context, path, origin string, libraryID *int64, userID int64) (*model.IngestItem, error) {
	f, err := formats.Detect(path)
	if err != nil {
		st, _ := os.Stat(path)
		var size int64
		if st != nil {
			size = st.Size()
		}
		msg := model.AsUserError(err).Message
		var owner any
		if userID > 0 {
			owner = userID
		}
		res, ierr := m.db.ExecContext(ctx, `INSERT INTO ingest_item (user_id, origin, staging_path, filename, format, size, detected, library_id, status, message, created_at)
			VALUES (?, ?, ?, ?, 'unknown', ?, ?, ?, 'failed', ?, ?)`, owner, origin, path, filepath.Base(path), size, toJSON(ingestProposal{IngestDetected: model.IngestDetected{Title: ptr(stem(path)), Authors: []string{}}}), libraryID, msg, time.Now().Unix())
		if ierr != nil {
			return nil, ierr
		}
		id, _ := res.LastInsertId()
		m.publishIngest(ctx, id)
		log.Warn("ingest: unsupported file", "file", filepath.Base(path), "origin", origin, "problem", msg)
		return m.IngestItem(ctx, id)
	}
	path, err = withCanonicalExt(path, f)
	if err != nil {
		return nil, err
	}
	id, err := m.CreateIngestItem(ctx, tasks.IngestInput{UserID: userID, Origin: origin, StagingPath: path, FormatID: f.ID, LibraryID: libraryID})
	if err != nil {
		return nil, err
	}
	it, err := m.IngestItem(ctx, id)
	if err != nil {
		return nil, err
	}
	if it.LibraryID != nil {
		if l, err := m.libraryRow(ctx, *it.LibraryID); err == nil && l.AutoImport && it.DuplicateOf == nil {
			if _, err := m.ApproveTask(ctx, userID, id, nil, nil); err != nil {
				log.Error("auto import failed to start", "item", id, "err", err)
			} else if fresh, err := m.IngestItem(ctx, id); err == nil {
				it = fresh // return the item with its import task, not the pre-approval copy
			}
		}
	}
	return it, nil
}

func withCanonicalExt(p string, f *formats.Format) (string, error) {
	lower := strings.ToLower(p)
	for _, e := range f.Extensions {
		if strings.HasSuffix(lower, e) {
			return p, nil
		}
	}
	np := strings.TrimSuffix(p, filepath.Ext(p)) + f.Extensions[0]
	return np, os.Rename(p, np)
}

// UploadDir returns a fresh staging folder for an upload.
func (m *Manager) UploadDir() (string, error) {
	d := m.cfg.Path("staging", fmt.Sprintf("upload-%d-%s", time.Now().Unix(), randID()))
	return d, os.MkdirAll(d, 0o755)
}
