package tasks

// Magnet downloads (docs/DESIGN.md §6 "Magnet downloads", docs/SOURCES.md "prowlarr"): the torrent runs on the
// configured qBittorrent, saving into BOOKHUB_QB_SAVE_PATH; the server follows it by polling qBittorrent (clients
// still get task.updated over SSE), pulls each finished book file through the OpenList that serves that folder into
// staging, and imports every file through the normal ingest. Then qBittorrent removes the torrent with its files
// (a multi-file torrent's root folder included) unless BOOKHUB_QB_KEEP is set. There is no per-task folder: the
// downloader creates folders as its own user, and OpenList, which only needs to read, could not remove them.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"bookhub/internal/formats"
	"bookhub/internal/model"
	"bookhub/internal/openlist"
	"bookhub/internal/qbit"
)

// TorrentPoll is how often a running magnet download asks qBittorrent for its state (tests shorten it).
var TorrentPoll = 5 * time.Second

// TorrentMinute is the unit of BOOKHUB_QB_STALL_MINUTES / BOOKHUB_QB_METADATA_MINUTES (tests shorten it).
var TorrentMinute = time.Minute

// torrentState is kept in staging/<task>/torrent.json so a retry (or deleting the task) finds the torrent again.
type torrentState struct {
	Hash     string         `json:"hash"`
	SavePath string         `json:"savePath"` // on the downloader
	ListDir  string         `json:"listDir"`  // the same folder in OpenList
	Files    []torrentFile  `json:"files"`    // selected book files (nil until the file list is known)
	Fetched  map[int]string `json:"fetched"`  // file index → staging path
	Skipped  []string       `json:"skipped,omitempty"`
}

type torrentFile struct {
	Index int    `json:"index"`
	Name  string `json:"name"` // path inside the save path
	Size  int64  `json:"size"`
}

func torrentStatePath(dir string) string { return filepath.Join(dir, "torrent.json") }

func loadTorrentState(dir string) *torrentState {
	st := &torrentState{}
	if b, err := os.ReadFile(torrentStatePath(dir)); err == nil {
		json.Unmarshal(b, st)
	}
	if st.Fetched == nil {
		st.Fetched = map[int]string{}
	}
	return st
}

func (st *torrentState) save(dir string) error {
	b, _ := json.Marshal(st)
	return os.WriteFile(torrentStatePath(dir), b, 0o644)
}

func (m *Manager) qbClient() *qbit.Client {
	c := m.cfg
	return qbit.New(qbit.Options{URL: c.QBURL, User: c.QBUser, Password: c.QBPassword, Proxy: c.ProxyFunc("qbittorrent")})
}

func (m *Manager) torrentList() *openlist.Client {
	c := m.cfg
	return openlist.New(openlist.Options{URL: c.QBOpenListURL, Token: c.QBOpenListToken, TokenFile: c.QBOpenListTokenFile, Proxy: c.ProxyFunc("openlist")})
}

// isTorrent reports whether a download task's payload names a BitTorrent source.
func (m *Manager) isTorrent(raw json.RawMessage) bool {
	var p downloadPayload
	if json.Unmarshal(raw, &p) != nil || m.sources == nil {
		return false
	}
	src, ok := m.sources.Get(p.Req.SourceID)
	if !ok {
		return false
	}
	_, ok = src.(model.TorrentFetcher)
	return ok
}

// qbFail turns a downloader failure into the task error (the log line is written by finish).
func qbFail(err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	var ue *model.UserError
	if errors.As(err, &ue) {
		return err
	}
	if errors.Is(err, qbit.ErrLogin) {
		return model.Errorf(model.CodeSourceError, "qBittorrent 拒绝了登录，请检查 BOOKHUB_QB_USER / BOOKHUB_QB_PASSWORD").
			WithAction(model.ActionSettings, "打开设置").Wrap(err)
	}
	return Fail(model.CodeSourceError, "未能连接下载器 qBittorrent").Wrap(err)
}

