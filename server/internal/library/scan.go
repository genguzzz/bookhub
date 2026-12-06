package library

import (
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"bookhub/internal/formats"
	"bookhub/internal/model"
	"bookhub/internal/tasks"
)

// candidate is a book file (or image folder) found in a library's storage.
type candidate struct {
	path   string // path in the storage (a local path, or an OpenList path)
	local  string // readable local copy, resolved by storage.local before reading ("" = not yet)
	size   int64
	mtime  int64
	folder bool
}

// knownFile is a book_file row.
type knownFile struct {
	id, bookID  int64
	path        string
	size, mtime int64
	pmd5        string
	status      string
}

type scanResult struct {
	added, updated, removed []int64
	moved, failed           int
	series                  map[int64]bool
}

func (r *scanResult) summary() string {
	parts := []string{}
	if len(r.added) > 0 {
		parts = append(parts, fmt.Sprintf("新增 %d", len(r.added)))
	}
	if len(r.updated) > 0 {
		parts = append(parts, fmt.Sprintf("更新 %d", len(r.updated)))
	}
	if r.moved > 0 {
		parts = append(parts, fmt.Sprintf("移动 %d", r.moved))
	}
	if len(r.removed) > 0 {
		parts = append(parts, fmt.Sprintf("缺失 %d", len(r.removed)))
	}
	if r.failed > 0 {
		parts = append(parts, fmt.Sprintf("无法读取 %d", r.failed))
	}
	if len(parts) == 0 {
		return "已扫描，没有变化"
	}
	return "已扫描：" + strings.Join(parts, "，")
}

// scanDir scans the library (dir "" = whole library, else that folder recursively).
func (m *Manager) scanDir(ctx context.Context, l *libRow, dir string, full, refresh bool, h *tasks.Handle) (*scanResult, error) {
	lock := m.lockScan(l.ID)
	lock.Lock()
	defer lock.Unlock()
	m.setState(l.ID, "scanning", "")
	defer m.restoreState(l.ID)

	scope := l.RootPath
	if dir != "" {
		scope = dir
	}
	if h != nil {
		h.Message("正在查找文件")
	}
	st := m.storageFor(l)
	cands, err := st.walk(ctx, l, scope, refresh)
	if err != nil {
		var ue *model.UserError
		if errors.As(err, &ue) {
			return nil, err
		}
		return nil, model.Errorf(model.CodeInternal, "无法读取文件夹：%s", scope).Wrap(err)
	}
	known, err := m.knownFiles(ctx, l.ID, scope)
	if err != nil {
		return nil, err
	}
	existsFn := exists
	if st.kind() == StorageOpenList { // the listing is authoritative for the scope: no call per file
		listed := map[string]bool{}
		for _, c := range cands {
			listed[c.path] = true
		}
		existsFn = func(p string) bool { return listed[p] }
	}
	res, err := m.reconcile(ctx, l, st, existsFn, cands, known, full, nil, 0, h)
	if err != nil {
		return nil, err
	}
	if dir == "" {
		m.db.ExecContext(ctx, `UPDATE library SET scanned_at = ? WHERE id = ?`, time.Now().Unix(), l.ID)
	}
	if n := len(res.added) + len(res.updated) + len(res.removed) + res.moved; n > 0 || dir == "" {
		log.Info("scan done", "library", l.Name, "scope", scope, "added", len(res.added), "updated", len(res.updated), "moved", res.moved, "missing", len(res.removed), "failed", res.failed)
	}
	return res, nil
}

func (m *Manager) restoreState(id int64) {
	m.mu.Lock()
	w := m.watchers[id]
	m.mu.Unlock()
	if w != nil && w.errMsg() != "" {
		m.setState(id, "watch_error", w.errMsg())
		return
	}
	m.setState(id, "idle", "")
}

