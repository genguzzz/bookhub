// Package tasks runs long work (downloads, scans, imports, metadata refreshes, update checks) as
// persisted tasks whose every change is published on the SSE hub. No automatic retries: a failed
// task stays failed with an error + action until the user retries it (docs/DESIGN.md §6).
package tasks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"bookhub/internal/config"
	"bookhub/internal/logx"
	"bookhub/internal/model"
	"bookhub/internal/sources"
)

var log = logx.Logger("tasks")

// Importer is implemented by the library package: it turns a verified staging file into an
// ingest_item and, when approved, imports it (returns the new/updated book ids).
type Importer interface {
	CreateIngestItem(ctx context.Context, in IngestInput) (itemID int64, err error)
	// Approve imports an item; the new books join userID's personal library (0 = the system: every admin's).
	Approve(ctx context.Context, userID, itemID int64, libraryID *int64, addAsFormatOf *int64) (bookIDs []int64, err error)
	// StoreMatch returns the store book (or series) a source item stands for: source link, MD5, ISBN; nil when none.
	StoreMatch(ctx context.Context, it *model.SourceItem) *model.InLibrary
	// StoreChapter returns the store book of a downloaded comic chapter (0 = none).
	StoreChapter(ctx context.Context, sourceID, itemID, chapterID string) int64
	// AddToLibrary adds store books to a user's personal library within their quota (409 quota_exceeded).
	AddToLibrary(ctx context.Context, userID int64, bookIDs []int64) (added int, err error)
	// CheckRoom fails with quota_exceeded when a download of the item would add a work past the user's quota.
	CheckRoom(ctx context.Context, userID int64, sourceID, itemID string) error
	// DuplicateOf reports a book that already has the item's file (same MD5) or ISBN; such items are
	// never imported automatically.
	DuplicateOf(ctx context.Context, itemID int64) *model.BookRef
	// FillFromSource fills empty, unlocked book fields (description, publisher, tags, cover, …) from
	// the source item the user picked (the download task's Metadata step).
	FillFromSource(ctx context.Context, bookIDs []int64, item *model.SourceDetail) error
	// Enrich matches the books against the metadata providers and fills what is empty (Metadata step; failures
	// are logged, never fail the task).
	Enrich(ctx context.Context, bookIDs []int64)
	// Reindex rebuilds the search rows of the books and publishes library.changed (Index step).
	Reindex(ctx context.Context, bookIDs []int64) error
}

// IngestInput describes a file that landed in staging.
type IngestInput struct {
	TaskID      *int64
	UserID      int64  // who downloaded or uploaded it (0 = the inbox)
	Origin      string // download | inbox | upload
	StagingPath string
	FormatID    string
	Source      *model.SourceRef
	SourceItem  *model.SourceDetail // the picked item: its title and authors win over the file's metadata
	LibraryID   *int64
	AutoImport  bool
	// Comic chapter downloads carry the series and chapter numbering for the import path.
	Series      string
	SeriesIndex *float64
	ChapterID   string
	Title       string // chapter title (comics) or display title
}

// Runner executes one task kind. payload is the JSON stored with the task (re-used by retry).
type Runner func(ctx context.Context, h *Handle, payload json.RawMessage) error

type Manager struct {
	cfg      *config.Config
	db       *sql.DB
	hub      *Hub
	sources  *sources.Registry
	importer Importer

	mu      sync.Mutex
	runners map[model.TaskKind]Runner
	running map[int64]context.CancelFunc
	base    context.Context
	dlSlots chan struct{} // concurrent downloads
}

func NewManager(cfg *config.Config, db *sql.DB, hub *Hub, src *sources.Registry) *Manager {
	m := &Manager{cfg: cfg, db: db, hub: hub, sources: src,
		runners: map[model.TaskKind]Runner{}, running: map[int64]context.CancelFunc{},
		base: context.Background(), dlSlots: make(chan struct{}, 2)}
	m.runners[model.TaskDownload] = m.runDownload
	return m
}

// SetImporter breaks the import cycle library <-> tasks (library registers itself at startup).
func (m *Manager) SetImporter(imp Importer) { m.importer = imp }