func (m *Manager) downloadTorrent(ctx context.Context, h *Handle, p downloadPayload, tf model.TorrentFetcher, detail *model.SourceDetail, dir string) error {
	if miss := m.cfg.TorrentMissing(); miss != "" {
		return model.Errorf(model.CodeSourceError, "还没有配置下载器（%s）", miss).WithAction(model.ActionSettings, "打开设置")
	}
	qb, ol := m.qbClient(), m.torrentList()
	st := loadTorrentState(dir)
	// the item as an import sees it: a torrent's title names the release, not the book, so the files' own metadata
	// (or their names) give titles and authors
	item := *detail
	item.Title, item.Authors, item.Tags = "", nil, []string{}
	if h.StepDone("import") && h.Task.Result != nil {
		if err := m.finishImport(ctx, h, h.Task.Result.BookIDs, &item); err != nil {
			return err
		}
		return m.cleanupTorrent(ctx, h, qb, st)
	}

	// 添加到下载器 (also when a retry finds the torrent gone from qBittorrent)
	h.Step("queue", "active")
	h.Message("正在添加到下载器")
	if err := m.ensureTorrent(ctx, h, qb, tf, p, st, dir); err != nil {
		return err
	}
	h.Step("queue", "done")

	if !h.StepDone("download") {
		h.Step("download", "active")
		if err := m.followTorrent(ctx, h, qb, p, st, dir); err != nil {
			return err
		}
		h.Step("download", "done")
	}

	h.Step("fetch", "active")
	if err := m.fetchTorrentFiles(ctx, h, ol, st, dir); err != nil {
		return err
	}
	h.Step("fetch", "done")

	h.Step("verify", "active")
	h.Message("正在校验文件")
	type good struct {
		f    torrentFile
		path string
		fmt  *formats.Format
	}
	var files []good
	st.Skipped = nil
	for _, f := range st.Files {
		sp := st.Fetched[f.Index]
		ff, err := formats.Detect(sp)
		if err != nil {
			msg := model.AsUserError(err).Message
			log.Warn("torrent file not a book", "task", h.ID(), "file", f.Name, "err", err)
			st.Skipped = append(st.Skipped, path.Base(f.Name)+"（"+msg+"）")
			continue
		}
		np, err := canonicalExt(sp, ff)
		if err != nil {
			return err
		}
		st.Fetched[f.Index] = np
		files = append(files, good{f, np, ff})
	}
	st.save(dir)
	if len(files) == 0 {
		return Fail(model.CodeUnsupportedFormat, "下载的文件都不是能识别的书：%s", strings.Join(st.Skipped, "；"))
	}
	h.Step("verify", "done")

	auto := p.Req.AutoImport == nil || *p.Req.AutoImport
	libID := p.LibraryID
	tid := h.ID()
	h.Step("import", "active")
	series := seriesName(detail.Title)
	var bookIDs []int64
	waiting := 0
	for i, g := range files {
		h.Message(fmt.Sprintf("正在入库 %d/%d：%s", i+1, len(files), path.Base(g.f.Name)))
		in := IngestInput{TaskID: &tid, Origin: "download", StagingPath: g.path, FormatID: g.fmt.ID,
			Source: h.Task.Source, SourceItem: &item, LibraryID: &libID, AutoImport: auto}
		if p.Kind == model.KindComic {
			in.Series = series
			in.SeriesIndex = volumeOf(detail, g.f, i)
		}
		itemID, err := m.importer.CreateIngestItem(ctx, in)
		if err != nil {
			return err
		}
		h.Result(func(r *model.TaskResult) { r.IngestItemIDs = appendUnique(r.IngestItemIDs, itemID) })
		if !auto {
			continue
		}
		if dup := m.importer.DuplicateOf(ctx, itemID); dup != nil {
			waiting++
			continue
		}
		ids, err := m.importer.Approve(ctx, itemID, &libID, nil)
		if err != nil {
			return err
		}
		bookIDs = append(bookIDs, ids...)
	}
	unit := "本"
	if p.Kind == model.KindComic {
		unit = "卷"
	}
	var notes []string
	if waiting > 0 {
		notes = append(notes, fmt.Sprintf("%d %s书库里已有，已放入待入库", waiting, unit))
	}
	if len(st.Skipped) > 0 {
		notes = append(notes, fmt.Sprintf("%d 个文件未能识别：%s", len(st.Skipped), strings.Join(st.Skipped, "；")))
	}
	if !auto {
		h.Step("import", "skipped")
		h.Step("metadata", "skipped")
		h.Step("index", "skipped")
		if err := m.cleanupTorrent(ctx, h, qb, st); err != nil {
			return err
		}
		h.Message(strings.Join(append([]string{fmt.Sprintf("已下载 %d 个文件，等待在待入库中确认", len(files))}, notes...), "；"))
		return nil
	}
	if len(bookIDs) == 0 && waiting > 0 {
		h.Step("import", "skipped")
		h.Step("metadata", "skipped")
		h.Step("index", "skipped")
	} else if err := m.finishImport(ctx, h, bookIDs, &item); err != nil {
		return err
	}
	if err := m.cleanupTorrent(ctx, h, qb, st); err != nil {
		return err
	}
	n := 0
	if r := h.Task.Result; r != nil {
		n = len(r.BookIDs) // formats of one book (EPUB + MOBI of a pack) count once
	}
	h.Message(strings.Join(append([]string{fmt.Sprintf("已入库 %d %s", n, unit)}, notes...), "；"))
	return nil
}

