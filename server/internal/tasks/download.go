package tasks

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"bookhub/internal/formats"
	"bookhub/internal/model"
)

// downloadPayload is stored with a download task (retry re-reads it).
type downloadPayload struct {
	Req       model.DownloadRequest `json:"req"`
	LibraryID int64                 `json:"libraryId"`
	Kind      model.Kind            `json:"kind"`
	UserID    int64                 `json:"userId"`
}

// StoreStep is the only step of a download whose item was already on the server: the book joined the user's library.
var StoreStep = model.TaskStep{Key: "library", Label: "已在服务器，已加入书库", State: "done"}

// SubmitDownload validates the request against the source registry and queues a download task
// (steps Download → Verify → Import → Metadata → Index, docs/DESIGN.md §6).
func (m *Manager) SubmitDownload(ctx context.Context, userID int64, req model.DownloadRequest) (*model.Task, error) {
	src, ok := m.sources.Get(req.SourceID)
	if !ok {
		return nil, model.Errorf(model.CodeNotFound, "没有这个来源：%s", req.SourceID)
	}
	info, _ := m.sources.Info(ctx, req.SourceID)
	if !info.Enabled {
		return nil, model.Errorf(model.CodeConflict, "来源「%s」已停用", info.Name).WithAction(model.ActionSettings, "打开设置")
	}
	if req.ItemID == "" {
		return nil, model.Errorf(model.CodeBadRequest, "缺少 itemId")
	}
	_, torrent := src.(model.TorrentFetcher)
	if torrent {
		if miss := m.cfg.TorrentMissing(); miss != "" {
			return nil, model.Errorf(model.CodeBadRequest, "还没有配置下载器（%s），不能下载磁力资源", miss).WithAction(model.ActionSettings, "打开设置")
		}
	}
	switch info.Kind {
	case model.KindEbook:
		if _, ok := src.(model.EbookFetcher); !ok && !torrent {
			return nil, model.Errorf(model.CodeBadRequest, "来源「%s」不支持下载", info.Name)
		}
		if req.VariantID == "" {
			return nil, model.Errorf(model.CodeBadRequest, "请选择要下载的文件（variantId）")
		}
	case model.KindComic:
		if _, ok := src.(model.ComicFetcher); !ok && !torrent {
			return nil, model.Errorf(model.CodeBadRequest, "来源「%s」不支持下载", info.Name)
		}
		if len(req.ChapterIDs) == 0 {
			return nil, model.Errorf(model.CodeBadRequest, "请选择要下载的章节（chapterIds）")
		}
	}
	libID, err := m.targetLibrary(ctx, req.LibraryID, info.Kind)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = req.ItemID
	}
	label := "下载《" + title + "》"
	src_ := &model.SourceRef{SourceID: req.SourceID, ItemID: req.ItemID, Title: title}
	if userID > 0 && m.importer != nil {
		// already on the server: add it to the user's library instead of downloading it again (docs/MULTIUSER.md §3)
		var have []int64
		switch info.Kind {
		case model.KindEbook:
			if mt := m.importer.StoreMatch(ctx, &model.SourceItem{SourceID: req.SourceID, ID: req.ItemID, Kind: info.Kind}); mt != nil && mt.BookID != nil {
				have = []int64{*mt.BookID}
			}
		case model.KindComic:
			var rest []string
			for _, c := range req.ChapterIDs {
				if b := m.importer.StoreChapter(ctx, req.SourceID, req.ItemID, c); b > 0 {
					have = append(have, b)
				} else {
					rest = append(rest, c)
				}
			}
			if len(have) > 0 && len(rest) > 0 {
				// the chapters on the server join the library now, the rest is downloaded
				if _, err := m.importer.AddToLibrary(ctx, userID, have); err != nil {
					return nil, err
				}
				req.ChapterIDs, have = rest, nil
			}
		}
		if len(have) > 0 {
			if _, err := m.importer.AddToLibrary(ctx, userID, have); err != nil {
				return nil, err
			}
			log.Info("download: already on the server, added to library", "user", userID, "source", req.SourceID, "item", req.ItemID, "books", have)
			return m.SubmitDone(ctx, model.TaskDownload, label, userID, src_, []model.TaskStep{StoreStep}, StoreStep.Label,
				&model.TaskResult{BookIDs: have, IngestItemIDs: []int64{}})
		}
		if err := m.importer.CheckRoom(ctx, userID, req.SourceID, req.ItemID); err != nil {
			return nil, err
		}
	}
	steps := append([]model.TaskStep(nil), model.DownloadSteps...)
	switch {
	case torrent:
		steps = append([]model.TaskStep(nil), model.TorrentSteps...)
		label += "（磁力）"
	case info.Kind == model.KindComic:
		label += fmt.Sprintf(" %d 话", len(req.ChapterIDs))
	}
	return m.Submit(ctx, model.TaskDownload, label, userID, downloadPayload{Req: req, LibraryID: libID, Kind: info.Kind, UserID: userID}, src_, steps)
}

