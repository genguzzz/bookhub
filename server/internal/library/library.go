// Package library owns libraries on disk: watching (fsnotify), scanning, analysis (format registry),
// indexing (FTS5), the ingest queue and import into a library (docs/DESIGN.md §5), and the queries
// and edits of the catalogue (books, series, people, tags, collections, trash, reading state).
package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"bookhub/internal/config"
	"bookhub/internal/covers"
	"bookhub/internal/filecache"
	"bookhub/internal/logx"
	"bookhub/internal/metadata"
	"bookhub/internal/model"
	"bookhub/internal/openlist"
	"bookhub/internal/sources"
	"bookhub/internal/tasks"
)

var log = logx.Logger("library")

type Manager struct {
	cfg     *config.Config
	db      *sql.DB
	hub     *tasks.Hub
	tasks   *tasks.Manager
	meta    *metadata.Registry
	covers  *covers.Store
	sources *sources.Registry

	mu       sync.Mutex
	state    map[int64]libState
	scanLock map[int64]*sync.Mutex
	watchers map[int64]*watcher
	inbox    *watcher
	ctx      context.Context
	pages    *pageCache
	ol       *openlist.Client // nil when OPENLIST_URL is not set
	fcache   *filecache.Cache // local copies of remote book files
}

type libState struct {
	State   string
	Message string
}

func NewManager(cfg *config.Config, db *sql.DB, hub *tasks.Hub, tm *tasks.Manager, meta *metadata.Registry, cs *covers.Store, src *sources.Registry) *Manager {
	m := &Manager{cfg: cfg, db: db, hub: hub, tasks: tm, meta: meta, covers: cs, sources: src,
		state: map[int64]libState{}, scanLock: map[int64]*sync.Mutex{}, watchers: map[int64]*watcher{},
		ctx: context.Background(), pages: newPageCache(64),
		fcache: filecache.New(cfg.Path("cache", "files"), int64(cfg.FileCacheMB)<<20),
		ol: openlist.New(openlist.Options{URL: cfg.OpenListURL, PublicURL: cfg.OpenListPublicURL, Token: cfg.OpenListToken,
			TokenFile: cfg.OpenListTokenFile, Proxy: cfg.ProxyFunc("openlist")})}
	tm.SetImporter(m)
	tm.Register(model.TaskScan, m.runScan)
	tm.Register(model.TaskImport, m.runImport)
	tm.Register(model.TaskMetadata, m.runRefresh)
	tm.Register(model.TaskUpdateCheck, m.runUpdateCheck)
	return m
}

// Covers exposes the cover store (api serves /api/covers).
func (m *Manager) Covers() *covers.Store { return m.covers }

// Start runs one reconciliation scan per library (as tasks) and starts the watchers and the inbox
// watcher (data/inbox). Watch failures set the library state to watch_error with a message.
func (m *Manager) Start(ctx context.Context) error {
	m.ctx = ctx
	go m.backfillIndex(ctx)
	if err := RefreshSortKeys(ctx, m.db); err != nil {
		log.Error("sort keys not rebuilt", "err", err)
	}
	libs, err := m.libraryRows(ctx)
	if err != nil {
		return err
	}
	for _, l := range libs {
		if l.Storage == StorageOpenList { // root checked by the scan task (a remote call)
			if _, err := m.Scan(ctx, l.ID, false, 0); err != nil {
				log.Error("startup scan failed", "library", l.Name, "err", err)
			}
			continue
		}
		if !exists(l.RootPath) {
			m.setState(l.ID, "missing_root", "书库文件夹不存在："+l.RootPath)
			log.Warn("library root missing", "library", l.Name, "root", l.RootPath)
			continue
		}
		if l.Watch {
			m.startWatch(l)
		}
		if _, err := m.Scan(ctx, l.ID, false, 0); err != nil {
			log.Error("startup scan failed", "library", l.Name, "err", err)
		}
	}
	m.startInbox()
	if m.ol != nil {
		go m.remoteScanLoop(ctx)
	}
	return nil
}

func (m *Manager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, w := range m.watchers {
		w.close()
		delete(m.watchers, id)
	}
	if m.inbox != nil {
		m.inbox.close()
	}
}

func (m *Manager) setState(id int64, state, msg string) {
	m.mu.Lock()
	prev := m.state[id]
	m.state[id] = libState{State: state, Message: msg}
	m.mu.Unlock()
	if prev.State != state || prev.Message != msg {
		var mp *string
		if msg != "" {
			mp = &msg
		}
		m.hub.Publish(0, model.Event{Type: "library.scan", Data: map[string]any{"libraryId": id, "state": state, "message": mp}})
	}
}

