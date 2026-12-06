package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"bookhub/internal/model"
)

// readingPayload is everything the reader needs to open a book: what used to be six requests
// (book, progress, annotations, global and per-book settings, the series for "Next book", a comic's page list)
// in one, so opening a book costs one round trip instead of a chain of them.
type readingPayload struct {
	Book        *model.Book          `json:"book"`
	FileID      int64                `json:"fileId"`
	Progress    *model.Progress      `json:"progress"`
	Annotations []model.Annotation   `json:"annotations"`
	Settings    json.RawMessage      `json:"settings"`
	Override    json.RawMessage      `json:"override"`
	Next        *readingNext         `json:"next"`
	Pages       any                  `json:"pages"`
}

type readingNext struct {
	BookID int64  `json:"bookId"`
	Title  string `json:"title"`
}

// GET /api/books/{id}/reading?file={fileId} (docs/API.md §"Reading").
func (s *Server) reading(r *http.Request, id int64) (any, error) {
	ctx, user := r.Context(), uid(r)
	book, err := s.Library.Book(ctx, user, id)
	if err != nil {
		return nil, err
	}
	file := pickReadable(book, qInt64(r, "file"))
	if file == nil {
		return nil, model.Errorf(model.CodeNotFound, "这本书没有能打开的文件")
	}
	out := readingPayload{Book: book, FileID: file.ID}
	var wg sync.WaitGroup
	var errs [6]error
	run := func(i int, fn func() error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = fn()
		}()
	}
	run(0, func() (err error) { out.Progress, err = s.Library.Progress(ctx, user, id); return })
	run(1, func() (err error) { out.Annotations, err = s.Library.Annotations(ctx, user, id); return })
	run(2, func() (err error) { out.Settings, _, err = s.Library.ReaderSettings(ctx, user, 0); return })
	run(3, func() (err error) { out.Override, _, err = s.Library.ReaderSettings(ctx, user, id); return })
	run(4, func() error {
		if book.Series == nil {
			return nil
		}
		se, err := s.Library.Series(ctx, user, book.Series.ID)
		if err != nil || se == nil { // the series is a nicety: never fail opening the book over it
			return nil
		}
		for i, b := range se.Books {
			if b.ID == id && i+1 < len(se.Books) {
				out.Next = &readingNext{BookID: se.Books[i+1].ID, Title: se.Books[i+1].Title}
			}
		}
		return nil
	})
	run(5, func() error {
		if file.Engine != "comic" {
			return nil
		}
		p, err := s.Library.Pages(ctx, file.ID)
		if err != nil {
			return err
		}
		out.Pages = p
		return nil
	})
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	if out.Annotations == nil {
		out.Annotations = []model.Annotation{}
	}
	return out, nil
}

// pickReadable is the client's file choice (shared/api-client.ts PREFERRED order): the asked-for file, else the
// best format the server has.
func pickReadable(b *model.Book, want int64) *model.BookFile {
	var best *model.BookFile
	bestRank := 99
	for i := range b.Files {
		f := &b.Files[i]
		if f.Status != "ok" {
			continue
		}
		if want != 0 && f.ID == want {
			return f
		}
		if r := formatRank(f.Format); r < bestRank {
			best, bestRank = f, r
		}
	}
	if want != 0 {
		return nil
	}
	return best
}

var preferredFormats = []string{"epub", "azw3", "kf8", "mobi", "fb2", "fbz", "txt", "cbz", "cbr", "cb7", "zip", "pdf"}

func formatRank(f string) int {
	f = strings.ToLower(f)
	for i, p := range preferredFormats {
		if p == f {
			return i
		}
	}
	return 99
}

func qInt64(r *http.Request, key string) int64 {
	n, _ := strconv.ParseInt(r.URL.Query().Get(key), 10, 64)
	return n
}