// Register adds the runner of a task kind (library registers scan, import, metadata, update_check).
// The runners map is the single list of task kinds that can run and be retried.
func (m *Manager) Register(kind model.TaskKind, r Runner) {
	m.mu.Lock()
	m.runners[kind] = r
	m.mu.Unlock()
}

// Start resumes bookkeeping after a restart: tasks left "running" become failed with the action
// Retry (logged), queued tasks start again. Nothing is retried silently.
func (m *Manager) Start(ctx context.Context) error {
	m.base = ctx
	now := time.Now().UnixMilli()
	errJSON, _ := json.Marshal(model.Errorf(model.CodeInternal, "服务重启，任务已中断").WithAction(model.ActionRetry, "重试"))
	res, err := m.db.ExecContext(ctx, `UPDATE task SET status = 'failed', error = ?, message = NULL, updated_at = ?, finished_at = ? WHERE status = 'running'`, string(errJSON), now, now)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		log.Warn("tasks interrupted by restart marked failed", "count", n)
	}
	rows, err := m.db.QueryContext(ctx, `SELECT id FROM task WHERE status = 'queued' ORDER BY id`)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		m.launch(id)
	}
	return nil
}

// payload as stored in task.payload
type taskPayload struct {
	Source *model.SourceRef `json:"source,omitempty"`
	Data   json.RawMessage  `json:"data"`
}

// Submit inserts a queued task and starts it. steps may be nil.
func (m *Manager) Submit(ctx context.Context, kind model.TaskKind, title string, userID int64, payload any, source *model.SourceRef, steps []model.TaskStep) (*model.Task, error) {
	m.mu.Lock()
	_, ok := m.runners[kind]
	m.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("no runner for task kind %s", kind)
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	pl, _ := json.Marshal(taskPayload{Source: source, Data: data})
	if steps == nil {
		steps = []model.TaskStep{}
	}
	st, _ := json.Marshal(steps)
	now := time.Now().UnixMilli()
	var uid any
	if userID > 0 {
		uid = userID
	}
	res, err := m.db.ExecContext(ctx, `INSERT INTO task (kind, status, title, user_id, steps, payload, created_at, updated_at) VALUES (?, 'queued', ?, ?, ?, ?, ?, ?)`,
		string(kind), title, uid, string(st), string(pl), now, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	t, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	m.publishTask(t)
	m.launch(id)
	return t, nil
}

// SubmitDone records a task that finished at once (a download whose item is already on the server: the membership
// was added instead, docs/MULTIUSER.md §3), so it shows in the task list like any other.
func (m *Manager) SubmitDone(ctx context.Context, kind model.TaskKind, title string, userID int64, source *model.SourceRef, steps []model.TaskStep, message string, result *model.TaskResult) (*model.Task, error) {
	pl, _ := json.Marshal(taskPayload{Source: source, Data: json.RawMessage("null")})
	st, _ := json.Marshal(steps)
	res, _ := json.Marshal(result)
	now := time.Now().UnixMilli()
	var uid any
	if userID > 0 {
		uid = userID
	}
	r, err := m.db.ExecContext(ctx, `INSERT INTO task (kind, status, title, user_id, steps, message, payload, result, created_at, updated_at, finished_at)
		VALUES (?, 'done', ?, ?, ?, ?, ?, ?, ?, ?, ?)`, string(kind), title, uid, string(st), message, string(pl), string(res), now, now, now)
	if err != nil {
		return nil, err
	}
	id, _ := r.LastInsertId()
	t, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	m.publishTask(t)
	return t, nil
}

// publishTask sends task.updated to the task's user and the admins (a task names books and source items).
func (m *Manager) publishTask(t *model.Task) {
	m.hub.PublishTo(To(true, t.UserID), model.Event{Type: "task.updated", Data: map[string]any{"task": t}})
}

// launch runs a queued task in its own goroutine (cancelable through Cancel).
func (m *Manager) launch(id int64) {
	ctx, cancel := context.WithCancel(m.base)
	m.mu.Lock()
	m.running[id] = cancel
	m.mu.Unlock()
	go func() {
		defer func() {
			m.mu.Lock()
			delete(m.running, id)
			m.mu.Unlock()
			cancel()
		}()
		m.execute(ctx, id)
	}()
}

func (m *Manager) execute(ctx context.Context, id int64) {
	t, payload, err := m.load(ctx, id)
	if err != nil {
		log.Error("task load failed", "task", id, "err", err)
		return
	}
	m.mu.Lock()
	run := m.runners[t.Kind]
	m.mu.Unlock()
	h := &Handle{Task: t, m: m}
	if t.Kind == model.TaskDownload && !m.isTorrent(payload) { // a torrent waits on the downloader, not on a slot
		select {
		case m.dlSlots <- struct{}{}:
			defer func() { <-m.dlSlots }()
		case <-ctx.Done():
			m.finish(h, ctx.Err())
			return
		}
	}
	h.mu.Lock()
	t.Status = model.TaskRunning
	h.mu.Unlock()
	h.flush()
	var runErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				runErr = fmt.Errorf("panic: %v", r)
			}
		}()
		runErr = run(ctx, h, payload)
	}()
	m.finish(h, runErr)
}