func (m *Manager) getState(id int64) libState {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.state[id]
	if !ok {
		return libState{State: "idle"}
	}
	return s
}

func (m *Manager) lockScan(id int64) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.scanLock[id]
	if l == nil {
		l = &sync.Mutex{}
		m.scanLock[id] = l
	}
	return l
}

// libRow is a library as stored.
type libRow struct {
	ID            int64
	Name          string
	Kind          model.Kind
	RootPath      string
	Watch         bool
	AutoImport    bool
	NamingPattern string
	ScannedAt     sql.NullInt64
	Storage       string // local | openlist
}

const libCols = `id, name, kind, root_path, watch, auto_import, naming_pattern, scanned_at, storage`

func scanLib(sc interface{ Scan(...any) error }) (*libRow, error) {
	var l libRow
	err := sc.Scan(&l.ID, &l.Name, &l.Kind, &l.RootPath, &l.Watch, &l.AutoImport, &l.NamingPattern, &l.ScannedAt, &l.Storage)
	return &l, err
}

func (m *Manager) libraryRows(ctx context.Context) ([]*libRow, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT `+libCols+` FROM library ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*libRow
	for rows.Next() {
		l, err := scanLib(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (m *Manager) libraryRow(ctx context.Context, id int64) (*libRow, error) {
	l, err := scanLib(m.db.QueryRowContext(ctx, `SELECT `+libCols+` FROM library WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.Errorf(model.CodeNotFound, "没有这个书库")
	}
	return l, err
}

func (l *libRow) pattern() string {
	if strings.TrimSpace(l.NamingPattern) != "" {
		return l.NamingPattern
	}
	if l.Kind == model.KindComic {
		return "{series}/{series} - {index}.{ext}"
	}
	return "{author}/{title}.{ext}"
}

func (m *Manager) toLibrary(ctx context.Context, l *libRow) model.Library {
	out := model.Library{ID: l.ID, Name: l.Name, Kind: l.Kind, RootPath: l.RootPath, Watch: l.Watch,
		AutoImport: l.AutoImport, NamingPattern: l.pattern(), ScannedAt: timep(l.ScannedAt), Storage: l.Storage}
	m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM book WHERE library_id = ? AND deleted_at IS NULL`, l.ID).Scan(&out.BookCount)
	m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM series s WHERE library_id = ? AND EXISTS (SELECT 1 FROM book b WHERE b.series_id = s.id AND b.deleted_at IS NULL)`, l.ID).Scan(&out.SeriesCount)
	st := m.getState(l.ID)
	out.State = st.State
	if st.Message != "" {
		msg := st.Message
		out.StateMessage = &msg
	}
	return out
}

func (m *Manager) Libraries(ctx context.Context) ([]model.Library, error) {
	rows, err := m.libraryRows(ctx)
	if err != nil {
		return nil, err
	}
	out := []model.Library{}
	for _, l := range rows {
		out = append(out, m.toLibrary(ctx, l))
	}
	return out, nil
}

func (m *Manager) Library(ctx context.Context, id int64) (*model.Library, error) {
	l, err := m.libraryRow(ctx, id)
	if err != nil {
		return nil, err
	}
	out := m.toLibrary(ctx, l)
	return &out, nil
}

// LibraryInput is the body of POST/PATCH /api/libraries.
type LibraryInput struct {
	Name          *string     `json:"name"`
	Kind          *model.Kind `json:"kind"`
	RootPath      *string     `json:"rootPath"`
	Watch         *bool       `json:"watch"`
	AutoImport    *bool       `json:"autoImport"`
	NamingPattern *string     `json:"namingPattern"`
	Storage       *string     `json:"storage"` // create only: local (default) | openlist
}

// AllowedPath checks a folder against BOOKHUB_LIBRARY_ROOTS.
func (m *Manager) AllowedPath(p string) error {
	if len(m.cfg.LibraryRoots) == 0 {
		return nil
	}
	for _, r := range m.cfg.LibraryRoots {
		if within(filepath.Clean(r), p) {
			return nil
		}
	}
	return model.Errorf(model.CodeBadRequest, "文件夹不在允许的范围内（%s）", strings.Join(m.cfg.LibraryRoots, "、"))
}

func (m *Manager) CreateLibrary(ctx context.Context, in LibraryInput, userID int64) (*model.Library, error) {
	if in.Name == nil || strings.TrimSpace(*in.Name) == "" || in.Kind == nil || in.RootPath == nil {
		return nil, model.Errorf(model.CodeBadRequest, "需要名称、类型和文件夹")
	}
	if *in.Kind != model.KindEbook && *in.Kind != model.KindComic {
		return nil, model.Errorf(model.CodeBadRequest, "类型只能是 ebook 或 comic")
	}
	storage := StorageLocal
	if in.Storage != nil && *in.Storage != "" {
		storage = *in.Storage
	}
	var root string
	switch storage {
	case StorageLocal:
		var err error
		root, err = filepath.Abs(strings.TrimSpace(*in.RootPath))
		if err != nil {
			return nil, model.Errorf(model.CodeBadRequest, "文件夹路径无效")
		}
		if st, err := os.Stat(root); err != nil || !st.IsDir() {
			return nil, model.Errorf(model.CodeBadRequest, "文件夹不存在：%s", root)
		}
		if err := m.AllowedPath(root); err != nil {
			return nil, err
		}
	case StorageOpenList:
		root = path.Clean(strings.TrimSpace(*in.RootPath))
		if !path.IsAbs(root) || root == "/" {
			return nil, model.Errorf(model.CodeBadRequest, "OpenList 文件夹需要绝对路径（例如 /115/书库/书籍）")
		}
		rs := &remoteStorage{m: m}
		c, err := rs.client()
		if err != nil {
			return nil, err
		}
		if err := c.Mkdir(ctx, root); err != nil { // existing folder is fine
			return nil, olErr(err, root)
		}
		if !rs.isDir(ctx, root) {
			return nil, model.Errorf(model.CodeBadRequest, "OpenList 中不是文件夹：%s", root)
		}
		in.Watch = ptr(false) // remote folders are scanned, not watched
	default:
		return nil, model.Errorf(model.CodeBadRequest, "存储只能是 local 或 openlist")
	}
	var n int
	m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM library WHERE ? = root_path OR substr(?, 1, length(root_path) + 1) = root_path || '/' OR substr(root_path, 1, length(?)) = ?`,
		root, root, root+"/", root+"/").Scan(&n)
	if n > 0 {
		return nil, model.Errorf(model.CodeConflict, "这个文件夹已被其他书库使用（或与其他书库重叠）")
	}
	watch := in.Watch == nil || *in.Watch
	auto := in.AutoImport == nil || *in.AutoImport
	pattern := ""
	if in.NamingPattern != nil {
		pattern = strings.TrimSpace(*in.NamingPattern)
		if err := validPattern(pattern); err != nil {
			return nil, err
		}
	}
	res, err := m.db.ExecContext(ctx, `INSERT INTO library (name, kind, root_path, watch, auto_import, naming_pattern, created_at, storage) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		strings.TrimSpace(*in.Name), string(*in.Kind), root, watch, auto, pattern, time.Now().Unix(), storage)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	l, err := m.libraryRow(ctx, id)
	if err != nil {
		return nil, err
	}
	log.Info("library created", "library", l.Name, "root", root, "kind", l.Kind, "storage", storage)
	if l.Watch {
		m.startWatch(l)
	}
	if _, err := m.Scan(ctx, id, false, userID); err != nil {
		return nil, err
	}
	return m.Library(ctx, id)
}

func validPattern(p string) error {
	if p == "" {
		return nil
	}
	if !strings.Contains(p, "{ext}") || strings.Contains(p, "..") || strings.HasPrefix(p, "/") {
		return model.Errorf(model.CodeBadRequest, "命名规则必须包含 {ext}，且不能以 / 开头或包含 ..")
	}
	return nil
}

func (m *Manager) UpdateLibrary(ctx context.Context, id int64, in LibraryInput) (*model.Library, error) {
	l, err := m.libraryRow(ctx, id)
	if err != nil {
		return nil, err
	}
	if in.Name != nil {
		if strings.TrimSpace(*in.Name) == "" {
			return nil, model.Errorf(model.CodeBadRequest, "名称不能为空")
		}
		l.Name = strings.TrimSpace(*in.Name)
	}
	if in.AutoImport != nil {
		l.AutoImport = *in.AutoImport
	}
	if in.NamingPattern != nil {
		if err := validPattern(strings.TrimSpace(*in.NamingPattern)); err != nil {
			return nil, err
		}
		l.NamingPattern = strings.TrimSpace(*in.NamingPattern)
	}
	if l.Storage == StorageOpenList && in.Watch != nil && *in.Watch {
		return nil, model.Errorf(model.CodeBadRequest, "OpenList 书库不能监视文件夹，会每 6 小时扫描一次")
	}
	watchChanged := in.Watch != nil && *in.Watch != l.Watch
	if in.Watch != nil {
		l.Watch = *in.Watch
	}
	if _, err := m.db.ExecContext(ctx, `UPDATE library SET name = ?, watch = ?, auto_import = ?, naming_pattern = ? WHERE id = ?`,
		l.Name, l.Watch, l.AutoImport, l.NamingPattern, id); err != nil {
		return nil, err
	}
	if watchChanged {
		if l.Watch {
			m.startWatch(l)
		} else {
			m.stopWatch(id)
			m.setState(id, "idle", "")
		}
	}
	return m.Library(ctx, id)
}

// DeleteLibrary removes the library from bookhub; its files (on disk or in OpenList) are never touched.
func (m *Manager) DeleteLibrary(ctx context.Context, id int64) error {
	l, err := m.libraryRow(ctx, id)
	if err != nil {
		return err
	}
	m.stopWatch(id)
	ids, _ := collectIDs(m.db.QueryContext(ctx, `SELECT id FROM book WHERE library_id = ?`, id))
	if _, err := m.db.ExecContext(ctx, `DELETE FROM library WHERE id = ?`, id); err != nil {
		return err
	}
	for _, b := range ids {
		m.db.ExecContext(ctx, `DELETE FROM book_fts WHERE rowid = ?`, b)
		m.db.ExecContext(ctx, `DELETE FROM source_link WHERE entity = 'book' AND entity_id = ?`, b)
		m.db.ExecContext(ctx, `DELETE FROM external_id WHERE entity = 'book' AND entity_id = ?`, b)
	}
	m.mu.Lock()
	delete(m.state, id)
	m.mu.Unlock()
	log.Info("library removed", "library", l.Name, "books", len(ids))
	m.hub.Publish(0, model.Event{Type: "library.changed", Data: map[string]any{"libraryId": id, "bookIds": ids, "seriesIds": []int64{}, "change": "removed"}})
	return nil
}

// Dirs is GET /api/fs/dirs (folder picker for libraries); storage "openlist" lists OpenList folders.
func (m *Manager) Dirs(ctx context.Context, storage, p string) (map[string]any, error) {
	if storage == StorageOpenList {
		return m.remoteDirs(ctx, p)
	}
	if p == "" {
		if len(m.cfg.LibraryRoots) > 0 {
			return map[string]any{"path": "", "parent": nil, "dirs": m.cfg.LibraryRoots}, nil
		}
		p = "/"
	}
	p = filepath.Clean(p)
	if !filepath.IsAbs(p) {
		return nil, model.Errorf(model.CodeBadRequest, "需要绝对路径")
	}
	if err := m.AllowedPath(p); err != nil {
		return nil, err
	}
	ents, err := os.ReadDir(p)
	if err != nil {
		return nil, model.Errorf(model.CodeNotFound, "无法读取文件夹：%s", p).Wrap(err)
	}
	dirs := []string{}
	for _, e := range ents {
		if isHidden(e.Name()) {
			continue
		}
		if e.IsDir() || (e.Type()&os.ModeSymlink != 0 && isDir(filepath.Join(p, e.Name()))) {
			dirs = append(dirs, e.Name())
		}
	}
	var parent any
	if pp := filepath.Dir(p); pp != p && m.AllowedPath(pp) == nil {
		parent = pp
	}
	return map[string]any{"path": p, "parent": parent, "dirs": dirs}, nil
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

type scanPayload struct {
	LibraryID int64 `json:"libraryId"`
	Full      bool  `json:"full"`
	Refresh   bool  `json:"refresh,omitempty"` // remote storage: bypass OpenList's directory cache (user-started scans)
}

// Scan scans a whole library (full=true re-analyses unchanged files too) as a task.
func (m *Manager) Scan(ctx context.Context, libraryID int64, full bool, userID int64) (*model.Task, error) {
	l, err := m.libraryRow(ctx, libraryID)
	if err != nil {
		return nil, err
	}
	title := "扫描 " + l.Name
	if full {
		title = "完整扫描 " + l.Name
	}
	return m.tasks.Submit(ctx, model.TaskScan, title, userID, scanPayload{LibraryID: libraryID, Full: full, Refresh: userID != 0}, nil, nil)
}

func (m *Manager) runScan(ctx context.Context, h *tasks.Handle, raw json.RawMessage) error {
	var p scanPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	l, err := m.libraryRow(ctx, p.LibraryID)
	if err != nil {
		return err
	}
	if !m.storageFor(l).isDir(ctx, l.RootPath) {
		m.setState(l.ID, "missing_root", "书库文件夹不存在或无法访问："+l.RootPath)
		return tasks.Fail(model.CodeNotFound, "书库文件夹不存在或无法访问：%s", l.RootPath)
	}
	res, err := m.scanDir(ctx, l, "", p.Full, p.Refresh, h)
	if err != nil {
		return err
	}
	h.Result(func(r *model.TaskResult) { r.BookIDs = append(r.BookIDs, res.added...) })
	h.Message(res.summary())
	return nil
}