func (m *Manager) targetLibrary(ctx context.Context, want *int64, kind model.Kind) (int64, error) {
	if want != nil {
		var k string
		if err := m.db.QueryRowContext(ctx, `SELECT kind FROM library WHERE id = ?`, *want).Scan(&k); err != nil {
			return 0, model.Errorf(model.CodeBadRequest, "没有这个书库")
		}
		return *want, nil
	}
	var id int64
	err := m.db.QueryRowContext(ctx, `SELECT id FROM library WHERE kind = ? ORDER BY id LIMIT 1`, string(kind)).Scan(&id)
	if err != nil {
		name := "电子书"
		if kind == model.KindComic {
			name = "漫画"
		}
		return 0, model.Errorf(model.CodeBadRequest, "还没有%s书库，请先在设置里添加", name).WithAction(model.ActionSettings, "打开设置")
	}
	return id, nil
}

func (m *Manager) runDownload(ctx context.Context, h *Handle, raw json.RawMessage) error {
	var p downloadPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	if m.importer == nil {
		return errors.New("importer not registered")
	}
	src, ok := m.sources.Get(p.Req.SourceID)
	if !ok {
		return Fail(model.CodeNotFound, "来源「%s」已不存在", p.Req.SourceID)
	}
	dir := m.cfg.Path("staging", strconv.FormatInt(h.ID(), 10))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	h.Step("download", "active")
	h.Message("正在获取详情")
	detail, err := m.sources.Detail(ctx, p.Req.SourceID, p.Req.ItemID) // registry: normalised (plain-text description, proxied cover)
	if err != nil {
		return err
	}
	if strings.TrimSpace(p.Req.Title) == "" && detail.Title != "" {
		// the client sent no display title: use the source's
		h.setSourceTitle(detail.Title)
		h.SetTitle(strings.Replace(h.Task.Title, "《"+p.Req.ItemID+"》", "《"+detail.Title+"》", 1))
	}
	if tf, ok := src.(model.TorrentFetcher); ok {
		return m.downloadTorrent(ctx, h, p, tf, detail, dir)
	}
	if h.StepDone("import") && h.Task.Result != nil {
		// retry after the import succeeded: only Metadata and Index remain
		return m.finishImport(ctx, h, h.Task.Result.BookIDs, detail)
	}
	if p.Kind == model.KindComic {
		return m.downloadComic(ctx, h, p, src, detail, dir)
	}
	if p.UserID > 0 {
		// the detail carries the MD5 / ISBN the request did not: a store copy found by them joins the library instead
		if mt := m.importer.StoreMatch(ctx, &detail.SourceItem); mt != nil && mt.BookID != nil {
			if _, err := m.importer.AddToLibrary(ctx, p.UserID, []int64{*mt.BookID}); err != nil {
				return err
			}
			os.RemoveAll(dir)
			log.Info("download: already on the server, added to library", "user", p.UserID, "task", h.ID(), "book", *mt.BookID)
			h.SetSteps([]model.TaskStep{StoreStep})
			h.Result(func(r *model.TaskResult) { r.BookIDs = []int64{*mt.BookID} })
			h.Message(StoreStep.Label)
			return nil
		}
	}
	return m.downloadEbook(ctx, h, p, src.(model.EbookFetcher), detail, dir)
}