// walkLibrary lists book files under scope. In comic libraries a folder that directly holds page
// images (and no book files) is one book of format "folder".
func walkLibrary(l *libRow, scope string) ([]candidate, error) {
	var out []candidate
	type dirInfo struct {
		images, books int
		size, mtime   int64
	}
	dirs := map[string]*dirInfo{}
	err := filepath.WalkDir(scope, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == scope {
				return err
			}
			log.Warn("scan: unreadable entry skipped", "path", p, "err", err)
			return nil
		}
		if d.IsDir() {
			if p != scope && isHidden(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if isHidden(d.Name()) || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		parent := filepath.Dir(p)
		di := dirs[parent]
		if di == nil {
			di = &dirInfo{}
			dirs[parent] = di
		}
		if formats.IsBookFile(d.Name()) {
			di.books++
			out = append(out, candidate{path: p, size: info.Size(), mtime: info.ModTime().Unix()})
		} else if formats.IsImageName(d.Name()) {
			di.images++
			di.size += info.Size()
			di.mtime = max(di.mtime, info.ModTime().Unix())
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if l.Kind == model.KindComic {
		for d, di := range dirs {
			if di.images > 0 && di.books == 0 && d != l.RootPath {
				out = append(out, candidate{path: d, size: di.size, mtime: di.mtime, folder: true})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return formats.NaturalLess(out[i].path, out[j].path) })
	return out, nil
}

func (m *Manager) knownFiles(ctx context.Context, libID int64, scope string) (map[string]*knownFile, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT id, book_id, path, size, mtime, partial_md5, status FROM book_file
		WHERE library_id = ? AND (path = ? OR substr(path, 1, length(?)) = ?)`, libID, scope, scope+"/", scope+"/")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*knownFile{}
	for rows.Next() {
		var k knownFile
		if err := rows.Scan(&k.id, &k.bookID, &k.path, &k.size, &k.mtime, &k.pmd5, &k.status); err != nil {
			return nil, err
		}
		out[k.path] = &k
	}
	return out, rows.Err()
}

// reconcile brings the DB in line with the candidates found in storage. hints maps a new file path to
// the book it must be attached to (import as another format of a book). existsFn tells whether a
// known path still exists (missing / move detection). New books join owner's personal library (0 = every admin's:
// a folder scan or the inbox, docs/MULTIUSER.md §1).
func (m *Manager) reconcile(ctx context.Context, l *libRow, st storage, existsFn func(string) bool, cands []candidate, known map[string]*knownFile, full bool, hints map[string]int64, owner int64, h *tasks.Handle) (*scanResult, error) {
	remote := st.kind() == StorageOpenList
	res := &scanResult{series: map[int64]bool{}}
	seen := map[string]bool{}
	var fresh, changed []candidate
	for _, c := range cands {
		k, ok := known[c.path]
		if !ok {
			fresh = append(fresh, c)
			continue
		}
		seen[c.path] = true
		// remote mtimes are not reliable: a remote file changed when its size did
		if full || k.size != c.size || (!remote && k.mtime != c.mtime) || k.status != "ok" {
			changed = append(changed, c)
		}
	}
	total := int64(len(fresh) + len(changed))
	var done int64
	step := func(p string) {
		done++
		if h != nil {
			h.Progress(done, &total, "files")
			h.Message(fmt.Sprintf("正在分析 %d/%d：%s", done, total, filepath.Base(p)))
		}
	}
	touched := map[int64]bool{}
	movedRows := map[int64]bool{}
	var err error
	for _, c := range fresh {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		step(c.path)
		if c.local, err = st.local(ctx, c); err != nil {
			log.Warn("scan: cannot read file", "path", c.path, "err", err)
			res.failed++
			continue
		}
		pmd5, err := partialMD5(c)
		if err != nil {
			log.Warn("scan: cannot read file", "path", c.path, "err", err)
			continue
		}
		if rowID, bookID, err := m.tryMove(ctx, l, c, pmd5, existsFn); err != nil {
			return nil, err
		} else if rowID > 0 {
			movedRows[rowID] = true
			res.moved++
			touched[bookID] = true
			res.updated = append(res.updated, bookID)
			continue
		}
		bookID, ok, err := m.addFile(ctx, l, c, pmd5, hints[c.path])
		if err != nil {
			return nil, err
		}
		if !ok {
			res.failed++
		}
		touched[bookID] = true
		res.added = append(res.added, bookID)
	}
	for _, c := range changed {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		step(c.path)
		k := known[c.path]
		if c.local, err = st.local(ctx, c); err != nil {
			log.Warn("scan: cannot read file", "path", c.path, "err", err)
			res.failed++
			continue
		}
		pmd5, err := partialMD5(c)
		if err != nil {
			log.Warn("scan: cannot read file", "path", c.path, "err", err)
			continue
		}
		ok, err := m.updateFile(ctx, l, k, c, pmd5)
		if err != nil {
			return nil, err
		}
		if !ok {
			res.failed++
		}
		touched[k.bookID] = true
		res.updated = append(res.updated, k.bookID)
	}
	// files that disappeared (rows moved above now point at their new path)
	gone := map[int64]bool{}
	for p, k := range known {
		if seen[p] || k.status == "missing" || movedRows[k.id] || existsFn(p) {
			continue
		}
		if _, err := m.db.ExecContext(ctx, `UPDATE book_file SET status = 'missing' WHERE id = ?`, k.id); err != nil {
			return nil, err
		}
		gone[k.bookID] = true
	}
	now := time.Now().Unix()
	for b := range gone {
		var ok int
		m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM book_file WHERE book_id = ? AND status != 'missing'`, b).Scan(&ok)
		if ok == 0 {
			m.db.ExecContext(ctx, `UPDATE book SET status = 'missing', deleted_at = COALESCE(deleted_at, ?), updated_at = ? WHERE id = ?`, now, now, b)
			res.removed = append(res.removed, b)
		} else {
			res.updated = append(res.updated, b)
		}
		touched[b] = true
	}
	for b := range touched {
		if err := m.Index(ctx, b); err != nil {
			log.Error("index failed", "book", b, "err", err)
		}
		var sid sql.NullInt64
		m.db.QueryRowContext(ctx, `SELECT series_id FROM book WHERE id = ?`, b).Scan(&sid)
		if sid.Valid {
			res.series[sid.Int64] = true
		}
	}
	m.grant(ctx, m.owners(ctx, owner), res.added)
	m.publishChanges(ctx, l.ID, res)
	return res, nil
}

func (m *Manager) publishChanges(ctx context.Context, libID int64, res *scanResult) {
	series := []int64{}
	for s := range res.series {
		series = append(series, s)
	}
	for _, c := range []struct {
		ids  []int64
		kind string
	}{{res.added, "added"}, {res.updated, "updated"}, {res.removed, "removed"}} {
		if len(c.ids) > 0 {
			m.publishChanged(ctx, libID, c.ids, series, c.kind)
		}
	}
}

func uniq(ids []int64) []int64 {
	seen := map[int64]bool{}
	out := []int64{}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// partialMD5 is KOReader's document hash (also our move detector together with the size):
// MD5 over 1 KiB samples at offsets 256 << 2i. Image folders hash their page names and sizes.
// Reads c.local.
func partialMD5(c candidate) (string, error) {
	h := md5.New()
	if c.folder {
		names, err := formats.FolderImages(c.local)
		if err != nil {
			return "", err
		}
		for _, n := range names {
			st, err := os.Stat(filepath.Join(c.local, n))
			if err != nil {
				return "", err
			}
			fmt.Fprintf(h, "%s:%d\n", n, st.Size())
		}
		return hex.EncodeToString(h.Sum(nil)), nil
	}
	f, err := os.Open(c.local)
	if err != nil {
		return "", err
	}
	defer f.Close()
	buf := make([]byte, 1024)
	for i := -1; i <= 10; i++ {
		var off int64
		if i < 0 {
			off = 1024 >> 2
		} else {
			off = 1024 << (2 * i)
		}
		n, err := f.ReadAt(buf, off)
		if n > 0 {
			h.Write(buf[:n])
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// FileMD5 is the full MD5 (matches Anna's Archive / LibGen ids); computed for imported files.
func FileMD5(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// tryMove matches a new file against a vanished file of the same library (same partial MD5 + size):
// the row is moved so progress, annotations and edits survive.
func (m *Manager) tryMove(ctx context.Context, l *libRow, c candidate, pmd5 string, existsFn func(string) bool) (int64, int64, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT id, book_id, path FROM book_file WHERE library_id = ? AND partial_md5 = ? AND size = ? AND path != ?`, l.ID, pmd5, c.size, c.path)
	if err != nil {
		return 0, 0, err
	}
	type row struct {
		id, book int64
		path     string
	}
	var match *row
	for rows.Next() {
		var r row
		rows.Scan(&r.id, &r.book, &r.path)
		if match == nil && !existsFn(r.path) {
			match = &r
		}
	}
	rows.Close()
	if match == nil {
		return 0, 0, nil
	}
	now := time.Now().Unix()
	if _, err := m.db.ExecContext(ctx, `UPDATE book_file SET path = ?, mtime = ?, status = 'ok' WHERE id = ?`, c.path, c.mtime, match.id); err != nil {
		return 0, 0, err
	}
	m.db.ExecContext(ctx, `UPDATE book SET status = CASE WHEN status = 'missing' THEN 'ok' ELSE status END,
		deleted_at = CASE WHEN status = 'missing' THEN NULL ELSE deleted_at END, updated_at = ? WHERE id = ?`, now, match.book)
	log.Info("file moved", "from", match.path, "to", c.path, "book", match.book)
	return match.id, match.book, nil
}

// analysis is what the scanner learns from one file.
type analysis struct {
	format   *formats.Format
	formatID string
	ext      *formats.Extracted
	errMsg   string // user-facing problem; the book/file gets status error
	coverID  int64
}

// analyse reads c.local (resolved by the caller).
func (m *Manager) analyse(ctx context.Context, c candidate, wantCover bool) analysis {
	var a analysis
	if c.folder {
		a.format = formats.ByID("folder")
	} else {
		f, err := formats.Detect(c.local)
		if err != nil {
			a.errMsg = model.AsUserError(err).Message
			a.formatID = strings.TrimPrefix(strings.ToLower(filepath.Ext(c.path)), ".")
			if a.formatID == "" {
				a.formatID = "unknown"
			}
			a.ext = &formats.Extracted{Identifiers: map[string]string{}}
			return a
		}
		a.format = f
	}
	a.formatID = a.format.ID
	e, err := a.format.Extract(c.local)
	if err != nil {
		log.Warn("metadata extraction failed", "path", c.path, "format", a.formatID, "err", err)
		a.errMsg = "无法读取文件内容：" + err.Error()
		e = &formats.Extracted{Identifiers: map[string]string{}}
	}
	a.ext = e
	if wantCover && a.errMsg == "" {
		a.coverID = m.findCover(ctx, c, a.format)
	}
	return a
}

// findCover: embedded cover, else an image next to the book (cover.jpg / <stem>.jpg; local storage only).
func (m *Manager) findCover(ctx context.Context, c candidate, f *formats.Format) int64 {
	if f.Cover != nil {
		data, ext, err := f.Cover(c.local)
		if err == nil {
			id, err := m.covers.Save(ctx, data, ext, "embedded")
			if err == nil {
				return id
			}
			log.Warn("embedded cover unusable", "path", c.path, "err", err)
		} else if !errors.Is(err, formats.ErrNoCover) {
			log.Warn("cover extraction failed", "path", c.path, "err", err)
		}
	}
	if c.folder || c.local != c.path {
		return 0
	}
	dir := filepath.Dir(c.path)
	for _, n := range []string{stem(c.path) + ".jpg", stem(c.path) + ".png", "cover.jpg", "cover.png", "folder.jpg"} {
		p := filepath.Join(dir, n)
		if data, err := os.ReadFile(p); err == nil {
			if id, err := m.covers.Save(ctx, data, strings.ToLower(filepath.Ext(n)), "file"); err == nil {
				return id
			}
		}
	}
	return 0
}

// addFile creates the book_file row and attaches it to a book: the hinted book, a book in the same
// folder with the same file stem (another format of the same title), or a new book.
func (m *Manager) addFile(ctx context.Context, l *libRow, c candidate, pmd5 string, hint int64) (int64, bool, error) {
	bookID := hint
	if bookID == 0 && l.Kind == model.KindEbook && !c.folder {
		bookID = m.sameStemBook(ctx, l.ID, c.path)
	}
	a := m.analyse(ctx, c, bookID == 0 || m.bookHasNoCover(ctx, bookID))
	now := time.Now().Unix()
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	if bookID == 0 {
		bookID, err = m.createBook(ctx, tx, l, c, a)
		if err != nil {
			return 0, false, err
		}
	} else if a.coverID > 0 {
		tx.ExecContext(ctx, `UPDATE book SET cover_id = ? WHERE id = ? AND cover_id IS NULL`, a.coverID, bookID)
	}
	status := "ok"
	if a.errMsg != "" {
		status = "error"
	}
	var pages any
	if a.ext.PageCount > 0 {
		pages = a.ext.PageCount
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO book_file (book_id, library_id, path, format, size, mtime, partial_md5, page_count, analysed_at, status, error_message)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, bookID, l.ID, c.path, a.formatID, c.size, c.mtime, pmd5, pages, now, status, nullStr(a.errMsg)); err != nil {
		return 0, false, fmt.Errorf("insert book_file %s: %w", c.path, err)
	}
	if hint != 0 || bookID != 0 {
		tx.ExecContext(ctx, `UPDATE book SET updated_at = ?, status = CASE WHEN status = 'missing' THEN 'ok' ELSE status END WHERE id = ?`, now, bookID)
	}
	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	if a.errMsg != "" {
		log.Warn("book file has a problem", "path", c.path, "problem", a.errMsg)
	}
	return bookID, a.errMsg == "", nil
}

func (m *Manager) bookHasNoCover(ctx context.Context, bookID int64) bool {
	var c sql.NullInt64
	m.db.QueryRowContext(ctx, `SELECT cover_id FROM book WHERE id = ?`, bookID).Scan(&c)
	return !c.Valid
}

func (m *Manager) sameStemBook(ctx context.Context, libID int64, p string) int64 {
	dir := filepath.Dir(p)
	rows, err := m.db.QueryContext(ctx, `SELECT book_id, path FROM book_file WHERE library_id = ? AND substr(path, 1, length(?)) = ?`, libID, dir+"/", dir+"/")
	if err != nil {
		return 0
	}
	defer rows.Close()
	want := strings.ToLower(stem(p))
	for rows.Next() {
		var id int64
		var fp string
		rows.Scan(&id, &fp)
		if filepath.Dir(fp) == dir && strings.ToLower(stem(fp)) == want {
			return id
		}
	}
	return 0
}

func (m *Manager) createBook(ctx context.Context, tx *sql.Tx, l *libRow, c candidate, a analysis) (int64, error) {
	e := a.ext
	title := strings.TrimSpace(e.Title)
	if title == "" {
		title = stem(c.path)
		if c.folder {
			title = filepath.Base(c.path)
		}
	}
	seriesName := strings.TrimSpace(e.Series)
	idx := e.SeriesIndex
	if l.Kind == model.KindComic && seriesName == "" {
		parent := filepath.Dir(c.path)
		if parent != l.RootPath && within(l.RootPath, parent) {
			seriesName = filepath.Base(parent)
		}
	}
	if seriesName != "" && idx == nil {
		idx = indexFromName(stem(c.path))
	}
	var seriesID any
	if seriesName != "" {
		sid, err := m.ensureSeries(ctx, tx, l.ID, l.Kind, seriesName)
		if err != nil {
			return 0, err
		}
		seriesID = sid
	}
	var idxArg any
	if idx != nil {
		idxArg = *idx
	}
	var cover any
	if a.coverID > 0 {
		cover = a.coverID
	}
	var pages any
	if e.PageCount > 0 {
		pages = e.PageCount
	}
	dir := "ltr"
	if e.RTL {
		dir = "rtl"
	}
	status := "ok"
	if a.errMsg != "" {
		status = "error"
	}
	now := time.Now().Unix()
	unit := bookUnit(e.Unit, stem(c.path), l.Kind, seriesName != "")
	var vol any
	if e.Volume != nil && unit == "chapter" {
		vol = *e.Volume
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO book (library_id, kind, title, sort_title, subtitle, description, language, publisher, published_date, isbn,
		series_id, series_index, cover_id, page_count, reading_direction, status, error_message, added_at, updated_at, unit, volume)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		l.ID, string(l.Kind), title, sortKey(title), nullStr(e.Subtitle), nullStr(e.Description), nullStr(e.Language), nullStr(e.Publisher),
		nullStr(e.Published), nullStr(e.ISBN), seriesID, idxArg, cover, pages, dir, status, nullStr(a.errMsg), now, now, unit, vol)
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	if err := setPeople(ctx, tx, id, e.Authors, e.People); err != nil {
		return 0, err
	}
	if err := setTags(ctx, tx, id, e.Tags); err != nil {
		return 0, err
	}
	if e.ISBN != "" {
		setExternalID(ctx, tx, "book", id, "isbn", e.ISBN)
	}
	for k, v := range e.Identifiers {
		if k != "web" && v != "" {
			setExternalID(ctx, tx, "book", id, k, v)
		}
	}
	return id, nil
}

// updateFile re-analyses a changed file and refreshes the unlocked fields of its book.
func (m *Manager) updateFile(ctx context.Context, l *libRow, k *knownFile, c candidate, pmd5 string) (bool, error) {
	var locked string
	var coverID sql.NullInt64
	if err := m.db.QueryRowContext(ctx, `SELECT locked_fields, cover_id FROM book WHERE id = ?`, k.bookID).Scan(&locked, &coverID); err != nil {
		return false, err
	}
	lockedF := jsonList(locked)
	a := m.analyse(ctx, c, !contains(lockedF, "cover"))
	now := time.Now().Unix()
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	status := "ok"
	if a.errMsg != "" {
		status = "error"
	}
	var pages any
	if a.ext.PageCount > 0 {
		pages = a.ext.PageCount
	}
	if _, err := tx.ExecContext(ctx, `UPDATE book_file SET format = ?, size = ?, mtime = ?, partial_md5 = ?, md5 = NULL, page_count = ?, analysed_at = ?, status = ?, error_message = ? WHERE id = ?`,
		a.formatID, c.size, c.mtime, pmd5, pages, now, status, nullStr(a.errMsg), k.id); err != nil {
		return false, err
	}
	if a.errMsg == "" {
		if err := m.applyExtracted(ctx, tx, l, k.bookID, a.ext, lockedF); err != nil {
			return false, err
		}
		if a.coverID > 0 {
			tx.ExecContext(ctx, `UPDATE book SET cover_id = ? WHERE id = ?`, a.coverID, k.bookID)
		}
	}
	// the book's status follows its files
	var bad int
	tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM book_file WHERE book_id = ? AND status = 'error'`, k.bookID).Scan(&bad)
	bstatus, bmsg := "ok", any(nil)
	if bad > 0 {
		bstatus, bmsg = "error", nullStr(a.errMsg)
	}
	tx.ExecContext(ctx, `UPDATE book SET status = ?, error_message = ?, deleted_at = CASE WHEN status = 'missing' THEN NULL ELSE deleted_at END, updated_at = ? WHERE id = ?`, bstatus, bmsg, now, k.bookID)
	return a.errMsg == "", tx.Commit()
}

// applyExtracted copies non-empty extracted values into the unlocked fields of a book.
func (m *Manager) applyExtracted(ctx context.Context, tx *sql.Tx, l *libRow, bookID int64, e *formats.Extracted, locked []string) error {
	set := func(field, col string, v string) {
		if v != "" && !contains(locked, field) {
			tx.ExecContext(ctx, `UPDATE book SET `+col+` = ? WHERE id = ?`, v, bookID)
		}
	}
	if e.Title != "" && !contains(locked, "title") {
		tx.ExecContext(ctx, `UPDATE book SET title = ? WHERE id = ?`, e.Title, bookID)
		if !contains(locked, "sortTitle") {
			tx.ExecContext(ctx, `UPDATE book SET sort_title = ? WHERE id = ?`, sortKey(e.Title), bookID)
		}
	}
	set("subtitle", "subtitle", e.Subtitle)
	set("description", "description", e.Description)
	set("language", "language", e.Language)
	set("publisher", "publisher", e.Publisher)
	set("publishedDate", "published_date", e.Published)
	set("isbn", "isbn", e.ISBN)
	if e.PageCount > 0 {
		tx.ExecContext(ctx, `UPDATE book SET page_count = ? WHERE id = ?`, e.PageCount, bookID)
	}
	if e.RTL && !contains(locked, "readingDirection") {
		tx.ExecContext(ctx, `UPDATE book SET reading_direction = 'rtl' WHERE id = ?`, bookID)
	}
	if len(e.Authors) > 0 && !contains(locked, "authors") {
		if err := setPeople(ctx, tx, bookID, e.Authors, e.People); err != nil {
			return err
		}
	}
	if len(e.Tags) > 0 && !contains(locked, "tags") {
		if err := setTags(ctx, tx, bookID, e.Tags); err != nil {
			return err
		}
	}
	if e.Series != "" && !contains(locked, "series") {
		sid, err := m.ensureSeries(ctx, tx, l.ID, l.Kind, e.Series)
		if err != nil {
			return err
		}
		var idx any
		if e.SeriesIndex != nil {
			idx = *e.SeriesIndex
		}
		tx.ExecContext(ctx, `UPDATE book SET series_id = ?, series_index = COALESCE(?, series_index) WHERE id = ?`, sid, idx, bookID)
		if e.Unit != "" {
			var vol any
			if e.Volume != nil && e.Unit == "chapter" {
				vol = *e.Volume
			}
			tx.ExecContext(ctx, `UPDATE book SET unit = ?, volume = ? WHERE id = ?`, e.Unit, vol, bookID)
		}
	}
	return nil
}

func (m *Manager) ensureSeries(ctx context.Context, tx queryer, libID int64, kind model.Kind, name string) (int64, error) {
	name = strings.TrimSpace(name)
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM series WHERE library_id = ? AND name = ?`, libID, name).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	now := time.Now().Unix()
	res, err := tx.ExecContext(ctx, `INSERT INTO series (library_id, kind, name, sort_name, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		libID, string(kind), name, sortKey(name), now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func ensurePerson(ctx context.Context, tx queryer, name string) (int64, error) {
	name = strings.TrimSpace(name)
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM person WHERE name = ?`, name).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO person (name, sort_name) VALUES (?, ?)`, name, sortKey(name))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// setPeople replaces a book's people: authors in order, then other roles.
func setPeople(ctx context.Context, tx queryer, bookID int64, authors []string, others []model.PersonRef) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM book_person WHERE book_id = ?`, bookID); err != nil {
		return err
	}
	pos := 0
	add := func(name, role string) error {
		if strings.TrimSpace(name) == "" {
			return nil
		}
		pid, err := ensurePerson(ctx, tx, name)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO book_person (book_id, person_id, role, position) VALUES (?, ?, ?, ?)`, bookID, pid, role, pos)
		pos++
		return err
	}
	for _, a := range authors {
		if err := add(a, "author"); err != nil {
			return err
		}
	}
	for _, p := range others {
		role := p.Role
		if role != "translator" && role != "illustrator" && role != "editor" {
			continue
		}
		if err := add(p.Name, role); err != nil {
			return err
		}
	}
	return nil
}

func setTags(ctx context.Context, tx queryer, bookID int64, tags []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM book_tag WHERE book_id = ?`, bookID); err != nil {
		return err
	}
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tag (name) VALUES (?)`, t); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO book_tag (book_id, tag_id) SELECT ?, id FROM tag WHERE name = ?`, bookID, t); err != nil {
			return err
		}
	}
	return setGenres(ctx, tx, bookID) // genres follow the tags
}

func setExternalID(ctx context.Context, tx queryer, entity string, id int64, provider, value string) {
	tx.ExecContext(ctx, `INSERT INTO external_id (entity, entity_id, provider, value) VALUES (?, ?, ?, ?)
		ON CONFLICT (entity, entity_id, provider) DO UPDATE SET value = excluded.value`, entity, id, provider, value)
}

// ScanFolder rescans one folder (called by the watcher after the debounce).
func (m *Manager) ScanFolder(ctx context.Context, libraryID int64, dir string) error {
	l, err := m.libraryRow(ctx, libraryID)
	if err != nil {
		return err
	}
	if !within(l.RootPath, dir) {
		return fmt.Errorf("%s is outside library %s", dir, l.RootPath)
	}
	// a folder that vanished: rescan its nearest existing parent
	for dir != l.RootPath && !exists(dir) {
		dir = filepath.Dir(dir)
	}
	if dir == l.RootPath {
		dir = ""
	}
	_, err = m.scanDir(ctx, l, dir, false, false, nil)
	return err
}

// scanPaths imports specific files (ingest): exact paths (stated by the caller, or stat'ed here),
// optional book hints.
func (m *Manager) scanPaths(ctx context.Context, l *libRow, paths []candidate, hints map[string]int64, owner int64) (*scanResult, error) {
	lock := m.lockScan(l.ID)
	lock.Lock()
	defer lock.Unlock()
	st := m.storageFor(l)
	var cands []candidate
	known := map[string]*knownFile{}
	for _, c := range paths {
		p := c.path
		if c.local == "" { // not stated by the caller
			var err error
			if c, err = st.stat(ctx, p); err != nil {
				return nil, err
			}
		}
		cands = append(cands, c)
		k, err := m.knownFiles(ctx, l.ID, p)
		if err != nil {
			return nil, err
		}
		if kf, ok := k[p]; ok {
			known[p] = kf
		}
	}
	return m.reconcile(ctx, l, st, func(p string) bool { return st.exists(ctx, p) }, cands, known, false, hints, owner, nil)
}
