package api

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"bookhub/internal/formats"
	"bookhub/internal/library"
	"bookhub/internal/model"
)

// decodeRaw reads a JSON body into dst and also returns the set of keys that were present
// (PATCH semantics: a key with null clears the field).
func decodeRaw(r *http.Request, dst any) (map[string]json.RawMessage, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return nil, model.Errorf(model.CodeBadRequest, "请求读取失败")
	}
	raw := map[string]json.RawMessage{}
	if len(strings.TrimSpace(string(body))) == 0 {
		return raw, nil
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, model.Errorf(model.CodeBadRequest, "请求格式不正确：%v", err)
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return nil, model.Errorf(model.CodeBadRequest, "请求格式不正确：%v", err)
	}
	return raw, nil
}

func qInt(r *http.Request, name string, def int) int {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func uid(r *http.Request) int64 { return principal(r).User.ID }

// handle wraps a handler returning (value, error) into JSON; status 200 unless the value is nil (204).
func handle(fn func(r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := fn(r)
		if err != nil {
			writeError(w, r, err)
			return
		}
		if v == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeJSON(w, 200, v)
	}
}

func withID(name string, fn func(r *http.Request, id int64) (any, error)) http.HandlerFunc {
	return handle(func(r *http.Request) (any, error) {
		id, err := idParam(r, name)
		if err != nil {
			return nil, err
		}
		return fn(r, id)
	})
}

// ---- libraries ----

func (s *Server) libraries(r *http.Request) (any, error) { return s.Library.LibrariesFor(r.Context(), uid(r)) }

// formatList is GET /api/formats: the format registry (formats.Registry) for clients' pickers and filters.
func (s *Server) formatList(r *http.Request) (any, error) {
	type format struct {
		ID         string     `json:"id"`
		Label      string     `json:"label"`
		Kind       model.Kind `json:"kind"`
		Extensions []string   `json:"extensions"`
	}
	out := []format{}
	for _, f := range formats.Registry {
		label := strings.ToUpper(f.ID)
		if f.ID == "folder" {
			label = "图片文件夹"
		}
		out = append(out, format{ID: f.ID, Label: label, Kind: f.Kind, Extensions: append([]string{}, f.Extensions...)})
	}
	return out, nil
}

func (s *Server) libraryGet(r *http.Request, id int64) (any, error) {
	return s.Library.LibraryFor(r.Context(), uid(r), id)
}

func (s *Server) libraryCreate(r *http.Request) (any, error) {
	var in library.LibraryInput
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return s.Library.CreateLibrary(r.Context(), in, uid(r))
}

func (s *Server) libraryUpdate(r *http.Request, id int64) (any, error) {
	var in library.LibraryInput
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return s.Library.UpdateLibrary(r.Context(), id, in)
}

func (s *Server) libraryDelete(r *http.Request, id int64) (any, error) {
	return nil, s.Library.DeleteLibrary(r.Context(), id)
}

func (s *Server) libraryScan(r *http.Request, id int64) (any, error) {
	var in struct {
		Full bool `json:"full"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return s.Library.Scan(r.Context(), id, in.Full, uid(r))
}

func (s *Server) fsDirs(r *http.Request) (any, error) {
	return s.Library.Dirs(r.Context(), r.URL.Query().Get("storage"), r.URL.Query().Get("path"))
}

// ---- books ----

func (s *Server) home(r *http.Request) (any, error) { return s.Library.Home(r.Context(), uid(r)) }

func (s *Server) search(r *http.Request) (any, error) {
	q := r.URL.Query()
	return s.Library.Search(r.Context(), uid(r), q.Get("q"), q.Get("library"), q.Get("kind"), qInt(r, "limit", 20))
}

func (s *Server) books(r *http.Request) (any, error) {
	q := r.URL.Query()
	return s.Library.Books(r.Context(), uid(r), library.BookQuery{
		Library: q.Get("library"), Kind: q.Get("kind"), Series: q.Get("series"), Person: q.Get("person"), Tag: q.Get("tag"), Genre: q.Get("genre"),
		Collection: q.Get("collection"), Status: q.Get("status"), Format: q.Get("format"), Sort: q.Get("sort"), Order: q.Get("order"),
		Offset: qInt(r, "offset", 0), Limit: qInt(r, "limit", 50),
	})
}

// works: a shelf by work (a series once, never its chapters) — docs/API.md "Works".
func (s *Server) works(r *http.Request) (any, error) {
	q := r.URL.Query()
	return s.Library.Works(r.Context(), uid(r), library.WorkQuery{
		Library: q.Get("library"), Kind: q.Get("kind"), Person: q.Get("person"), Tag: q.Get("tag"), Genre: q.Get("genre"),
		Collection: q.Get("collection"), Status: q.Get("status"), Format: q.Get("format"), Sort: q.Get("sort"), Order: q.Get("order"),
		Offset: qInt(r, "offset", 0), Limit: qInt(r, "limit", 50),
	})
}

func (s *Server) bookGet(r *http.Request, id int64) (any, error) {
	return s.Library.Book(r.Context(), uid(r), id)
}

func (s *Server) bookPatch(r *http.Request, id int64) (any, error) {
	if err := s.Library.RequireBook(r.Context(), uid(r), id); err != nil {
		return nil, err
	}
	var p library.BookPatch
	raw, err := decodeRaw(r, &p)
	if err != nil {
		return nil, err
	}
	return s.Library.UpdateBook(r.Context(), uid(r), id, p, raw)
}

// bookDelete (admin): trash or delete a store book; it leaves every user's library. Users remove a book from their
// own library with DELETE /api/me/library/books/{id}.
func (s *Server) bookDelete(r *http.Request, id int64) (any, error) {
	return nil, s.Library.DeleteBook(r.Context(), id, r.URL.Query().Get("files") == "true")
}

func (s *Server) bookCoverPut(r *http.Request, id int64) (any, error) {
	source := r.URL.Query().Get("source")
	if source == "" {
		source = "upload"
	}
	if source != "upload" && source != "client" {
		return nil, model.Errorf(model.CodeBadRequest, "source 只能是 upload 或 client")
	}
	if err := s.Library.RequireBook(r.Context(), uid(r), id); err != nil {
		return nil, err
	}
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	// a chosen cover edits the shared store (admins); the reader's rendered first page only fills a missing one
	if (source == "upload" || ct == "application/json") && principal(r).User.Role != "admin" {
		return nil, model.Errorf(model.CodeForbidden, "需要管理员权限")
	}
	if ct == "application/json" {
		var in struct {
			URL string `json:"url"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return s.Library.SetCoverURL(r.Context(), id, in.URL)
	}
	r.Body = http.MaxBytesReader(nil, r.Body, 20<<20)
	f, _, err := r.FormFile("file")
	if err != nil {
		return nil, model.Errorf(model.CodeBadRequest, "需要上传图片（字段 file）")
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, model.Errorf(model.CodeTooLarge, "封面图片太大（最多 16 MB）")
	}
	return s.Library.SetCover(r.Context(), id, data, source)
}

func (s *Server) bookCoverDelete(r *http.Request, id int64) (any, error) {
	if err := s.Library.RequireBook(r.Context(), uid(r), id); err != nil {
		return nil, err
	}
	return nil, s.Library.ResetCover(r.Context(), id)
}

func (s *Server) coverGet(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "coverId")
	if err != nil {
		writeError(w, r, err)
		return
	}
	if !isAdmin(r) { // admins see every cover (the trash, the admin console)
		if err := s.Library.RequireCover(r.Context(), uid(r), id); err != nil {
			writeError(w, r, err)
			return
		}
	}
	p, mt, err := s.Library.Covers().File(r.Context(), id, qInt(r, "w", 0))
	if err != nil {
		writeError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", mt)
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeFile(w, r, p)
}

func (s *Server) metadataSearch(r *http.Request, id int64) (any, error) {
	var in struct {
		Query     string   `json:"query"`
		Providers []string `json:"providers"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if err := s.Library.RequireBook(r.Context(), uid(r), id); err != nil {
		return nil, err
	}
	res, err := s.Library.MetadataSearch(r.Context(), id, in.Query, in.Providers)
	if err != nil {
		return nil, err
	}
	return map[string]any{"results": res}, nil
}

func (s *Server) metadataApply(r *http.Request, id int64) (any, error) {
	var in struct {
		Provider    string   `json:"provider"`
		CandidateID string   `json:"candidateId"`
		Fields      []string `json:"fields"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if err := s.Library.RequireBook(r.Context(), uid(r), id); err != nil {
		return nil, err
	}
	return s.Library.MetadataApply(r.Context(), uid(r), id, in.Provider, in.CandidateID, in.Fields)
}

func (s *Server) bookRefresh(r *http.Request, id int64) (any, error) {
	if err := s.Library.RequireBook(r.Context(), uid(r), id); err != nil {
		return nil, err
	}
	return s.Library.Refresh(r.Context(), uid(r), id)
}

// ---- series, persons, tags ----

func (s *Server) seriesList(r *http.Request) (any, error) {
	q := r.URL.Query()
	return s.Library.SeriesList(r.Context(), uid(r), library.SeriesQuery{Library: q.Get("library"), Kind: q.Get("kind"), Person: q.Get("person"),
		Tag: q.Get("tag"), Genre: q.Get("genre"), Sort: q.Get("sort"), Order: q.Get("order"), Offset: qInt(r, "offset", 0), Limit: qInt(r, "limit", 50)})
}

func (s *Server) seriesGet(r *http.Request, id int64) (any, error) {
	return s.Library.Series(r.Context(), uid(r), id)
}

func (s *Server) seriesRelationPut(r *http.Request, id int64) (any, error) {
	var in struct {
		RelatedID int64  `json:"relatedId"`
		Kind      string `json:"kind"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	for _, sid := range []int64{id, in.RelatedID} {
		if err := s.Library.RequireSeries(r.Context(), uid(r), sid); err != nil {
			return nil, err
		}
	}
	return s.Library.SetSeriesRelation(r.Context(), uid(r), id, in.RelatedID, in.Kind)
}

func (s *Server) seriesRelationDelete(r *http.Request, id int64) (any, error) {
	related, err := idParam(r, "relatedId")
	if err != nil {
		return nil, err
	}
	if err := s.Library.RequireSeries(r.Context(), uid(r), id); err != nil {
		return nil, err
	}
	return s.Library.DeleteSeriesRelation(r.Context(), uid(r), id, related)
}

func (s *Server) seriesPatch(r *http.Request, id int64) (any, error) {
	if err := s.Library.RequireSeries(r.Context(), uid(r), id); err != nil {
		return nil, err
	}
	var p library.SeriesPatch
	raw, err := decodeRaw(r, &p)
	if err != nil {
		return nil, err
	}
	return s.Library.UpdateSeries(r.Context(), uid(r), id, p, raw)
}

func (s *Server) seriesCheck(r *http.Request, id int64) (any, error) {
	if err := s.Library.RequireSeries(r.Context(), uid(r), id); err != nil {
		return nil, err
	}
	return s.Library.CheckUpdates(r.Context(), uid(r), id)
}

func (s *Server) persons(r *http.Request) (any, error) {
	q := r.URL.Query()
	return s.Library.Persons(r.Context(), uid(r), q.Get("role"), q.Get("q"), qInt(r, "offset", 0), qInt(r, "limit", 50))
}

// personGet: the library's view of a person plus the Wikidata / Wikipedia profile (looked up on the first visit).
func (s *Server) personGet(r *http.Request, id int64) (any, error) {
	return s.Library.PersonProfile(r.Context(), uid(r), id)
}

func (s *Server) personPhoto(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, r, model.Errorf(model.CodeBadRequest, "无效的编号"))
		return
	}
	if err := s.Library.RequirePerson(r.Context(), uid(r), id); err != nil {
		writeError(w, r, err)
		return
	}
	p := s.Library.PersonPhotoPath(r.Context(), id)
	if p == "" {
		writeError(w, r, model.Errorf(model.CodeNotFound, "没有照片"))
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeFile(w, r, p)
}

func (s *Server) tags(r *http.Request) (any, error) { return s.Library.Tags(r.Context(), uid(r)) }

func (s *Server) genres(r *http.Request) (any, error) {
	return s.Library.Genres(r.Context(), uid(r), r.URL.Query().Get("kind"))
}

// ---- collections, trash ----

func (s *Server) collections(r *http.Request) (any, error) {
	return s.Library.Collections(r.Context(), uid(r))
}

func (s *Server) collectionCreate(r *http.Request) (any, error) {
	var in library.CollectionInput
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return s.Library.CreateCollection(r.Context(), uid(r), in)
}

func (s *Server) collectionUpdate(r *http.Request, id int64) (any, error) {
	var in library.CollectionInput
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return s.Library.UpdateCollection(r.Context(), uid(r), id, in)
}

func (s *Server) collectionDelete(r *http.Request, id int64) (any, error) {
	return nil, s.Library.DeleteCollection(r.Context(), uid(r), id)
}

type bookIDs struct {
	BookIDs []int64 `json:"bookIds"`
}

func (s *Server) collectionAdd(r *http.Request, id int64) (any, error) {
	var in bookIDs
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return nil, s.Library.AddToCollection(r.Context(), uid(r), id, in.BookIDs)
}

func (s *Server) collectionRemove(r *http.Request, id int64) (any, error) {
	var in bookIDs
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return nil, s.Library.RemoveFromCollection(r.Context(), uid(r), id, in.BookIDs)
}

func (s *Server) collectionOrder(r *http.Request, id int64) (any, error) {
	var in bookIDs
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return nil, s.Library.OrderCollection(r.Context(), uid(r), id, in.BookIDs)
}

func (s *Server) trash(r *http.Request) (any, error) {
	return s.Library.Trash(r.Context(), uid(r), qInt(r, "offset", 0), qInt(r, "limit", 50))
}

func (s *Server) trashRestore(r *http.Request, id int64) (any, error) {
	return s.Library.Restore(r.Context(), uid(r), id)
}

func (s *Server) trashPurge(r *http.Request) (any, error) {
	var in bookIDs
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return nil, s.Library.PurgeTrash(r.Context(), in.BookIDs)
}

// ---- files and pages ----

func (s *Server) fileContent(download bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := idParam(r, "fileId")
		if err != nil {
			writeError(w, r, err)
			return
		}
		if err := s.Library.RequireFile(r.Context(), uid(r), id); err != nil {
			writeError(w, r, err)
			return
		}
		f, p, mt, err := s.Library.ContentPath(r.Context(), id)
		if err != nil {
			writeError(w, r, err)
			return
		}
		serveFile(w, r, f, p, mt, download)
	}
}

func (s *Server) fileLink(r *http.Request, id int64) (any, error) {
	if err := s.Library.RequireFile(r.Context(), uid(r), id); err != nil {
		return nil, err
	}
	return s.Library.Link(r.Context(), id)
}

func (s *Server) filePages(r *http.Request, id int64) (any, error) {
	if err := s.Library.RequireFile(r.Context(), uid(r), id); err != nil {
		return nil, err
	}
	return s.Library.Pages(r.Context(), id)
}

func (s *Server) filePage(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "fileId")
	if err != nil {
		writeError(w, r, err)
		return
	}
	idx, err := strconv.Atoi(chi.URLParam(r, "index"))
	if err != nil {
		writeError(w, r, model.Errorf(model.CodeBadRequest, "页码无效"))
		return
	}
	if err := s.Library.RequireFile(r.Context(), uid(r), id); err != nil {
		writeError(w, r, err)
		return
	}
	data, mt, err := s.Library.Page(r.Context(), id, idx, qInt(r, "w", 0))
	if err != nil {
		writeError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", mt)
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Write(data)
}
