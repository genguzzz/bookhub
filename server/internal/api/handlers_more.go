package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"

	"bookhub/internal/library"
	"bookhub/internal/model"
	"bookhub/internal/sources"
)

// serveFile streams a book file with Range support and the file's stable ETag (library.ETag, the
// same value GET /api/files/{id}/link reports).
func serveFile(w http.ResponseWriter, r *http.Request, f *library.FileRow, p, mt string, download bool) {
	fh, err := os.Open(p)
	if err != nil {
		writeError(w, r, model.Errorf(model.CodeNotFound, "文件已不在磁盘上").Wrap(err))
		return
	}
	defer fh.Close()
	w.Header().Set("Content-Type", mt)
	w.Header().Set("ETag", `"`+library.ETag(f)+`"`)
	w.Header().Set("Cache-Control", "private, no-cache")
	if download {
		name := filepath.Base(f.Path)
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	}
	http.ServeContent(w, r, "", time.Unix(f.Mtime, 0), fh)
}

// ---- me, users, tokens ----

func (s *Server) changePassword(r *http.Request) (any, error) {
	var in struct {
		Old string `json:"old"`
		New string `json:"new"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return nil, s.Auth.ChangePassword(r.Context(), uid(r), in.Old, in.New)
}

func (s *Server) tokens(r *http.Request) (any, error) {
	return s.Auth.Tokens(r.Context(), uid(r), principal(r).TokenID)
}

func (s *Server) tokenCreate(r *http.Request) (any, error) {
	var in struct {
		Name string `json:"name"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Name) == "" {
		return nil, model.Errorf(model.CodeBadRequest, "请给令牌起个名字")
	}
	tok, id, err := s.Auth.CreateToken(r.Context(), uid(r), strings.TrimSpace(in.Name), "api")
	if err != nil {
		return nil, err
	}
	info, err := s.Auth.Token(r.Context(), uid(r), id)
	if err != nil {
		return nil, err
	}
	return map[string]any{"token": tok, "info": info}, nil
}

func (s *Server) tokenDelete(r *http.Request, id int64) (any, error) {
	return nil, s.Auth.DeleteToken(r.Context(), uid(r), id)
}

func (s *Server) kosyncGet(r *http.Request) (any, error) {
	name, err := s.Auth.KOSyncAccount(r.Context(), uid(r))
	if err != nil {
		return nil, err
	}
	return map[string]any{"username": name}, nil
}

func (s *Server) kosyncPut(r *http.Request) (any, error) {
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return nil, s.Auth.SetKOSyncAccount(r.Context(), uid(r), in.Username, in.Password)
}

// ---- reading ----

// Reading state is the user's own, but only for books in their library (docs/MULTIUSER.md: book routes answer
// not_found outside it).

func (s *Server) progressGet(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		writeError(w, r, err)
		return
	}
	if err := s.Library.RequireBook(r.Context(), uid(r), id); err != nil {
		writeError(w, r, err)
		return
	}
	p, err := s.Library.Progress(r.Context(), uid(r), id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, 200, p) // null when never read
}

func (s *Server) progressPut(r *http.Request, id int64) (any, error) {
	var in library.ProgressPut
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if in.Device == "" {
		in.Device = "未命名设备"
	}
	if err := s.Library.RequireBook(r.Context(), uid(r), id); err != nil {
		return nil, err
	}
	return s.Library.SaveProgress(r.Context(), uid(r), id, in)
}

func (s *Server) progressDelete(r *http.Request, id int64) (any, error) {
	if err := s.Library.RequireBook(r.Context(), uid(r), id); err != nil {
		return nil, err
	}
	return nil, s.Library.ClearProgress(r.Context(), uid(r), id)
}