// ensureTorrent adds the torrent to qBittorrent unless it is there already (a retry, or the same torrent added by
// hand), then waits briefly until qBittorrent lists it.
func (m *Manager) ensureTorrent(ctx context.Context, h *Handle, qb *qbit.Client, tf model.TorrentFetcher, p downloadPayload, st *torrentState, dir string) error {
	if st.Hash != "" {
		t, err := qb.Info(ctx, st.Hash)
		if err != nil {
			return qbFail(err)
		}
		if t != nil {
			return nil
		}
		if h.StepDone("download") {
			// the files were finished but the torrent is gone: they can only come back by downloading again
			h.Step("download", "pending")
			h.Step("fetch", "pending")
		}
	}
	t, err := tf.Torrent(ctx, p.Req.ItemID)
	if err != nil {
		return withRetry(err)
	}
	if t.InfoHash == "" {
		return Fail(model.CodeSourceError, "这个种子没有 info hash，无法交给下载器")
	}
	st.Hash = strings.ToLower(t.InfoHash)
	st.Files = nil // a fresh torrent: select its files again (files already fetched stay)
	st.SavePath = m.cfg.QBSavePath
	st.ListDir = m.cfg.QBOpenListPath
	if err := st.save(dir); err != nil {
		return err
	}
	if cur, err := qb.Info(ctx, st.Hash); err != nil {
		return qbFail(err)
	} else if cur != nil {
		if cur.SavePath != "" && strings.TrimRight(cur.SavePath, "/") != st.SavePath {
			return Fail(model.CodeConflict, "下载器里已经有这个种子（保存在 %s），请先在 qBittorrent 里删除它", cur.SavePath)
		}
		return nil
	}
	if err := qb.Add(ctx, t.Magnet, t.File, st.SavePath, m.cfg.QBCategory); err != nil {
		return qbFail(err)
	}
	log.Info("torrent added", "task", h.ID(), "hash", st.Hash, "file", len(t.File) > 0)
	for i := 0; i < 10; i++ {
		cur, err := qb.Info(ctx, st.Hash)
		if err != nil {
			return qbFail(err)
		}
		if cur != nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return Fail(model.CodeSourceError, "下载器没有接受这个种子")
}

// followTorrent waits for the selected files, selecting them as soon as the file list is known. Fails on a magnet
// whose file list does not arrive, on a download without progress, and on a downloader error.
func (m *Manager) followTorrent(ctx context.Context, h *Handle, qb *qbit.Client, p downloadPayload, st *torrentState, dir string) error {
	start := time.Now()
	lastDone, lastMove := int64(-1), time.Now()
	metaWait := time.Duration(m.cfg.QBMetadataMinutes) * TorrentMinute
	stall := time.Duration(m.cfg.QBStallMinutes) * TorrentMinute
	for {
		t, err := qb.Info(ctx, st.Hash)
		if err != nil {
			return qbFail(err)
		}
		if t == nil {
			return Fail(model.CodeSourceError, "下载器里找不到这个种子（可能被手动删除了），重试会重新添加")
		}
		switch {
		case t.State == "error" || t.State == "missingFiles":
			return Fail(model.CodeSourceError, "下载器报告错误（%s），请在 qBittorrent 里查看", t.State)
		case !t.HasMetadata():
			if time.Since(start) > metaWait {
				return Fail(model.CodeSourceError, "%d 分钟内没有拿到种子信息：没有可用的节点，换一个做种多的结果试试", m.cfg.QBMetadataMinutes)
			}
			h.Message(fmt.Sprintf("正在获取种子信息（已等待 %s，节点 %d）", since(start), t.NumSeeds+t.NumLeechs))
		default:
			if st.Files == nil {
				if err := m.selectTorrentFiles(ctx, h, qb, p, st, dir); err != nil {
					return err
				}
				continue
			}
			files, err := qb.Files(ctx, st.Hash)
			if err != nil {
				return qbFail(err)
			}
			byIndex := map[int]qbit.File{}
			for _, f := range files {
				byIndex[f.Index] = f
			}
			var done, total int64
			finished := true
			for _, f := range st.Files {
				qf := byIndex[f.Index]
				total += f.Size
				done += int64(qf.Progress * float64(f.Size))
				if qf.Progress < 1 {
					finished = false
				}
			}
			h.Progress(done, &total, "bytes")
			if finished {
				return nil
			}
			if done > lastDone {
				lastDone, lastMove = done, time.Now()
			} else if time.Since(lastMove) > stall {
				return Fail(model.CodeSourceError, "下载停滞：%d 分钟没有进度（做种 %d），可重试继续等待或换一个结果", m.cfg.QBStallMinutes, t.NumSeeds)
			}
			pct := 0.0
			if total > 0 {
				pct = float64(done) * 100 / float64(total)
			}
			h.Message(fmt.Sprintf("正在下载 %.0f%%（%s/%s，做种 %d）", pct, humanBytes(done), humanBytes(total), t.NumSeeds))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(TorrentPoll):
		}
	}
}

func since(t time.Time) string {
	d := time.Since(t).Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%d 秒", int(d.Seconds()))
	}
	return fmt.Sprintf("%d 分钟", int(d.Minutes()))
}

