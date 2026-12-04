package library

// Storage: where a library's book files live (docs/DESIGN.md §5 "Storage").
//   local     a folder on the server host (fsnotify watch, files read in place)
//   openlist  a folder in OpenList (e.g. a 115 mount); root_path and book_file.path are OpenList paths.
//             No watch: scans list the folder (on demand and every 6 h). The server reads a file from
//             the bounded file cache (data/cache/files), filling it from OpenList on a miss; clients
//             download through signed OpenList links (GET /api/files/{id}/link).

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"bookhub/internal/formats"
	"bookhub/internal/model"
	"bookhub/internal/openlist"
)

const (
	StorageLocal    = "local"
	StorageOpenList = "openlist"
)

// remoteScanEvery is the scheduled scan of openlist libraries (new files imported, missing ones reported).
const remoteScanEvery = 6 * time.Hour

// slowFetch: fills slower than this leave a log line.
const slowFetch = 3 * time.Second

type storage interface {
	kind() string
	// walk lists the book files under scope (recursive). refresh asks remote storage to bypass its
	// directory cache.
	walk(ctx context.Context, l *libRow, scope string, refresh bool) ([]candidate, error)
	stat(ctx context.Context, p string) (candidate, error)
	exists(ctx context.Context, p string) bool
	isDir(ctx context.Context, p string) bool
	// local returns a readable local path for a file (the file itself, or the cached copy).
	local(ctx context.Context, c candidate) (string, error)
	// put moves a local file into the library at dst (parents created) and returns it as a candidate.
	put(ctx context.Context, src, dst string) (candidate, error)
	remove(ctx context.Context, p string) error
}

func (m *Manager) storageFor(l *libRow) storage {
	if l.Storage == StorageOpenList {
		return &remoteStorage{m: m}
	}
	return localStorage{}
}

// storageOf returns the storage of a file's library.
func (m *Manager) storageOf(ctx context.Context, f *FileRow) (storage, error) {
	l, err := m.libraryRow(ctx, f.LibraryID)
	if err != nil {
		return nil, err
	}
	return m.storageFor(l), nil
}

// LocalFile returns a readable local path for a book file (remote files: the cached copy, filled on a
// miss). OPDS downloads use it.
func (m *Manager) LocalFile(ctx context.Context, f *FileRow) (string, error) {
	return m.localFile(ctx, f)
}

func (m *Manager) localFile(ctx context.Context, f *FileRow) (string, error) {
	st, err := m.storageOf(ctx, f)
	if err != nil {
		return "", err
	}
	return st.local(ctx, candidate{path: f.Path, size: f.Size, mtime: f.Mtime, folder: f.Format == "folder"})
}

// ---- local ----

type localStorage struct{}

func (localStorage) kind() string { return StorageLocal }

func (localStorage) walk(_ context.Context, l *libRow, scope string, _ bool) ([]candidate, error) {
	return walkLibrary(l, scope)
}

func (localStorage) stat(_ context.Context, p string) (candidate, error) {
	st, err := os.Stat(p)
	if err != nil {
		return candidate{}, err
	}
	return candidate{path: p, local: p, size: st.Size(), mtime: st.ModTime().Unix(), folder: st.IsDir()}, nil
}

func (localStorage) exists(_ context.Context, p string) bool { return exists(p) }
func (localStorage) isDir(_ context.Context, p string) bool  { return isDir(p) }

func (localStorage) local(_ context.Context, c candidate) (string, error) {
	if !exists(c.path) {
		return "", model.Errorf(model.CodeNotFound, "文件已不在磁盘上：%s", filepath.Base(c.path))
	}
	return c.path, nil
}

func (s localStorage) put(ctx context.Context, src, dst string) (candidate, error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return candidate{}, model.Errorf(model.CodeInternal, "无法创建文件夹：%v", err).Wrap(err)
	}
	if err := moveFile(src, dst); err != nil {
		return candidate{}, model.Errorf(model.CodeInternal, "无法移动文件到书库：%v", err).Wrap(err)
	}
	return s.stat(ctx, dst)
}