func (s *Server) finished(r *http.Request, id int64) (any, error) {
	var in struct {
		Finished bool `json:"finished"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if err := s.Library.RequireBook(r.Context(), uid(r), id); err != nil {
		return nil, err
	}
	return s.Library.SetFinished(r.Context(), uid(r), id, in.Finished)
}

func (s *Server) annotations(r *http.Request, id int64) (any, error) {
	if err := s.Library.RequireBook(r.Context(), uid(r), id); err != nil {
		return nil, err
	}
	return s.Library.Annotations(r.Context(), uid(r), id)
}

func (s *Server) annotationCreate(r *http.Request, id int64) (any, error) {
	var in library.AnnotationInput
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if err := s.Library.RequireBook(r.Context(), uid(r), id); err != nil {
		return nil, err
	}
	return s.Library.CreateAnnotation(r.Context(), uid(r), id, in)
}

func (s *Server) annotationUpdate(r *http.Request, id int64) (any, error) {
	var in library.AnnotationPatch
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return s.Library.UpdateAnnotation(r.Context(), uid(r), id, in)
}

func (s *Server) annotationDelete(r *http.Request, id int64) (any, error) {
	return nil, s.Library.DeleteAnnotation(r.Context(), uid(r), id)
}

func (s *Server) allAnnotations(r *http.Request) (any, error) {
	return s.Library.AllAnnotations(r.Context(), uid(r), qInt(r, "offset", 0), qInt(r, "limit", 50))
}

func rawBody(r *http.Request) (json.RawMessage, error) {
	b, err := io.ReadAll(io.LimitReader(r.Body, 256<<10))
	if err != nil {
		return nil, model.Errorf(model.CodeBadRequest, "请求读取失败")
	}
	return b, nil
}

// GET /api/me/reader-settings → { global: ReaderSettings | null, updatedAt } (null = never saved;
// clients use DEFAULT_READER_SETTINGS from shared/reader-protocol.ts).
func (s *Server) readerSettingsGet(r *http.Request) (any, error) {
	set, upd, err := s.Library.ReaderSettings(r.Context(), uid(r), 0)
	if err != nil {
		return nil, err
	}
	return map[string]any{"global": set, "updatedAt": upd}, nil
}

func (s *Server) readerSettingsPut(r *http.Request) (any, error) {
	b, err := rawBody(r)
	if err != nil {
		return nil, err
	}
	return nil, s.Library.SaveReaderSettings(r.Context(), uid(r), 0, b)
}

func (s *Server) bookSettingsGet(r *http.Request, id int64) (any, error) {
	if err := s.Library.RequireBook(r.Context(), uid(r), id); err != nil {
		return nil, err
	}
	set, _, err := s.Library.ReaderSettings(r.Context(), uid(r), id)
	if err != nil {
		return nil, err
	}
	return map[string]any{"override": set}, nil
}

func (s *Server) bookSettingsPut(r *http.Request, id int64) (any, error) {
	if err := s.Library.RequireBook(r.Context(), uid(r), id); err != nil {
		return nil, err
	}
	b, err := rawBody(r)
	if err != nil {
		return nil, err
	}
	return nil, s.Library.SaveReaderSettings(r.Context(), uid(r), id, b)
}

func (s *Server) bookSettingsDelete(r *http.Request, id int64) (any, error) {
	if err := s.Library.RequireBook(r.Context(), uid(r), id); err != nil {
		return nil, err
	}
	return nil, s.Library.DeleteReaderSettings(r.Context(), uid(r), id)
}

// ---- online sources ----

// sourceErr keeps a source's own UserError and turns anything else into source_error.
func sourceErr(err error) error {
	var ue *model.UserError
	if errors.As(err, &ue) {
		return ue
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return model.Errorf(model.CodeSourceError, "来源响应超时").WithAction(model.ActionRetry, "重试").Wrap(err)
	}
	return model.Errorf(model.CodeSourceError, "来源出错：%v", err).WithAction(model.ActionRetry, "重试").Wrap(err)
}

func (s *Server) source(r *http.Request) (model.Source, model.SourceInfo, error) {
	id := chi.URLParam(r, "id")
	src, ok := s.Sources.Get(id)
	if !ok {
		return nil, model.SourceInfo{}, model.Errorf(model.CodeNotFound, "没有这个来源：%s", id)
	}
	info, _ := s.Sources.Info(r.Context(), id)
	if !info.Enabled {
		return nil, info, model.Errorf(model.CodeConflict, "来源「%s」已停用", info.Name).WithAction(model.ActionSettings, "打开设置")
	}
	return src, info, nil
}

// fillInLibrary sets inLibrary (in the caller's library) or inStore (on the server, not in it) on source items:
// matched by source link, MD5, ISBN (docs/MULTIUSER.md §3).
func (s *Server) fillInLibrary(r *http.Request, items []model.SourceItem) {
	for i := range items {
		sources.NormalizeItem(&items[i])
		items[i].InLibrary, items[i].InStore = s.Library.SplitMatch(r.Context(), uid(r), s.Library.StoreMatch(r.Context(), &items[i]))
	}
}

func (s *Server) sourceSearch(r *http.Request) (any, error) {
	_, info, err := s.source(r)
	if err != nil {
		return nil, err
	}
	q := model.Query{Q: strings.TrimSpace(r.URL.Query().Get("q")), Page: qInt(r, "page", 1), Filters: map[string][]string{}}
	if q.Page < 1 {
		q.Page = 1
	}
	for k, v := range r.URL.Query() {
		if k != "q" && k != "page" {
			q.Filters[k] = v
		}
	}
	// through the registry: it stamps sourceId on every item and routes covers through the cover proxy
	res, err := s.Sources.Search(r.Context(), info.ID, q)
	if err != nil {
		return nil, sourceErr(err)
	}
	s.fillInLibrary(r, res.Items)
	return res, nil
}

func (s *Server) sourceSections(r *http.Request) (any, error) {
	src, info, err := s.source(r)
	if err != nil {
		return nil, err
	}
	ex, ok := src.(model.Explorer)
	if !ok {
		return nil, model.Errorf(model.CodeBadRequest, "来源「%s」没有发现页", info.Name)
	}
	secs, err := ex.Sections(r.Context())
	if err != nil {
		return nil, sourceErr(err)
	}
	return map[string]any{"sections": secs}, nil
}

func (s *Server) sourceExplore(r *http.Request) (any, error) {
	src, info, err := s.source(r)
	if err != nil {
		return nil, err
	}
	if _, ok := src.(model.Explorer); !ok {
		return nil, model.Errorf(model.CodeBadRequest, "来源「%s」没有发现页", info.Name)
	}
	res, err := s.Sources.Explore(r.Context(), info.ID, chi.URLParam(r, "sectionId"), max(1, qInt(r, "page", 1)))
	if err != nil {
		return nil, sourceErr(err)
	}
	s.fillInLibrary(r, res.Items)
	return res, nil
}

func (s *Server) sourceItem(r *http.Request) (any, error) {
	_, info, err := s.source(r)
	if err != nil {
		return nil, err
	}
	d, err := s.Sources.Detail(r.Context(), info.ID, chi.URLParam(r, "itemId"))
	if err != nil {
		return nil, sourceErr(err)
	}
	items := []model.SourceItem{d.SourceItem}
	s.fillInLibrary(r, items)
	d.SourceItem = items[0]
	if d.InLibrary == nil && d.InStore == nil && info.Caps.Index {
		// an index item (Douban Books, Bangumi …) has no link or MD5: match its title and authors, as Find does
		d.InLibrary, d.InStore = s.Library.SplitMatch(r.Context(), uid(r),
			s.Library.MatchItem(r.Context(), d.Kind, d.ISBN, append([]string{d.Title}, d.AltTitles...), d.Authors))
	}
	if d.Variants == nil {
		d.Variants = []model.Variant{}
	}
	if d.Chapters == nil {
		d.Chapters = []model.Chapter{}
	}
	if d.Extra == nil {
		d.Extra = []model.LabelValue{}
	}
	for i := range d.Chapters {
		if b := s.Library.ChapterBook(r.Context(), uid(r), info.ID, d.ID, d.Chapters[i].ID); b > 0 {
			d.Chapters[i].Downloaded = &model.ChapterDownloaded{BookID: b}
		}
	}
	return d, nil
}

func (s *Server) sourceChapterPages(r *http.Request) (any, error) {
	src, info, err := s.source(r)
	if err != nil {
		return nil, err
	}
	cf, ok := src.(model.ComicFetcher)
	if !ok {
		return nil, model.Errorf(model.CodeBadRequest, "来源「%s」不是漫画来源", info.Name)
	}
	refs, err := cf.Pages(r.Context(), chi.URLParam(r, "itemId"), chi.URLParam(r, "chapterId"))
	if err != nil {
		return nil, sourceErr(err)
	}
	pages := []map[string]any{}
	for _, p := range refs {
		pages = append(pages, map[string]any{"index": p.Index, "url": "/api/sources/" + url.PathEscape(info.ID) + "/page?ref=" + url.QueryEscape(s.Sources.EncodePageRef(info.ID, p))})
	}
	return map[string]any{"pages": pages}, nil
}

func streamImage(w http.ResponseWriter, body io.Reader, ctype string) {
	if c, ok := body.(io.Closer); ok {
		defer c.Close()
	}
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	io.Copy(w, body)
}

func (s *Server) sourcePage(w http.ResponseWriter, r *http.Request) {
	_, info, err := s.source(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	body, ct, err := s.Sources.FetchPage(r.Context(), info.ID, r.URL.Query().Get("ref"))
	if err != nil {
		writeError(w, r, sourceErr(err))
		return
	}
	streamImage(w, body, ct)
}

// Covers of online sources are proxied (the sites need headers) and cached on disk: a ranking scrolled twice,
// or opened by another device, costs the site nothing. The ref is signed and names one image, so the cached copy
// is that image for good.
func (s *Server) sourceCover(w http.ResponseWriter, r *http.Request) {
	_, info, err := s.source(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	ref := r.URL.Query().Get("ref")
	if p, ct, ok := s.coverCache().get(info.ID, ref); ok {
		f, err := os.Open(p)
		if err == nil {
			defer f.Close()
			streamImage(w, f, ct)
			return
		}
	}
	// the registry checks the signed ref and passes the source the cover URL it signed
	body, ct, err := s.Sources.FetchCover(r.Context(), info.ID, ref)
	if err != nil {
		writeError(w, r, sourceErr(err))
		return
	}
	defer body.Close()
	buf, err := io.ReadAll(io.LimitReader(body, 8<<20))
	if err != nil {
		writeError(w, r, sourceErr(err))
		return
	}
	s.coverCache().put(info.ID, ref, ct, buf)
	streamImage(w, io.NopCloser(bytes.NewReader(buf)), ct)
}

func (s *Server) sourceSettingsPut(r *http.Request) (any, error) {
	var in struct {
		Values map[string]*string `json:"values"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	info, err := s.Sources.ApplySettings(r.Context(), chi.URLParam(r, "id"), in.Values)
	if err != nil {
		return nil, sourceErr(err)
	}
	return info, nil
}

func (s *Server) sourceEnabled(r *http.Request) (any, error) {
	id := chi.URLParam(r, "id")
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if err := s.Sources.SetEnabled(r.Context(), id, in.Enabled); err != nil {
		return nil, err
	}
	info, _ := s.Sources.Info(r.Context(), id)
	return info, nil
}

func (s *Server) sourceAction(r *http.Request) (any, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	st, err := s.Sources.RunAction(ctx, chi.URLParam(r, "id"), chi.URLParam(r, "actionId"))
	if err != nil {
		return nil, sourceErr(err)
	}
	return st, nil
}

func (s *Server) sourceScriptInstall(r *http.Request) (any, error) {
	var in struct {
		URL string `json:"url"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if !strings.HasPrefix(in.URL, "https://") && !strings.HasPrefix(in.URL, "http://") {
		return nil, model.Errorf(model.CodeBadRequest, "需要 http(s) 地址")
	}
	info, err := s.Sources.InstallScript(r.Context(), in.URL)
	if err != nil {
		return nil, sourceErr(err)
	}
	return info, nil
}

func (s *Server) sourceRemove(r *http.Request) (any, error) {
	if err := s.Sources.RemoveScript(r.Context(), chi.URLParam(r, "id")); err != nil {
		return nil, sourceErr(err)
	}
	return nil, nil
}

// ---- downloads, tasks, ingest ----

func (s *Server) download(w http.ResponseWriter, r *http.Request) {
	var in model.DownloadRequest
	if err := decode(r, &in); err != nil {
		writeError(w, r, err)
		return
	}
	t, err := s.Tasks.SubmitDownload(r.Context(), uid(r), in)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, t)
}

// Tasks: a user sees and acts on their own tasks, an admin on every task.
func (s *Server) taskGet(r *http.Request, id int64) (any, error) {
	return s.Tasks.GetFor(r.Context(), id, uid(r), isAdmin(r))
}
func (s *Server) taskCancel(r *http.Request, id int64) (any, error) {
	if _, err := s.Tasks.GetFor(r.Context(), id, uid(r), isAdmin(r)); err != nil {
		return nil, err
	}
	return s.Tasks.Cancel(r.Context(), id)
}
func (s *Server) taskRetry(r *http.Request, id int64) (any, error) {
	if _, err := s.Tasks.GetFor(r.Context(), id, uid(r), isAdmin(r)); err != nil {
		return nil, err
	}
	return s.Tasks.Retry(r.Context(), id)
}
func (s *Server) taskDelete(r *http.Request, id int64) (any, error) {
	if _, err := s.Tasks.GetFor(r.Context(), id, uid(r), isAdmin(r)); err != nil {
		return nil, err
	}
	return nil, s.Tasks.Delete(r.Context(), id)
}

func (s *Server) tasksClear(r *http.Request) (any, error) {
	if st := r.URL.Query().Get("state"); st != "finished" {
		return nil, model.Errorf(model.CodeBadRequest, "只能清除已结束的任务（state=finished）")
	}
	return nil, s.Tasks.ClearFinished(r.Context(), ownerFilter(r))
}

func (s *Server) ingestList(r *http.Request) (any, error) {
	return s.Library.IngestItems(r.Context(), ownerFilter(r), r.URL.Query().Get("status"))
}

const maxUpload = 2 << 30

// ingestUpload streams each multipart file part into its own staging folder, then queues them.
func (s *Server) ingestUpload(r *http.Request) (any, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, model.Errorf(model.CodeBadRequest, "需要 multipart/form-data 上传")
	}
	// a full library takes no uploads (checked before the bytes arrive; each import checks again)
	if err := s.Library.NeedRoom(r.Context(), uid(r), 1); err != nil {
		return nil, err
	}
	var paths []string
	var libraryID *int64
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, model.Errorf(model.CodeBadRequest, "上传中断：%v", err)
		}
		switch part.FormName() {
		case "libraryId":
			b, _ := io.ReadAll(io.LimitReader(part, 32))
			if v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil {
				libraryID = &v
			}
		case "file":
			name := filepath.Base(part.FileName())
			if name == "" || name == "." || name == "/" {
				continue
			}
			dir, err := s.Library.UploadDir()
			if err != nil {
				return nil, err
			}
			p := filepath.Join(dir, name)
			out, err := os.Create(p)
			if err != nil {
				return nil, err
			}
			n, err := io.Copy(out, io.LimitReader(part, maxUpload+1))
			out.Close()
			if err != nil {
				os.RemoveAll(dir)
				return nil, model.Errorf(model.CodeBadRequest, "上传中断：%v", err)
			}
			if n > maxUpload {
				os.RemoveAll(dir)
				return nil, model.Errorf(model.CodeTooLarge, "文件太大（最多 2 GB）：%s", name)
			}
			paths = append(paths, p)
		}
		part.Close()
	}
	if len(paths) == 0 {
		return nil, model.Errorf(model.CodeBadRequest, "没有收到文件（字段 file）")
	}
	out := []model.IngestItem{}
	for _, p := range paths {
		it, err := s.Library.IngestFile(r.Context(), p, "upload", libraryID, uid(r))
		if err != nil {
			return nil, err
		}
		out = append(out, *it)
	}
	return out, nil
}

func (s *Server) ingestPatch(r *http.Request, id int64) (any, error) {
	if err := s.Library.CheckIngest(r.Context(), id, uid(r), isAdmin(r)); err != nil {
		return nil, err
	}
	var in library.IngestPatch
	raw, err := decodeRaw(r, &in)
	if err != nil {
		return nil, err
	}
	return s.Library.UpdateIngest(r.Context(), id, in, raw)
}

func (s *Server) ingestApprove(r *http.Request, id int64) (any, error) {
	var in struct {
		LibraryID     *int64 `json:"libraryId"`
		AddAsFormatOf *int64 `json:"addAsFormatOf"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if err := s.Library.CheckIngest(r.Context(), id, uid(r), isAdmin(r)); err != nil {
		return nil, err
	}
	return s.Library.ApproveTask(r.Context(), uid(r), id, in.LibraryID, in.AddAsFormatOf)
}

func (s *Server) ingestReject(r *http.Request, id int64) (any, error) {
	if err := s.Library.CheckIngest(r.Context(), id, uid(r), isAdmin(r)); err != nil {
		return nil, err
	}
	return nil, s.Library.RejectIngest(r.Context(), id)
}

func (s *Server) ingestCover(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		writeError(w, r, err)
		return
	}
	if err := s.Library.CheckIngest(r.Context(), id, uid(r), isAdmin(r)); err != nil {
		writeError(w, r, err)
		return
	}
	data, mt, err := s.Library.IngestCover(r.Context(), id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", mt)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Write(data)
}

// ---- system ----

func dirSize(p string) int64 {
	var n int64
	filepath.Walk(p, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			n += info.Size()
		}
		return nil
	})
	return n
}

