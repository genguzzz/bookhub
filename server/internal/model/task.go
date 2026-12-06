package model

import "time"

type TaskKind string

const (
	TaskDownload    TaskKind = "download"
	TaskScan        TaskKind = "scan"
	TaskMetadata    TaskKind = "metadata"
	TaskImport      TaskKind = "import"
	TaskUpdateCheck TaskKind = "update_check"
)

type TaskStatus string

const (
	TaskQueued   TaskStatus = "queued"
	TaskRunning  TaskStatus = "running"
	TaskDone     TaskStatus = "done"
	TaskFailed   TaskStatus = "failed"
	TaskCanceled TaskStatus = "canceled"
)

type TaskProgress struct {
	Done  int64  `json:"done"`
	Total *int64 `json:"total"`
	Unit  string `json:"unit"` // bytes | pages | files | chapters
}

type TaskStep struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	State string `json:"state"` // pending | active | done | error | skipped
}

// Download task steps, in order (docs/DESIGN.md §6).
var DownloadSteps = []TaskStep{
	{Key: "download", Label: "下载", State: "pending"},
	{Key: "verify", Label: "校验", State: "pending"},
	{Key: "import", Label: "入库", State: "pending"},
	{Key: "metadata", Label: "元数据", State: "pending"},
	{Key: "index", Label: "索引", State: "pending"},
}

// Steps of a download from a BitTorrent source (docs/DESIGN.md §6 "Magnet downloads"). Picking the torrent happened in the client.
var TorrentSteps = []TaskStep{
	{Key: "pick", Label: "选种", State: "done"},
	{Key: "queue", Label: "添加到下载器", State: "pending"},
	{Key: "download", Label: "下载", State: "pending"},
	{Key: "fetch", Label: "取回文件", State: "pending"},
	{Key: "verify", Label: "校验", State: "pending"},
	{Key: "import", Label: "入库", State: "pending"},
	{Key: "metadata", Label: "元数据", State: "pending"},
	{Key: "index", Label: "索引", State: "pending"},
	{Key: "cleanup", Label: "清理", State: "pending"},
}

type TaskResult struct {
	BookIDs       []int64 `json:"bookIds"`
	SeriesID      *int64  `json:"seriesId"`
	IngestItemIDs []int64 `json:"ingestItemIds"`
}

type Task struct {
	ID         int64         `json:"id"`
	Kind       TaskKind      `json:"kind"`
	Status     TaskStatus    `json:"status"`
	Title      string        `json:"title"`
	Progress   *TaskProgress `json:"progress"`
	Speed      *float64      `json:"speed"`
	Steps      []TaskStep    `json:"steps"`
	Message    *string       `json:"message"`
	Error      *UserError    `json:"error"`
	Source     *SourceRef    `json:"source"`
	Result     *TaskResult   `json:"result"`
	CreatedAt  time.Time     `json:"createdAt"`
	UpdatedAt  time.Time     `json:"updatedAt"`
	FinishedAt *time.Time    `json:"finishedAt"`
	UserID     int64         `json:"-"` // who started it (0 = the system); events go to them and the admins
}

// DownloadRequest is the body of POST /api/downloads.
type DownloadRequest struct {
	SourceID   string   `json:"sourceId"`
	ItemID     string   `json:"itemId"`
	VariantID  string   `json:"variantId,omitempty"`
	ChapterIDs []string `json:"chapterIds,omitempty"`
	LibraryID  *int64   `json:"libraryId,omitempty"`
	AutoImport *bool    `json:"autoImport,omitempty"`
	Title      string   `json:"title,omitempty"`
}

// Event is one SSE event: Type plus the payload fields of docs/API.md §9, flattened into the JSON object.
type Event struct {
	Type string
	Data map[string]any
}
