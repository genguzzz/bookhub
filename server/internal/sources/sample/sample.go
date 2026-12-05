// Package sample has two offline sources over data/sample (built by scripts/sample-library.sh) so the
// whole search → download → import pipeline can be tested without network. Ebooks are the files in
// data/sample/books; comics are the folders of page images in data/sample/comics/<title>/<chapter>/.
// Ids are base64url of the file / folder names. An empty query lists everything.
package sample

import (
	"context"
	"io"
	"mime"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"bookhub/internal/model"
	"bookhub/internal/sources/srcutil"
)

// Present reports whether the sample data exists; without it the sample sources are not registered.
func Present(dir string) bool {
	_, err := os.Stat(dir)
	return err == nil
}

func notReady(root string) *model.UserError {
	return model.Errorf(model.CodeUnavailable, "没有样例数据，请先运行 scripts/sample-library.sh").WithAction(model.ActionSettings, "打开设置").
		Wrap(&os.PathError{Op: "stat", Path: root, Err: os.ErrNotExist})
}

func status(root string) model.SourceStatus {
	if _, err := os.Stat(root); err != nil {
		return srcutil.Status(model.SourceNeedsSetup, "没有样例数据（scripts/sample-library.sh）", nil)
	}
	return srcutil.Status(model.SourceOK, "", []model.LabelValue{{Label: "目录", Value: root}})
}

func match(q, name string) bool {
	q = strings.ToLower(strings.TrimSpace(q))
	return q == "" || strings.Contains(strings.ToLower(name), q)
}

// decode turns an id back into a single path element under root (no traversal).
func decode(id string) (string, error) {
	name, err := srcutil.DecodeID(id)
	if err != nil || name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return "", srcutil.BadID()
	}
	return name, nil
}

// ---------- ebooks ----------

type Source struct {
	root string
}

func New(root string) *Source { return &Source{root: root} }

func (s *Source) Info() model.SourceInfo {
	return model.SourceInfo{
		ID: "sample", Name: "本地样例", Kind: model.KindEbook, Version: "1",
		Hosts:   []string{},
		Caps:    model.SourceCaps{Search: true, Download: true},
		Filters: []model.SourceFilter{},
	}
}

func (s *Source) Status(ctx context.Context) model.SourceStatus { return status(s.root) }

func (s *Source) item(name string, size int64) model.SourceItem {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
	return model.SourceItem{SourceID: "sample", ID: srcutil.EncodeID(name), Kind: model.KindEbook,
		Title: strings.TrimSuffix(name, filepath.Ext(name)), Authors: []string{}, Formats: []string{ext},
		Size: srcutil.I64(size), Tags: []string{}}
}