func redactProxy(p string) *string {
	if p == "" {
		return nil
	}
	if u, err := url.Parse(p); err == nil && u.User != nil {
		u.User = url.User("***")
		p = u.String()
	}
	return &p
}

func (s *Server) system(r *http.Request) (any, error) {
	libs, err := s.Library.Libraries(r.Context())
	if err != nil {
		return nil, err
	}
	var free int64
	var st syscall.Statfs_t
	if syscall.Statfs(s.Cfg.DataDir, &st) == nil {
		free = int64(st.Bavail) * int64(st.Bsize)
	}
	var fs any
	if s.Cfg.FlareSolverrURL != "" {
		fs = s.Cfg.FlareSolverrURL
	}
	db := int64(0)
	for _, f := range []string{"bookhub.db", "bookhub.db-wal"} {
		if st, err := os.Stat(s.Cfg.Path(f)); err == nil {
			db += st.Size()
		}
	}
	return map[string]any{
		"version": s.Version, "dataDir": s.Cfg.DataDir, "dbSize": db, "coversSize": dirSize(s.Cfg.Path("covers")),
		"cacheSize": dirSize(s.Cfg.Path("cache")), "freeDisk": free, "libraries": libs,
		"flaresolverr": map[string]any{"configured": s.Cfg.FlareSolverrURL != "", "url": fs},
		"proxy":        redactProxy(s.Cfg.Proxy), "startedAt": s.StartedAt.UTC(),
	}, nil
}