func (m *Manager) downloadEbook(ctx context.Context, h *Handle, p downloadPayload, f model.EbookFetcher, detail *model.SourceDetail, dir string) error {
	final, err := m.fetchFile(ctx, h, f, p.Req, detail, dir)
	if err != nil {
		return err
	}
	h.Step("download", "done")

	h.Step("verify", "active")
	h.Message("正在校验文件")
	ff, err := formats.Detect(final)
	if err != nil {
		os.Remove(final) // a bad file must be downloaded again on retry
		return withRetry(err)
	}
	final, err = canonicalExt(final, ff)
	if err != nil {
		return err
	}
	h.Step("verify", "done")

	auto := p.Req.AutoImport == nil || *p.Req.AutoImport
	libID := p.LibraryID
	tid := h.ID()
	h.Step("import", "active")
	h.Message("正在入库")
	itemID, err := m.importer.CreateIngestItem(ctx, IngestInput{
		TaskID: &tid, UserID: p.UserID, Origin: "download", StagingPath: final, FormatID: ff.ID,
		Source: h.Task.Source, SourceItem: detail, LibraryID: &libID, AutoImport: auto,
	})
	if err != nil {
		return err
	}
	h.Result(func(r *model.TaskResult) { r.IngestItemIDs = appendUnique(r.IngestItemIDs, itemID) })
	dup := m.importer.DuplicateOf(ctx, itemID)
	if !auto || dup != nil {
		h.Step("import", "skipped")
		h.Step("metadata", "skipped")
		h.Step("index", "skipped")
		if dup != nil {
			h.Message("书库里已有《" + dup.Title + "》，已放入待入库，请确认是否仍要导入")
		} else {
			h.Message("已下载，等待在待入库中确认")
		}
		return nil
	}
	bookIDs, err := m.importer.Approve(ctx, p.UserID, itemID, &libID, nil)
	if err != nil {
		return err
	}
	return m.finishImport(ctx, h, bookIDs, detail)
}

// finishImport runs the Metadata and Index steps for imported books.
func (m *Manager) finishImport(ctx context.Context, h *Handle, bookIDs []int64, detail *model.SourceDetail) error {
	h.Result(func(r *model.TaskResult) {
		for _, id := range bookIDs {
			r.BookIDs = appendUnique(r.BookIDs, id)
		}
	})
	h.Step("import", "done")
	h.Step("metadata", "active")
	h.Message("正在补全元数据")
	if err := m.importer.FillFromSource(ctx, bookIDs, detail); err != nil {
		return err
	}
	m.importer.Enrich(ctx, bookIDs)
	h.Step("metadata", "done")
	h.Step("index", "active")
	h.Message("正在更新索引")
	if err := m.importer.Reindex(ctx, h.Task.Result.BookIDs); err != nil {
		return err
	}
	h.Step("index", "done")
	h.Message("已入库")
	return nil
}

func withRetry(err error) error {
	var ue *model.UserError
	if errors.As(err, &ue) {
		if ue.Action == nil {
			c := *ue
			c.WithAction(model.ActionRetry, "重试")
			return &c
		}
		return ue
	}
	return err
}

// fetchFile streams the source download into dir, resuming a partial .part file.
func (m *Manager) fetchFile(ctx context.Context, h *Handle, f model.EbookFetcher, req model.DownloadRequest, detail *model.SourceDetail, dir string) (string, error) {
	// a finished file from an earlier run (retry after a later step failed)
	if b, err := os.ReadFile(filepath.Join(dir, ".done")); err == nil {
		p := filepath.Join(dir, string(b))
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	h.Message("正在请求下载")
	dl, err := f.Fetch(ctx, req.ItemID, req.VariantID)
	if err != nil {
		return "", err
	}
	name := safeName(dl.Filename)
	if dl.Filename == "" {
		ext := ""
		if ff := formats.ByID(dl.Format); ff != nil && len(ff.Extensions) > 0 {
			ext = ff.Extensions[0]
		}
		name = safeName(detail.Title) + ext
	}
	final := filepath.Join(dir, name)
	part := final + ".part"
	var offset int64
	if st, err := os.Stat(part); err == nil {
		offset = st.Size()
	}
	body, total, err := dl.Open(ctx, offset)
	if err != nil {
		return "", err
	}
	defer body.Close()
	if total < 0 && dl.Size > 0 {
		total = dl.Size
	}
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if offset == 0 {
		flags |= os.O_TRUNC
	}
	out, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return "", err
	}
	var totalPtr *int64
	if total > 0 {
		totalPtr = &total
	}
	done := offset
	buf := make([]byte, 128<<10)
	last := time.Time{}
	for {
		n, rerr := body.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				out.Close()
				return "", fmt.Errorf("write staging: %w", werr)
			}
			done += int64(n)
			if time.Since(last) >= throttle {
				last = time.Now()
				h.Progress(done, totalPtr, "bytes")
				if totalPtr != nil {
					h.Message(fmt.Sprintf("正在下载 %s/%s", humanBytes(done), humanBytes(total)))
				} else {
					h.Message("正在下载 " + humanBytes(done))
				}
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			out.Close()
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", Fail(model.CodeSourceError, "下载中断（已下载 %s），可重试继续", humanBytes(done)).Wrap(rerr)
		}
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	if total > 0 && done != total {
		return "", Fail(model.CodeSourceError, "下载不完整：%s/%s，可重试继续", humanBytes(done), humanBytes(total))
	}
	h.Progress(done, totalPtr, "bytes")
	if err := os.Rename(part, final); err != nil {
		return "", err
	}
	os.WriteFile(filepath.Join(dir, ".done"), []byte(name), 0o644)
	return final, nil
}