func (m *Manager) finish(h *Handle, runErr error) {
	h.mu.Lock()
	t := h.Task
	now := time.Now().UTC().Truncate(time.Millisecond)
	t.FinishedAt = &now
	t.Speed = nil
	switch {
	case runErr == nil:
		t.Status = model.TaskDone
		t.Error = nil
		for i := range t.Steps {
			if t.Steps[i].State == "active" {
				t.Steps[i].State = "done"
			}
		}
	case errors.Is(runErr, context.Canceled):
		t.Status = model.TaskCanceled
		t.Message = strPtr("已取消")
		for i := range t.Steps {
			if t.Steps[i].State == "active" {
				t.Steps[i].State = "pending"
			}
		}
	default:
		t.Status = model.TaskFailed
		ue := model.AsUserError(runErr)
		if ue.Action == nil {
			ue = &model.UserError{Code: ue.Code, Message: ue.Message, Err: ue.Err}
			ue.WithAction(model.ActionRetry, "重试")
		}
		t.Error = ue
		t.Message = nil
		for i := range t.Steps {
			if t.Steps[i].State == "active" {
				t.Steps[i].State = "error"
			}
		}
		log.Warn("task failed", "task", t.ID, "kind", t.Kind, "title", t.Title, "code", ue.Code, "err", runErr)
	}
	h.mu.Unlock()
	h.flush()
}

func strPtr(s string) *string { return &s }

const taskCols = `id, kind, status, title, progress, steps, message, error, payload, result, created_at, updated_at, finished_at, COALESCE(user_id, 0)`

func scanTask(sc interface{ Scan(...any) error }) (*model.Task, json.RawMessage, error) {
	var t model.Task
	var progress, message, errJSON, result sql.NullString
	var steps, payload string
	var created, updated int64
	var finished sql.NullInt64
	if err := sc.Scan(&t.ID, &t.Kind, &t.Status, &t.Title, &progress, &steps, &message, &errJSON, &payload, &result, &created, &updated, &finished, &t.UserID); err != nil {
		return nil, nil, err
	}
	if progress.Valid {
		json.Unmarshal([]byte(progress.String), &t.Progress)
	}
	json.Unmarshal([]byte(steps), &t.Steps)
	if t.Steps == nil {
		t.Steps = []model.TaskStep{}
	}
	if message.Valid {
		t.Message = &message.String
	}
	if errJSON.Valid {
		json.Unmarshal([]byte(errJSON.String), &t.Error)
	}
	if result.Valid {
		json.Unmarshal([]byte(result.String), &t.Result)
	}
	var st taskPayload
	json.Unmarshal([]byte(payload), &st)
	t.Source = st.Source
	t.CreatedAt = time.UnixMilli(created).UTC()
	t.UpdatedAt = time.UnixMilli(updated).UTC()
	if finished.Valid {
		f := time.UnixMilli(finished.Int64).UTC()
		t.FinishedAt = &f
	}
	return &t, st.Data, nil
}