// selectTorrentFiles picks the files the request names ("all" = every book file of the library's kind, "f<n>" =
// file n) and sets every other file to "do not download".
func (m *Manager) selectTorrentFiles(ctx context.Context, h *Handle, qb *qbit.Client, p downloadPayload, st *torrentState, dir string) error {
	files, err := qb.Files(ctx, st.Hash)
	if err != nil {
		return qbFail(err)
	}
	ids := p.Req.ChapterIDs
	if p.Req.VariantID != "" {
		ids = []string{p.Req.VariantID}
	}
	want := map[int]bool{}
	all := false
	for _, id := range ids {
		if id == "all" {
			all = true
		} else if n, err := strconv.Atoi(strings.TrimPrefix(id, "f")); err == nil && strings.HasPrefix(id, "f") {
			want[n] = true
		}
	}
	var sel []torrentFile
	var skip []int
	for _, f := range files {
		ok := formats.ForLibrary(p.Kind, f.Name, f.Size) != nil && (all || want[f.Index])
		if ok {
			sel = append(sel, torrentFile{Index: f.Index, Name: f.Name, Size: f.Size})
		} else {
			skip = append(skip, f.Index)
		}
	}
	if len(sel) == 0 {
		names := make([]string, 0, 5)
		for i, f := range files {
			if i == 5 {
				names = append(names, "…")
				break
			}
			names = append(names, path.Base(f.Name))
		}
		// nothing to import: the torrent is of no use, take it off the downloader
		if err := qb.Delete(ctx, st.Hash, true); err != nil {
			log.Warn("remove torrent without book files", "task", h.ID(), "err", err)
		}
		st.Hash = ""
		st.save(dir)
		return model.Errorf(model.CodeUnsupportedFormat, "种子里没有可入库的书籍文件（共 %d 个文件：%s），已从下载器删除", len(files), strings.Join(names, "、"))
	}
	if len(sel) > 0 && len(want) > 0 && len(sel) < len(want) {
		log.Warn("torrent: some picked files are not book files", "task", h.ID(), "picked", len(want), "kept", len(sel))
	}
	if err := qb.SetPriority(ctx, st.Hash, skip, 0); err != nil {
		return qbFail(err)
	}
	st.Files = sel
	log.Info("torrent files selected", "task", h.ID(), "selected", len(sel), "skipped", len(skip))
	return st.save(dir)
}