func (s *Server) cacheClear(r *http.Request) (any, error) {
	dir := s.Cfg.Path("cache")
	freed := dirSize(dir)
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return nil, err
		}
	}
	thumbs := s.Cfg.Path("covers", "thumbs")
	freed += dirSize(thumbs)
	os.RemoveAll(thumbs)
	log.Info("cache cleared", "freed", freed)
	return map[string]any{"freed": freed}, nil
}

// updatePublish is POST /api/admin/updates (scripts/ota.sh): multipart bundle + runtimeVersion, message, commit.
func (s *Server) updatePublish(r *http.Request) (any, error) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		return nil, model.Errorf(model.CodeBadRequest, "请求格式不正确：%v", err)
	}
	f, _, err := r.FormFile("bundle")
	if err != nil {
		return nil, model.Errorf(model.CodeBadRequest, "缺少 bundle 文件")
	}
	defer f.Close()
	u, err := s.Updates.Store(f, r.FormValue("runtimeVersion"), r.FormValue("message"), r.FormValue("commit"))
	if err != nil {
		return nil, err
	}
	platforms := []string{}
	for p := range u.Manifests {
		platforms = append(platforms, p)
	}
	return map[string]any{"id": u.ID, "createdAt": u.CreatedAt, "platforms": platforms}, nil
}

// updateList is GET /api/admin/updates?runtimeVersion=.
func (s *Server) updateList(r *http.Request) (any, error) {
	list, err := s.Updates.List(r.URL.Query().Get("runtimeVersion"))
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i].Manifests = nil
	}
	return list, nil
}