func (s *Source) Search(ctx context.Context, q model.Query) (*model.SourcePage, error) {
	ents, err := os.ReadDir(s.root)
	if err != nil {
		return nil, notReady(s.root)
	}
	page := &model.SourcePage{Items: []model.SourceItem{}, Page: max(q.Page, 1)}
	if page.Page > 1 {
		return page, nil
	}
	for _, e := range ents {
		if e.IsDir() || !match(q.Q, e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		page.Items = append(page.Items, s.item(e.Name(), info.Size()))
	}
	return page, nil
}

func (s *Source) Detail(ctx context.Context, itemID string) (*model.SourceDetail, error) {
	name, err := decode(itemID)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(filepath.Join(s.root, name))
	if err != nil || info.IsDir() {
		return nil, model.Errorf(model.CodeNotFound, "没有这个样例文件")
	}
	it := s.item(name, info.Size())
	return &model.SourceDetail{SourceItem: it, Chapters: []model.Chapter{}, Extra: []model.LabelValue{},
		Variants: []model.Variant{{ID: "file", Format: it.Formats[0], Size: it.Size, Label: srcutil.VariantLabel(it.Formats[0], info.Size(), "")}}}, nil
}

func (s *Source) Fetch(ctx context.Context, itemID, variantID string) (*model.Download, error) {
	name, err := decode(itemID)
	if err != nil {
		return nil, err
	}
	if variantID != "file" {
		return nil, srcutil.BadID()
	}
	p := filepath.Join(s.root, name)
	info, err := os.Stat(p)
	if err != nil {
		return nil, model.Errorf(model.CodeNotFound, "没有这个样例文件")
	}
	return &model.Download{
		Filename: name,
		Format:   "", // detected by the format registry (one sample is a fake EPUB on purpose)
		Size:     info.Size(),
		Open: func(ctx context.Context, offset int64) (io.ReadCloser, int64, error) {
			f, err := os.Open(p)
			if err != nil {
				return nil, -1, err
			}
			if _, err := f.Seek(offset, io.SeekStart); err != nil {
				f.Close()
				return nil, -1, err
			}
			return f, info.Size(), nil
		},
	}, nil
}

var (
	_ model.Source         = (*Source)(nil)
	_ model.EbookFetcher   = (*Source)(nil)
	_ model.StatusReporter = (*Source)(nil)
)

// ---------- comics ----------

// ComicSource serves data/sample/comics/<title>/<chapter>/<page>.png as an online comic.
type ComicSource struct {
	root string
}

func NewComic(root string) *ComicSource { return &ComicSource{root: root} }

func (s *ComicSource) Info() model.SourceInfo {
	return model.SourceInfo{
		ID: "sample-comic", Name: "本地样例漫画", Kind: model.KindComic, Version: "1",
		Hosts:   []string{},
		Caps:    model.SourceCaps{Search: true, Download: true, Pages: true},
		Filters: []model.SourceFilter{},
	}
}

func (s *ComicSource) Status(ctx context.Context) model.SourceStatus { return status(s.root) }

func (s *ComicSource) Search(ctx context.Context, q model.Query) (*model.SourcePage, error) {
	ents, err := os.ReadDir(s.root)
	if err != nil {
		return nil, notReady(s.root)
	}
	page := &model.SourcePage{Items: []model.SourceItem{}, Page: max(q.Page, 1)}
	if page.Page > 1 {
		return page, nil
	}
	for _, e := range ents {
		if e.IsDir() && match(q.Q, e.Name()) {
			page.Items = append(page.Items, model.SourceItem{SourceID: "sample-comic", ID: srcutil.EncodeID(e.Name()),
				Kind: model.KindComic, Title: e.Name(), Authors: []string{}, Formats: []string{}, Tags: []string{}})
		}
	}
	return page, nil
}

var digitsRE = regexp.MustCompile(`\d+(\.\d+)?`)

func (s *ComicSource) Detail(ctx context.Context, itemID string) (*model.SourceDetail, error) {
	title, err := decode(itemID)
	if err != nil {
		return nil, err
	}
	ents, err := os.ReadDir(filepath.Join(s.root, title))
	if err != nil {
		return nil, model.Errorf(model.CodeNotFound, "没有这部样例漫画")
	}
	var chapters []model.Chapter
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		pages, _ := s.pageFiles(title, e.Name())
		n := len(pages)
		c := model.Chapter{ID: srcutil.EncodeID(e.Name()), Title: e.Name(), Pages: &n}
		if m := digitsRE.FindString(e.Name()); m != "" {
			c.Number = srcutil.Float(m)
		}
		chapters = append(chapters, c)
	}
	sort.SliceStable(chapters, func(i, j int) bool {
		a, b := chapters[i].Number, chapters[j].Number
		if a != nil && b != nil {
			return *a < *b
		}
		return chapters[i].Title < chapters[j].Title
	})
	if chapters == nil {
		chapters = []model.Chapter{}
	}
	it := model.SourceItem{SourceID: "sample-comic", ID: itemID, Kind: model.KindComic, Title: title,
		Authors: []string{}, Formats: []string{}, Tags: []string{}}
	if len(chapters) > 0 {
		it.LatestChapter = &chapters[len(chapters)-1].Title
	}
	return &model.SourceDetail{SourceItem: it, Variants: []model.Variant{}, Chapters: chapters, Extra: []model.LabelValue{}}, nil
}

func (s *ComicSource) pageFiles(title, chapter string) ([]string, error) {
	ents, err := os.ReadDir(filepath.Join(s.root, title, chapter))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range ents {
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".avif":
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out, nil
}

func (s *ComicSource) Pages(ctx context.Context, itemID, chapterID string) ([]model.PageRef, error) {
	title, err := decode(itemID)
	if err != nil {
		return nil, err
	}
	chapter, err := decode(chapterID)
	if err != nil {
		return nil, err
	}
	files, err := s.pageFiles(title, chapter)
	if err != nil {
		return nil, model.Errorf(model.CodeNotFound, "没有这一话")
	}
	out := make([]model.PageRef, len(files))
	for i, f := range files {
		out[i] = model.PageRef{Index: i, Ref: strings.Join([]string{title, chapter, f}, "/")}
	}
	return out, nil
}

func (s *ComicSource) FetchPage(ctx context.Context, p model.PageRef) (io.ReadCloser, string, error) {
	parts := strings.Split(p.Ref, "/")
	if len(parts) != 3 {
		return nil, "", srcutil.BadID()
	}
	for _, x := range parts {
		if x == "" || x == "." || x == ".." || strings.Contains(x, `\`) {
			return nil, "", srcutil.BadID()
		}
	}
	f, err := os.Open(filepath.Join(s.root, parts[0], parts[1], parts[2]))
	if err != nil {
		return nil, "", model.Errorf(model.CodeNotFound, "没有这一页")
	}
	ct := mime.TypeByExtension(filepath.Ext(parts[2]))
	if ct == "" {
		ct = "application/octet-stream"
	}
	return f, ct, nil
}

var (
	_ model.Source         = (*ComicSource)(nil)
	_ model.ComicFetcher   = (*ComicSource)(nil)
	_ model.StatusReporter = (*ComicSource)(nil)
)