// fetchTorrentFiles copies every selected file from the downloader's folder (through OpenList) into staging.
func (m *Manager) fetchTorrentFiles(ctx context.Context, h *Handle, ol *openlist.Client, st *torrentState, dir string) error {
	var total, done int64
	for _, f := range st.Files {
		total += f.Size
	}
	refreshed := map[string]bool{}
	fdir := filepath.Join(dir, "files")
	if err := os.MkdirAll(fdir, 0o755); err != nil {
		return err
	}
	for i, f := range st.Files {
		if sp, ok := st.Fetched[f.Index]; ok {
			if _, err := os.Stat(sp); err == nil {
				done += f.Size
				continue
			}
		}
		remote := st.ListDir + "/" + f.Name
		if parent := path.Dir(remote); !refreshed[parent] {
			// OpenList caches folder listings; the files appeared after the last listing
			if _, err := ol.List(ctx, parent, true); err != nil {
				log.Warn("openlist refresh", "dir", parent, "err", err)
			}
			refreshed[parent] = true
		}
		h.Message(fmt.Sprintf("正在取回 %d/%d：%s", i+1, len(st.Files), path.Base(f.Name)))
		// one folder per file index: the name stays the file's own (an import without metadata takes its stem)
		dst := filepath.Join(fdir, strconv.Itoa(f.Index), safeName(path.Base(f.Name)))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		out, err := os.Create(dst + ".part")
		if err != nil {
			return err
		}
		pw := &progressWriter{w: out, report: func(n int64) { h.Progress(done+n, &total, "bytes") }}
		n, err := ol.Download(ctx, remote, pw)
		cerr := out.Close()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if openlist.IsNotFound(err) {
				return Fail(model.CodeSourceError, "OpenList 里找不到下载好的文件 %s，请检查 BOOKHUB_QB_OPENLIST_PATH 是否对应 BOOKHUB_QB_SAVE_PATH", remote).Wrap(err)
			}
			return Fail(model.CodeSourceError, "未能从 OpenList 取回 %s", path.Base(f.Name)).Wrap(err)
		}
		if cerr != nil {
			return cerr
		}
		if n != f.Size {
			return Fail(model.CodeSourceError, "取回的 %s 不完整：%s/%s", path.Base(f.Name), humanBytes(n), humanBytes(f.Size))
		}
		if err := os.Rename(dst+".part", dst); err != nil {
			return err
		}
		done += f.Size
		st.Fetched[f.Index] = dst
		if err := st.save(dir); err != nil {
			return err
		}
	}
	h.Progress(done, &total, "bytes")
	return nil
}

type progressWriter struct {
	w      interface{ Write([]byte) (int, error) }
	n      int64
	report func(int64)
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.n += int64(n)
	p.report(p.n)
	return n, err
}

