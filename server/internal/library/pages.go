package library

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"bookhub/internal/formats"
	"bookhub/internal/imaging"
	"bookhub/internal/model"
)

// Comic pages (CBZ, CBR, image folders) for the reader: page list with sizes, page images with an
// optional width resize (cached in data/cache/pages). CBR files are unpacked once into the cache.

type PageInfo struct {
	Index  int    `json:"index"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Name   string `json:"name"`
}

type FilePages struct {
	Count int        `json:"count"`
	Pages []PageInfo `json:"pages"`
}

type pageEntry struct {
	mtime int64
	pages *FilePages
}

type pageCache struct {
	mu    sync.Mutex
	max   int
	items map[int64]pageEntry
	order []int64
}

func newPageCache(max int) *pageCache { return &pageCache{max: max, items: map[int64]pageEntry{}} }

func (c *pageCache) get(id, mtime int64) *FilePages {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.items[id]; ok && e.mtime == mtime {
		return e.pages
	}
	return nil
}

func (c *pageCache) put(id, mtime int64, p *FilePages) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.items[id]; !ok {
		c.order = append(c.order, id)
		if len(c.order) > c.max {
			delete(c.items, c.order[0])
			c.order = c.order[1:]
		}
	}
	c.items[id] = pageEntry{mtime: mtime, pages: p}
}

func (m *Manager) cacheDir(f *FileRow) string {
	return m.cfg.Path("cache", "pages", fmt.Sprintf("%d-%d", f.ID, f.Mtime))
}

// openPages opens the page images of a comic file (remote files are read from the file cache).
func (m *Manager) openPages(ctx context.Context, f *FileRow) (formats.PageSource, error) {
	switch f.Format {
	case "cbz", "folder":
		p, err := m.localFile(ctx, f)
		if err != nil {
			return nil, err
		}
		return formats.OpenPages(p, f.Format)
	case "cbr":
		dir := filepath.Join(m.cacheDir(f), "raw")
		if !exists(dir) {
			p, err := m.localFile(ctx, f)
			if err != nil {
				return nil, err
			}
			if err := formats.ExtractRarImages(p, dir); err != nil {
				return nil, model.Errorf(model.CodeInternal, "未能解压 CBR 文件").Wrap(err)
			}
		}
		return formats.OpenPages(dir, "folder")
	}
	return nil, model.Errorf(model.CodeBadRequest, "%s 文件没有图片页面（由阅读器渲染）", f.Format)
}

func (m *Manager) Pages(ctx context.Context, fileID int64) (*FilePages, error) {
	f, err := m.File(ctx, fileID)
	if err != nil {
		return nil, err
	}
	if p := m.pages.get(f.ID, f.Mtime); p != nil {
		return p, nil
	}
	ps, err := m.openPages(ctx, f)
	if err != nil {
		return nil, err
	}
	defer ps.Close()
	out := &FilePages{Pages: []PageInfo{}}
	for i, n := range ps.Names() {
		pi := PageInfo{Index: i, Name: filepath.Base(n)}
		if rc, err := ps.Open(i); err == nil {
			pi.Width, pi.Height, _ = imaging.Size(rc)
			rc.Close()
		}
		out.Pages = append(out.Pages, pi)
	}
	out.Count = len(out.Pages)
	m.pages.put(f.ID, f.Mtime, out)
	return out, nil
}

// Page returns one page image; w > 0 resizes to that width (JPEG, cached).
func (m *Manager) Page(ctx context.Context, fileID int64, index, w int) ([]byte, string, error) {
	f, err := m.File(ctx, fileID)
	if err != nil {
		return nil, "", err
	}
	var cached string
	if w > 0 {
		if w > 4096 {
			w = 4096
		}
		cached = filepath.Join(m.cacheDir(f), fmt.Sprintf("%d-w%d.jpg", index, w))
		if b, err := os.ReadFile(cached); err == nil {
			return b, "image/jpeg", nil
		}
	}
	ps, err := m.openPages(ctx, f)
	if err != nil {
		return nil, "", err
	}
	defer ps.Close()
	names := ps.Names()
	if index < 0 || index >= len(names) {
		return nil, "", model.Errorf(model.CodeNotFound, "没有第 %d 页", index+1)
	}
	rc, err := ps.Open(index)
	if err != nil {
		return nil, "", err
	}
	data, err := io.ReadAll(io.LimitReader(rc, 128<<20))
	rc.Close()
	if err != nil {
		return nil, "", err
	}
	mime := formats.ImageMIME(filepath.Ext(names[index]))
	if w <= 0 {
		return data, mime, nil
	}
	img, err := imaging.Decode(data)
	if err != nil {
		// formats without a pure-Go decoder (AVIF) are served as they are
		return data, mime, nil
	}
	if img.Bounds().Dx() <= w {
		return data, mime, nil
	}
	out, err := imaging.JPEG(imaging.ResizeWidth(img, w))
	if err != nil {
		return nil, "", err
	}
	if err := os.MkdirAll(filepath.Dir(cached), 0o755); err == nil {
		tmp := cached + ".tmp"
		if os.WriteFile(tmp, out, 0o644) == nil {
			os.Rename(tmp, cached)
		}
	}
	return out, "image/jpeg", nil
}

// ContentPath returns the local file to stream for a book file and its MIME type: the file itself
// (remote files: the cached copy, filled on a miss), or for TXT an EPUB converted once and cached
// (the reader opens EPUB).
func (m *Manager) ContentPath(ctx context.Context, fileID int64) (*FileRow, string, string, error) {
	f, err := m.File(ctx, fileID)
	if err != nil {
		return nil, "", "", err
	}
	if f.Status == "missing" {
		return nil, "", "", model.Errorf(model.CodeNotFound, "文件已不在书库中：%s", filepath.Base(f.Path))
	}
	ff := formats.ByID(f.Format)
	if ff == nil {
		return nil, "", "", model.Errorf(model.CodeUnsupportedFormat, "不支持的格式：%s", f.Format)
	}
	if f.Format == "folder" {
		return nil, "", "", model.Errorf(model.CodeBadRequest, "图片文件夹请按页读取")
	}
	out := m.cfg.Path("cache", "txt", fmt.Sprintf("%d-%d.epub", f.ID, f.Mtime))
	if f.Format == "txt" && exists(out) {
		return f, out, "application/epub+zip", nil
	}
	local, err := m.localFile(ctx, f)
	if err != nil {
		return nil, "", "", err
	}
	if f.Format != "txt" {
		return f, local, ff.MIME, nil
	}
	{
		var title string
		var author string
		m.db.QueryRowContext(ctx, `SELECT title FROM book WHERE id = ?`, f.BookID).Scan(&title)
		m.db.QueryRowContext(ctx, `SELECT p.name FROM book_person bp JOIN person p ON p.id = bp.person_id WHERE bp.book_id = ? AND bp.role = 'author' ORDER BY bp.position LIMIT 1`, f.BookID).Scan(&author)
		os.MkdirAll(filepath.Dir(out), 0o755)
		if err := formats.TxtToEPUB(local, out, title, author); err != nil {
			return nil, "", "", model.Errorf(model.CodeInternal, "未能转换 TXT").Wrap(err)
		}
	}
	return f, out, "application/epub+zip", nil
}