func (m *Manager) load(ctx context.Context, id int64) (*model.Task, json.RawMessage, error) {
	t, p, err := scanTask(m.db.QueryRowContext(ctx, `SELECT `+taskCols+` FROM task WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, model.Errorf(model.CodeNotFound, "没有这个任务")
	}
	return t, p, err
}

func (m *Manager) Get(ctx context.Context, id int64) (*model.Task, error) {
	t, _, err := m.load(ctx, id)
	return t, err
}

// GetFor is Get for an API caller: a user sees their own tasks, an admin every task.
func (m *Manager) GetFor(ctx context.Context, id, userID int64, admin bool) (*model.Task, error) {
	t, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if !admin && t.UserID != userID {
		return nil, model.Errorf(model.CodeNotFound, "没有这个任务")
	}
	return t, nil
}

// List: state "active" (queued+running) or "recent" (last 7 days, default); kind "" = all. userID > 0 limits it to
// that user's tasks (non-admins).
func (m *Manager) List(ctx context.Context, userID int64, state, kind string, limit int) ([]model.Task, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT ` + taskCols + ` FROM task WHERE 1=1`
	var args []any
	if userID > 0 {
		q += ` AND user_id = ?`
		args = append(args, userID)
	}
	switch state {
	case "active":
		q += ` AND status IN ('queued','running')`
	case "", "recent":
		q += ` AND created_at >= ?`
		args = append(args, time.Now().Add(-7*24*time.Hour).UnixMilli())
	default:
		return nil, model.Errorf(model.CodeBadRequest, "state 只能是 active 或 recent")
	}
	if kind != "" {
		q += ` AND kind = ?`
		args = append(args, kind)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := m.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Task{}
	for rows.Next() {
		t, _, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

func (m *Manager) Cancel(ctx context.Context, id int64) (*model.Task, error) {
	t, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if t.Status != model.TaskQueued && t.Status != model.TaskRunning {
		return nil, model.Errorf(model.CodeConflict, "任务已结束，不能取消")
	}
	m.mu.Lock()
	cancel := m.running[id]
	m.mu.Unlock()
	if cancel == nil {
		return nil, model.Errorf(model.CodeConflict, "任务没有在运行")
	}
	cancel()
	// wait briefly for the runner to record the cancellation
	for i := 0; i < 50; i++ {
		m.mu.Lock()
		_, still := m.running[id]
		m.mu.Unlock()
		if !still {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	return m.Get(ctx, id)
}

func (m *Manager) Retry(ctx context.Context, id int64) (*model.Task, error) {
	t, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if t.Status != model.TaskFailed && t.Status != model.TaskCanceled {
		return nil, model.Errorf(model.CodeConflict, "只有失败或已取消的任务可以重试")
	}
	for i := range t.Steps {
		if t.Steps[i].State != "done" {
			t.Steps[i].State = "pending"
		}
	}
	st, _ := json.Marshal(t.Steps)
	if _, err := m.db.ExecContext(ctx, `UPDATE task SET status = 'queued', error = NULL, message = NULL, steps = ?, updated_at = ?, finished_at = NULL WHERE id = ?`,
		string(st), time.Now().UnixMilli(), id); err != nil {
		return nil, err
	}
	t, err = m.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	log.Info("task retried", "task", id, "kind", t.Kind, "title", t.Title)
	m.publishTask(t)
	m.launch(id)
	return t, nil
}

func finished(s model.TaskStatus) bool {
	return s == model.TaskDone || s == model.TaskFailed || s == model.TaskCanceled
}

// Delete removes a finished task; the staging files of failed/canceled downloads go with it.
func (m *Manager) Delete(ctx context.Context, id int64) error {
	t, err := m.Get(ctx, id)
	if err != nil {
		return err
	}
	if !finished(t.Status) {
		return model.Errorf(model.CodeConflict, "任务还在进行，请先取消")
	}
	return m.remove(ctx, t)
}

func (m *Manager) remove(ctx context.Context, t *model.Task) error {
	if _, err := m.db.ExecContext(ctx, `DELETE FROM task WHERE id = ?`, t.ID); err != nil {
		return err
	}
	if t.Kind == model.TaskDownload && t.Status != model.TaskDone {
		m.dropTorrent(ctx, t.ID) // a failed or canceled magnet download leaves its torrent until the task goes
		m.removeStaging(t.ID)
	}
	m.hub.PublishTo(To(true, t.UserID), model.Event{Type: "task.removed", Data: map[string]any{"taskId": t.ID}})
	return nil
}

// removeStaging deletes data/staging/<id> unless an ingest item still waits on a file in it.
func (m *Manager) removeStaging(id int64) {
	dir := m.cfg.Path("staging", fmt.Sprint(id))
	var n int
	m.db.QueryRow(`SELECT COUNT(*) FROM ingest_item WHERE status = 'pending' AND substr(staging_path, 1, length(?)) = ?`, dir+string(os.PathSeparator), dir+string(os.PathSeparator)).Scan(&n)
	if n > 0 {
		return
	}
	if err := os.RemoveAll(dir); err != nil {
		log.Warn("remove staging failed", "dir", dir, "err", err)
	}
}

// ClearFinished removes finished tasks: userID > 0 only that user's (non-admins), else all.
func (m *Manager) ClearFinished(ctx context.Context, userID int64) error {
	rows, err := m.db.QueryContext(ctx, `SELECT `+taskCols+` FROM task WHERE status IN ('done','failed','canceled') AND (? = 0 OR user_id = ?)`, userID, userID)
	if err != nil {
		return err
	}
	var list []*model.Task
	for rows.Next() {
		t, _, err := scanTask(rows)
		if err != nil {
			rows.Close()
			return err
		}
		list = append(list, t)
	}
	rows.Close()
	for _, t := range list {
		if err := m.remove(ctx, t); err != nil {
			return err
		}
	}
	return nil
}

// Handle is given to a running task to report progress; every change is persisted and published
// as task.updated (progress throttled to one update per 250 ms, step changes immediately).
type Handle struct {
	Task *model.Task
	m    *Manager

	mu        sync.Mutex
	flushMu   sync.Mutex // one flush at a time: snapshots are persisted and published in the order they were taken
	lastFlush time.Time
	pending   *time.Timer
	speedAt   time.Time
	speedDone int64
}

const throttle = 250 * time.Millisecond

func (h *Handle) ID() int64 { return h.Task.ID }

// SetSteps replaces the step list (runners that build their steps at run time).
func (h *Handle) SetSteps(steps []model.TaskStep) {
	h.mu.Lock()
	h.Task.Steps = steps
	h.mu.Unlock()
	h.flush()
}

// Step sets a step's state ("pending" | "active" | "done" | "error" | "skipped").
func (h *Handle) Step(key, state string) {
	h.mu.Lock()
	for i := range h.Task.Steps {
		if h.Task.Steps[i].Key == key {
			h.Task.Steps[i].State = state
		}
	}
	h.mu.Unlock()
	h.flush()
}

// StepDone reports whether a step finished in an earlier run (retry resumes after it).
func (h *Handle) StepDone(key string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, s := range h.Task.Steps {
		if s.Key == key {
			return s.State == "done"
		}
	}
	return false
}

func (h *Handle) Progress(done int64, total *int64, unit string) {
	h.mu.Lock()
	h.Task.Progress = &model.TaskProgress{Done: done, Total: total, Unit: unit}
	if unit == "bytes" {
		now := time.Now()
		if h.speedAt.IsZero() || done < h.speedDone {
			h.speedAt, h.speedDone = now, done
		} else if d := now.Sub(h.speedAt); d >= time.Second {
			sp := float64(done-h.speedDone) / d.Seconds()
			h.Task.Speed = &sp
			h.speedAt, h.speedDone = now, done
		}
	}
	h.mu.Unlock()
	h.flushThrottled()
}

func (h *Handle) Message(msg string) {
	h.mu.Lock()
	if msg == "" {
		h.Task.Message = nil
	} else {
		h.Task.Message = &msg
	}
	h.mu.Unlock()
	h.flushThrottled()
}

func (h *Handle) SetTitle(title string) {
	h.mu.Lock()
	h.Task.Title = title
	h.mu.Unlock()
	h.flush()
}

// setSourceTitle updates the display title of the task's source item (memory + stored payload).
func (h *Handle) setSourceTitle(title string) {
	h.mu.Lock()
	if h.Task.Source != nil {
		h.Task.Source.Title = title
	}
	h.mu.Unlock()
	h.m.db.Exec(`UPDATE task SET payload = json_set(payload, '$.source.title', ?) WHERE id = ?`, title, h.Task.ID)
}

// Result updates the task result under the lock.
func (h *Handle) Result(fn func(r *model.TaskResult)) {
	h.mu.Lock()
	if h.Task.Result == nil {
		h.Task.Result = &model.TaskResult{BookIDs: []int64{}, IngestItemIDs: []int64{}}
	}
	fn(h.Task.Result)
	h.mu.Unlock()
	h.flush()
}

func (h *Handle) flushThrottled() {
	h.mu.Lock()
	wait := throttle - time.Since(h.lastFlush)
	if wait > 0 {
		if h.pending == nil {
			h.pending = time.AfterFunc(wait, h.flush)
		}
		h.mu.Unlock()
		return
	}
	h.mu.Unlock()
	h.flush()
}

// flush persists and publishes the current state. The throttle timer and the runner both flush; flushMu keeps
// a snapshot taken earlier from being published after a later one, and updatedAt strictly increases, so clients
// that keep the newest copy (newerTask) never fall back to an older state.
func (h *Handle) flush() {
	h.flushMu.Lock()
	defer h.flushMu.Unlock()
	h.mu.Lock()
	if h.pending != nil {
		h.pending.Stop()
		h.pending = nil
	}
	h.lastFlush = time.Now()
	t := *h.Task
	t.Steps = append([]model.TaskStep{}, h.Task.Steps...)
	if t.Progress != nil {
		p := *t.Progress
		t.Progress = &p
	}
	if t.Result != nil {
		r := *t.Result
		r.BookIDs = append([]int64{}, r.BookIDs...)
		r.IngestItemIDs = append([]int64{}, r.IngestItemIDs...)
		t.Result = &r
	}
	t.UpdatedAt = time.Now().UTC().Truncate(time.Millisecond)
	if !t.UpdatedAt.After(h.Task.UpdatedAt) {
		t.UpdatedAt = h.Task.UpdatedAt.Add(time.Millisecond)
	}
	h.Task.UpdatedAt = t.UpdatedAt
	h.mu.Unlock()

	var progress, errJSON, result, message any
	if t.Progress != nil {
		b, _ := json.Marshal(t.Progress)
		progress = string(b)
	}
	if t.Error != nil {
		b, _ := json.Marshal(t.Error)
		errJSON = string(b)
	}
	if t.Result != nil {
		b, _ := json.Marshal(t.Result)
		result = string(b)
	}
	if t.Message != nil {
		message = *t.Message
	}
	steps, _ := json.Marshal(t.Steps)
	var fin any
	if t.FinishedAt != nil {
		fin = t.FinishedAt.UnixMilli()
	}
	if _, err := h.m.db.Exec(`UPDATE task SET status = ?, title = ?, progress = ?, steps = ?, message = ?, error = ?, result = ?, updated_at = ?, finished_at = ? WHERE id = ?`,
		string(t.Status), t.Title, progress, string(steps), message, errJSON, result, t.UpdatedAt.UnixMilli(), fin, t.ID); err != nil {
		log.Error("task persist failed", "task", t.ID, "err", err)
	}
	h.m.publishTask(&t)
}

// Fail is a helper for runners: a user error with the retry action.
func Fail(code, format string, a ...any) *model.UserError {
	return model.Errorf(code, format, a...).WithAction(model.ActionRetry, "重试")
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

func safeName(s string) string {
	s = strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|', 0:
			return '_'
		}
		if r < 32 {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	s = strings.Trim(s, ". ")
	if len(s) > 180 {
		r := []rune(s)
		for len(string(r)) > 180 {
			r = r[:len(r)-1]
		}
		s = string(r)
	}
	if s == "" {
		s = "untitled"
	}
	return s
}