// cleanupTorrent removes the torrent with its files from the downloader, unless BOOKHUB_QB_KEEP is set. A failure here does not undo the import: the step shows 出错 and the message
// says what is left behind.
func (m *Manager) cleanupTorrent(ctx context.Context, h *Handle, qb *qbit.Client, st *torrentState) error {
	if m.cfg.QBKeep {
		h.Step("cleanup", "skipped")
		return nil
	}
	h.Step("cleanup", "active")
	if err := removeTorrent(ctx, qb, st); err != nil {
		log.Warn("torrent cleanup failed", "task", h.ID(), "hash", st.Hash, "err", err)
		h.Step("cleanup", "error")
		return nil
	}
	h.Step("cleanup", "done")
	return nil
}

func removeTorrent(ctx context.Context, qb *qbit.Client, st *torrentState) error {
	if st.Hash == "" {
		return nil
	}
	return qb.Delete(ctx, st.Hash, true)
}

// dropTorrent removes the torrent of a download task that is being deleted (failed or canceled: the torrent was
// kept so 重试 could resume). Failures are logged; the task goes either way.
func (m *Manager) dropTorrent(ctx context.Context, taskID int64) {
	dir := m.cfg.Path("staging", strconv.FormatInt(taskID, 10))
	if _, err := os.Stat(torrentStatePath(dir)); err != nil || m.cfg.TorrentMissing() != "" {
		return
	}
	st := loadTorrentState(dir)
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := removeTorrent(cctx, m.qbClient(), st); err != nil {
		log.Warn("remove torrent of deleted task", "task", taskID, "hash", st.Hash, "err", err)
		return
	}
	log.Info("removed torrent of deleted task", "task", taskID, "hash", st.Hash)
}

var (
	bracketRE    = regexp.MustCompile(`[\[【(（][^\]】)）]*[\]】)）]`)
	volRangeRE   = regexp.MustCompile(`(?i)(第\s*[\d一二三四五六七八九十百]+(\s*[-~]\s*[\d一二三四五六七八九十百]+)?\s*[卷巻册冊话話]|\bvol(ume)?s?\.?\s*\d+(\s*-\s*\d+)?|\bv\d+(-\d+)?\b|\b\d+\s*-\s*\d+\b|全\s*\d+\s*[卷巻册冊]|\b(cbz|cbr|pdf|epub|digital|complete|fin)\b|完结|完結)`)
	seriesTrimRE = regexp.MustCompile(`^[\s\-_.·:：|]+|[\s\-_.·:：|]+$`)
	lastNumberRE = regexp.MustCompile(`\d+(?:\.\d+)?`)
)

// seriesName is a comic pack's series name from the release title: group tags in brackets, volume ranges and
// format words dropped ("[Group] 进击的巨人 第01-34卷 (Digital)" → "进击的巨人"). The user can rename it later.
func seriesName(title string) string {
	s := bracketRE.ReplaceAllString(title, " ")
	s = volRangeRE.ReplaceAllString(s, " ")
	s = strings.Join(strings.Fields(strings.ReplaceAll(s, ".", " ")), " ")
	s = seriesTrimRE.ReplaceAllString(s, "")
	if s == "" {
		return strings.TrimSpace(title)
	}
	return s
}

// volumeOf is a comic file's index in the series: the number the source read from its name (detail chapters
// "f<index>"), else the last number in the file name, else its position.
func volumeOf(d *model.SourceDetail, f torrentFile, pos int) *float64 {
	id := "f" + strconv.Itoa(f.Index)
	for _, c := range d.Chapters {
		if c.ID == id && c.Number != nil {
			return c.Number
		}
	}
	stem := strings.TrimSuffix(path.Base(f.Name), path.Ext(f.Name))
	if all := lastNumberRE.FindAllString(stem, -1); len(all) > 0 {
		if v, err := strconv.ParseFloat(all[len(all)-1], 64); err == nil {
			return &v
		}
	}
	v := float64(pos + 1)
	return &v
}