func canonicalExt(p string, f *formats.Format) (string, error) {
	lower := strings.ToLower(p)
	for _, e := range f.Extensions {
		if strings.HasSuffix(lower, e) {
			return p, nil
		}
	}
	np := strings.TrimSuffix(p, filepath.Ext(p)) + f.Extensions[0]
	if err := os.Rename(p, np); err != nil {
		return "", err
	}
	dir := filepath.Dir(p)
	if b, err := os.ReadFile(filepath.Join(dir, ".done")); err == nil && string(b) == filepath.Base(p) {
		os.WriteFile(filepath.Join(dir, ".done"), []byte(filepath.Base(np)), 0o644)
	}
	return np, nil
}

func appendUnique(s []int64, v int64) []int64 {
	for _, x := range s {
		if x == v {
			return s
		}
	}
	return append(s, v)
}

// downloadComic fetches every page of the chosen chapters into staging/<task>/<n>/, packs one CBZ
// per chapter with ComicInfo.xml and imports them (pages already on disk are kept on retry).
func (m *Manager) downloadComic(ctx context.Context, h *Handle, p downloadPayload, src model.Source, detail *model.SourceDetail, dir string) error {
	cf := src.(model.ComicFetcher)
	want := map[string]bool{}
	for _, id := range p.Req.ChapterIDs {
		want[id] = true
	}
	var chapters []model.Chapter
	for _, c := range detail.Chapters {
		if want[c.ID] {
			chapters = append(chapters, c)
		}
	}
	if len(chapters) != len(want) {
		return Fail(model.CodeSourceError, "来源里找不到所选的 %d 个章节，可能已更新", len(want)-len(chapters))
	}
	// list pages first so progress has a total
	pages := make([][]model.PageRef, len(chapters))
	var total int64
	for i, c := range chapters {
		h.Message(fmt.Sprintf("正在获取章节 %d/%d 的页面", i+1, len(chapters)))
		refs, err := cf.Pages(ctx, p.Req.ItemID, c.ID)
		if err != nil {
			return err
		}
		if len(refs) == 0 {
			return Fail(model.CodeSourceError, "「%s」没有页面", c.Title)
		}
		pages[i] = refs
		total += int64(len(refs))
	}
	var done int64
	cbzs := make([]string, len(chapters))
	for i, c := range chapters {
		cdir := filepath.Join(dir, fmt.Sprintf("ch%03d", i+1))
		os.MkdirAll(cdir, 0o755)
		var files []string
		for _, ref := range pages[i] {
			name, err := fetchPage(ctx, cf, ref, cdir)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return withRetry(err)
			}
			files = append(files, name)
			done++
			h.Progress(done, &total, "pages")
			h.Message(fmt.Sprintf("正在下载「%s」第 %d/%d 页", c.Title, len(files), len(pages[i])))
		}
		cbz := filepath.Join(dir, safeName(fmt.Sprintf("%s - %s", detail.Title, chapterLabel(c, i)))+".cbz")
		if err := packCBZ(cbz, cdir, files, comicInfoFor(detail, c, len(files))); err != nil {
			return err
		}
		cbzs[i] = cbz
	}
	h.Step("download", "done")

	h.Step("verify", "active")
	for _, c := range cbzs {
		if _, err := formats.Detect(c); err != nil {
			return withRetry(err)
		}
	}
	h.Step("verify", "done")

	auto := p.Req.AutoImport == nil || *p.Req.AutoImport
	libID := p.LibraryID
	tid := h.ID()
	h.Step("import", "active")
	var bookIDs []int64
	waiting := 0 // chapters already in the library: left in "Pending import"
	for i, c := range chapters {
		idx := c.Number
		if idx == nil {
			f := float64(i + 1)
			idx = &f
		}
		h.Message(fmt.Sprintf("正在入库「%s」", c.Title))
		itemID, err := m.importer.CreateIngestItem(ctx, IngestInput{
			TaskID: &tid, UserID: p.UserID, Origin: "download", StagingPath: cbzs[i], FormatID: "cbz",
			Source: h.Task.Source, SourceItem: detail, LibraryID: &libID, AutoImport: auto,
			Series: detail.Title, SeriesIndex: idx, ChapterID: c.ID, Title: c.Title,
		})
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
		ids, err := m.importer.Approve(ctx, p.UserID, itemID, &libID, nil)
		if err != nil {
			return err
		}
		bookIDs = append(bookIDs, ids...)
	}
	if !auto {
		h.Step("import", "skipped")
		h.Step("metadata", "skipped")
		h.Step("index", "skipped")
		h.Message("已下载，等待在待入库中确认")
		return nil
	}
	if err := m.finishImport(ctx, h, bookIDs, detail); err != nil {
		return err
	}
	if waiting > 0 {
		h.Message(fmt.Sprintf("已入库 %d 话；%d 话书库里已有，已放入待入库", len(chapters)-waiting, waiting))
	}
	return nil
}