func (localStorage) remove(_ context.Context, p string) error {
	if err := os.RemoveAll(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// ---- openlist ----

type remoteStorage struct{ m *Manager }

func (r *remoteStorage) kind() string { return StorageOpenList }

func (r *remoteStorage) client() (*openlist.Client, error) {
	if r.m.ol == nil {
		return nil, model.Errorf(model.CodeBadRequest, "没有配置 OpenList（OPENLIST_URL）").WithAction(model.ActionSettings, "打开设置")
	}
	return r.m.ol, nil
}

func olErr(err error, what string) error {
	var ue *model.UserError
	if errors.As(err, &ue) {
		return err
	}
	if openlist.IsNotFound(err) {
		return model.Errorf(model.CodeNotFound, "OpenList 中没有：%s", what).Wrap(err)
	}
	return model.Errorf(model.CodeUnavailable, "未能访问 OpenList：%v", err).WithAction(model.ActionRetry, "重试").Wrap(err)
}

// walk lists scope recursively. Image folders (comic page folders) are not read from remote storage:
// reading one would download every page; they are skipped with a log line.
func (r *remoteStorage) walk(ctx context.Context, l *libRow, scope string, refresh bool) ([]candidate, error) {
	c, err := r.client()
	if err != nil {
		return nil, err
	}
	var out []candidate
	skipped := 0
	var visit func(dir string) error
	visit = func(dir string) error {
		ents, err := c.List(ctx, dir, refresh)
		if err != nil {
			if dir == scope {
				return olErr(err, dir)
			}
			log.Warn("scan: unreadable remote folder skipped", "path", dir, "err", err)
			return nil
		}
		images := 0
		for _, e := range ents {
			if isHidden(e.Name) {
				continue
			}
			p := path.Join(dir, e.Name)
			if e.IsDir {
				if err := visit(p); err != nil {
					return err
				}
				continue
			}
			if formats.IsBookFile(e.Name) {
				out = append(out, candidate{path: p, size: e.Size, mtime: e.Modified.Unix()})
			} else if formats.IsImageName(e.Name) {
				images++
			}
		}
		if images > 0 && l.Kind == model.KindComic && dir != l.RootPath {
			skipped++
		}
		return ctx.Err()
	}
	if err := visit(scope); err != nil {
		return nil, err
	}
	if skipped > 0 {
		log.Warn("scan: image folders in remote storage are not supported, pack them as CBZ", "library", l.Name, "folders", skipped)
	}
	sort.Slice(out, func(i, j int) bool { return formats.NaturalLess(out[i].path, out[j].path) })
	return out, nil
}

func (r *remoteStorage) stat(ctx context.Context, p string) (candidate, error) {
	c, err := r.client()
	if err != nil {
		return candidate{}, err
	}
	e, err := c.Get(ctx, p)
	if err != nil {
		return candidate{}, olErr(err, p)
	}
	return candidate{path: p, size: e.Size, mtime: e.Modified.Unix(), folder: e.IsDir}, nil
}

func (r *remoteStorage) exists(ctx context.Context, p string) bool {
	_, err := r.stat(ctx, p)
	return err == nil
}

func (r *remoteStorage) isDir(ctx context.Context, p string) bool {
	c, err := r.stat(ctx, p)
	return err == nil && c.folder
}

// cacheKey: a remote file's copy is valid while path and size match (mtimes from remote listings
// are not reliable enough to invalidate on).
func cacheKey(p string, size int64) string { return p + "\x00" + strconv.FormatInt(size, 10) }

func (r *remoteStorage) local(ctx context.Context, c candidate) (string, error) {
	if c.local != "" {
		return c.local, nil
	}
	if c.folder {
		return "", model.Errorf(model.CodeUnsupportedFormat, "远程书库不支持图片文件夹：%s", path.Base(c.path))
	}
	cl, err := r.client()
	if err != nil {
		return "", err
	}
	start := time.Now()
	fetched := false
	p, err := r.m.fcache.Fill(ctx, cacheKey(c.path, c.size), path.Base(c.path), c.size, func(ctx context.Context, w io.Writer) (int64, error) {
		fetched = true
		return cl.Download(ctx, c.path, w)
	})
	if err != nil {
		log.Warn("remote file fetch failed", "path", c.path, "err", err)
		return "", olErr(err, c.path)
	}
	if d := time.Since(start); fetched && d > slowFetch {
		log.Info("slow remote fetch", "path", c.path, "bytes", c.size, "took", d.Round(time.Millisecond))
	}
	return p, nil
}

// put uploads src to dst, verifies the size and keeps src as the cached copy.
func (r *remoteStorage) put(ctx context.Context, src, dst string) (candidate, error) {
	c, err := r.client()
	if err != nil {
		return candidate{}, err
	}
	st, err := os.Stat(src)
	if err != nil {
		return candidate{}, err
	}
	if err := c.Mkdir(ctx, path.Dir(dst)); err != nil {
		return candidate{}, olErr(err, path.Dir(dst))
	}
	start := time.Now()
	if err := c.Put(ctx, src, dst); err != nil {
		log.Warn("upload failed", "path", dst, "err", err)
		return candidate{}, model.Errorf(model.CodeUnavailable, "未能上传到 OpenList：%v", err).WithAction(model.ActionRetry, "重试").Wrap(err)
	}
	got, err := r.stat(ctx, dst)
	if err != nil {
		return candidate{}, err
	}
	if got.size != st.Size() {
		return candidate{}, model.Errorf(model.CodeUnavailable, "上传后大小不一致（%d / %d 字节）", got.size, st.Size())
	}
	log.Info("uploaded", "path", dst, "bytes", got.size, "took", time.Since(start).Round(time.Millisecond))
	if p, err := r.m.fcache.Adopt(cacheKey(dst, got.size), path.Base(dst), src); err == nil {
		got.local = p
	} else {
		log.Warn("upload: cached copy not kept", "path", dst, "err", err)
		os.Remove(src)
	}
	return got, nil
}

func (r *remoteStorage) remove(ctx context.Context, p string) error {
	c, err := r.client()
	if err != nil {
		return err
	}
	if err := c.Remove(ctx, path.Dir(p), path.Base(p)); err != nil && !openlist.IsNotFound(err) {
		return olErr(err, p)
	}
	return nil
}

// dropCached removes the cached copy of a remote file.
func (m *Manager) dropCached(f FileRow) {
	if m.fcache != nil {
		m.fcache.Remove(cacheKey(f.Path, f.Size), path.Base(f.Path))
	}
}

// ---- links (GET /api/files/{id}/link) ----

// FileLink is where a client downloads a book file's bytes.
type FileLink struct {
	URL       string     `json:"url"`
	Direct    bool       `json:"direct"` // true: no Authorization header (signed OpenList link)
	Size      int64      `json:"size"`
	Format    string     `json:"format"` // format of the bytes at url (txt is served converted: epub)
	ETag      string     `json:"etag"`
	ExpiresAt *time.Time `json:"expiresAt"`
}

// ETag is a stable content id of a book file: full MD5 when known, else partial MD5 + size.
func ETag(f *FileRow) string {
	if f.MD5 != "" {
		return f.MD5
	}
	return fmt.Sprintf("%s-%d", f.PartialMD5, f.Size)
}

func (m *Manager) Link(ctx context.Context, fileID int64) (*FileLink, error) {
	f, err := m.File(ctx, fileID)
	if err != nil {
		return nil, err
	}
	if f.Format == "folder" {
		return nil, model.Errorf(model.CodeBadRequest, "图片文件夹请按页读取")
	}
	if f.Status == "missing" {
		return nil, model.Errorf(model.CodeNotFound, "文件已不在书库中：%s", path.Base(f.Path))
	}
	st, err := m.storageOf(ctx, f)
	if err != nil {
		return nil, err
	}
	out := &FileLink{Size: f.Size, Format: f.Format, ETag: ETag(f)}
	if st.kind() == StorageOpenList && f.Format != "txt" {
		cl, err := (&remoteStorage{m: m}).client()
		if err != nil {
			return nil, err
		}
		l, err := cl.PublicLink(ctx, f.Path)
		if err != nil {
			log.Warn("link: sign failed", "path", f.Path, "err", err)
			return nil, olErr(err, f.Path)
		}
		out.URL, out.Direct, out.ExpiresAt = l.URL, true, l.ExpiresAt
		return out, nil
	}
	if f.Format == "txt" { // the reader opens the EPUB converted by the server
		_, p, _, err := m.ContentPath(ctx, fileID)
		if err != nil {
			return nil, err
		}
		if s, err := os.Stat(p); err == nil {
			out.Size = s.Size()
		}
		out.Format = "epub"
	}
	out.URL = fmt.Sprintf("%s/api/files/%d/content", m.cfg.BaseURL, f.ID)
	return out, nil
}

// ---- folder picker for remote roots ----

func (m *Manager) remoteDirs(ctx context.Context, p string) (map[string]any, error) {
	c, err := (&remoteStorage{m: m}).client()
	if err != nil {
		return nil, err
	}
	if p == "" {
		p = "/"
	}
	p = path.Clean(p)
	if !path.IsAbs(p) {
		return nil, model.Errorf(model.CodeBadRequest, "需要绝对路径")
	}
	ents, err := c.List(ctx, p, false)
	if err != nil {
		return nil, olErr(err, p)
	}
	dirs := []string{}
	for _, e := range ents {
		if e.IsDir && !isHidden(e.Name) {
			dirs = append(dirs, e.Name)
		}
	}
	var parent any
	if pp := path.Dir(p); pp != p {
		parent = pp
	}
	return map[string]any{"path": p, "parent": parent, "dirs": dirs}, nil
}

// ---- scheduled scan ----

func (m *Manager) remoteScanLoop(ctx context.Context) {
	t := time.NewTicker(remoteScanEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			libs, err := m.libraryRows(ctx)
			if err != nil {
				log.Error("scheduled scan: libraries", "err", err)
				continue
			}
			for _, l := range libs {
				if l.Storage == StorageOpenList {
					if _, err := m.Scan(ctx, l.ID, false, 0); err != nil {
						log.Error("scheduled scan failed", "library", l.Name, "err", err)
					}
				}
			}
		}
	}
}