func chapterLabel(c model.Chapter, i int) string {
	if c.Number != nil {
		return strconv.FormatFloat(*c.Number, 'f', -1, 64)
	}
	return strconv.Itoa(i + 1)
}

func comicInfoFor(d *model.SourceDetail, c model.Chapter, pages int) formats.ComicInfo {
	ci := formats.ComicInfo{Title: c.Title, Series: d.Title, Writer: strings.Join(d.Authors, ", "),
		PageCount: strconv.Itoa(pages), Tags: strings.Join(d.Tags, ", ")}
	if c.Number != nil {
		ci.Number = strconv.FormatFloat(*c.Number, 'f', -1, 64)
	}
	if c.Volume != nil {
		ci.Volume = strconv.FormatFloat(*c.Volume, 'f', -1, 64)
	}
	if d.Description != nil {
		ci.Summary = *d.Description
	}
	if d.URL != nil {
		ci.Web = *d.URL
	}
	if d.Language != nil {
		ci.LanguageISO = *d.Language
	}
	if d.Year != nil {
		ci.Year = strconv.Itoa(*d.Year)
	}
	return ci
}

// fetchPage saves one page as NNN<ext> in dir unless it is already there; returns the file name.
func fetchPage(ctx context.Context, cf model.ComicFetcher, ref model.PageRef, dir string) (string, error) {
	prefix := fmt.Sprintf("%04d", ref.Index+1)
	if ents, _ := filepath.Glob(filepath.Join(dir, prefix+".*")); len(ents) > 0 {
		for _, e := range ents {
			if !strings.HasSuffix(e, ".part") {
				return filepath.Base(e), nil
			}
		}
	}
	body, ctype, err := cf.FetchPage(ctx, ref)
	if err != nil {
		return "", err
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, 64<<20))
	if err != nil {
		return "", Fail(model.CodeSourceError, "第 %d 页下载中断", ref.Index+1).Wrap(err)
	}
	ext := sniffImageExt(data)
	if ext == "" {
		if exts, _ := mime.ExtensionsByType(ctype); len(exts) > 0 && strings.HasPrefix(ctype, "image/") {
			ext = exts[0]
		} else {
			return "", Fail(model.CodeSourceError, "第 %d 页不是图片（%s）", ref.Index+1, ctype)
		}
	}
	name := prefix + ext
	tmp := filepath.Join(dir, name+".part")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return "", err
	}
	return name, os.Rename(tmp, filepath.Join(dir, name))
}

func sniffImageExt(b []byte) string {
	switch {
	case len(b) > 3 && b[0] == 0xFF && b[1] == 0xD8:
		return ".jpg"
	case len(b) > 8 && string(b[:8]) == "\x89PNG\r\n\x1a\n":
		return ".png"
	case len(b) > 6 && string(b[:3]) == "GIF":
		return ".gif"
	case len(b) > 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return ".webp"
	case len(b) > 12 && string(b[4:12]) == "ftypavif":
		return ".avif"
	}
	return ""
}

func packCBZ(dst, dir string, files []string, ci formats.ComicInfo) error {
	tmp := dst + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	z := zip.NewWriter(f)
	w, err := z.Create("ComicInfo.xml")
	if err == nil {
		_, err = w.Write(formats.ComicInfoXML(ci))
	}
	for _, name := range files {
		if err != nil {
			break
		}
		var data []byte
		data, err = os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			break
		}
		var pw io.Writer
		pw, err = z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Modified: time.Now()})
		if err == nil {
			_, err = pw.Write(data)
		}
	}
	if cerr := z.Close(); err == nil {
		err = cerr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}
