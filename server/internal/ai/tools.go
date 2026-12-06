package ai

// The assistant's tools. Each one calls this server's own /api routes in-process as the asking user (Service.API
// with the turn's principal in the context), so validation, per-user progress and admin checks are the routes' own;
// outputs are slimmed before the model sees them. Tiers:
//   read   — library search and lists, book / series / person detail, reading state and history, annotations,
//            genres / tags / collections, taste summary, online sources (search any enabled source, item detail),
//            tasks, memory search, past chats.
//   write  — download a source item (by the short ref a search gave it; the model never handles raw links),
//            add books to a collection, memory save / forget. Each is a normal user action.
//   never  — nothing deletes books, cancels tasks, changes settings, sources or users: only the routes below.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/genguzzz/agentd/clients/go/mcp"

	"bookhub/internal/auth"
)

// sourceRef is an online-source item a search named in this chat ("s3"); download takes the ref.
type sourceRef struct {
	SourceID   string   `json:"sourceId"`
	SourceName string   `json:"sourceName"`
	ItemID     string   `json:"itemId"`
	Title      string   `json:"title"`
	Kind       string   `json:"kind"`
	Variants   []string `json:"variants,omitempty"` // ids, in the order source_item numbered them (1-based)
	Chapters   []string `json:"chapters,omitempty"`
}

// chatState is what a chat's tools share across turns (stored on ai_chat): source refs and registered cards.
type chatState struct {
	mu    sync.Mutex
	Refs  map[string]*sourceRef
	Cards cardStore
}

func (c *chatState) card(ref string, built *Card) string {
	if built == nil || ref == "" {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.Cards.put(ref, *built)
}

// turnTools is one turn's tool context.
type turnTools struct {
	svc    *Service
	p      *auth.Principal
	chatID int64
	state  *chatState
	saved  func(text string, replaces int64) // a memory was written (the clients show it)
}

type toolError struct{ msg string }

func (e *toolError) Error() string { return e.msg }

// onlyCancel keeps a context's deadline and cancellation but none of its values: a tool runs inside the MCP
// request, whose context carries the router's own state (chi's route context), which must not leak into the
// in-process API request.
type onlyCancel struct{ context.Context }

func (onlyCancel) Value(any) any { return nil }

// do calls one of our /api routes as the turn's user.
func (t *turnTools) do(ctx context.Context, method, path string, body any, out any) error {
	ctx = onlyCancel{ctx}
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(auth.WithPrincipal(ctx, t.p), method, path, rd)
	if err != nil {
		return err
	}
	req.RemoteAddr = "127.0.0.1:0"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	t.svc.API.ServeHTTP(w, req)
	if w.Code >= 400 {
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		json.Unmarshal(w.Body.Bytes(), &e)
		if e.Error.Message == "" {
			e.Error.Message = fmt.Sprintf("HTTP %d", w.Code)
		}
		return &toolError{e.Error.Message}
	}
	if out != nil && w.Body.Len() > 0 {
		return json.Unmarshal(w.Body.Bytes(), out)
	}
	return nil
}

func (t *turnTools) get(ctx context.Context, path string, out any) error {
	return t.do(ctx, http.MethodGet, path, nil, out)
}

func qs(kv ...any) string {
	v := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		s := fmt.Sprint(kv[i+1])
		if kv[i+1] == nil || s == "" || s == "0" {
			continue
		}
		v.Set(kv[i].(string), s)
	}
	if len(v) == 0 {
		return ""
	}
	return "?" + v.Encode()
}

func cut(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// ---------- slim shapes the model sees ----------

func (t *turnTools) book(b raw) raw {
	ref, c := buildBook(b)
	out := raw{"card": t.state.card(ref, c), "id": b["id"], "title": b["title"], "kind": b["kind"]}
	if a := authorNames(b["authors"]); a != "" {
		out["authors"] = a
	}
	if s, ok := b["series"].(map[string]any); ok {
		out["series"] = raw{"id": s["id"], "name": s["name"], "index": s["index"]}
	}
	if u := str(b["unit"]); u != "" && u != "book" {
		out["unit"] = u
	}
	if p, ok := b["progress"].(map[string]any); ok {
		if p["finished"] == true {
			out["reading"] = "finished"
		} else {
			pct, _ := p["percentage"].(float64)
			out["reading"] = fmt.Sprintf("%d%%", int(pct*100+0.5))
		}
		out["lastRead"] = localDate(str(p["updatedAt"]))
	}
	if a := str(b["addedAt"]); a != "" {
		out["added"] = localDate(a)
	}
	return out
}

func (t *turnTools) series(s raw) raw {
	ref, c := buildSeries(s)
	out := raw{"card": t.state.card(ref, c), "id": s["id"], "name": s["name"], "kind": s["kind"], "books": s["bookCount"], "unread": s["unreadCount"], "status": s["status"]}
	if a := authorNames(s["authors"]); a != "" {
		out["authors"] = a
	}
	return out
}

func (t *turnTools) person(p raw) raw {
	ref, c := buildPerson(p)
	return raw{"card": t.state.card(ref, c), "id": p["id"], "name": p["name"], "books": p["bookCount"]}
}

func (t *turnTools) task(x raw) raw {
	ref, c := buildTask(x)
	out := raw{"card": t.state.card(ref, c), "id": x["id"], "title": x["title"], "status": x["status"], "kind": x["kind"]}
	if m := str(x["message"]); m != "" {
		out["message"] = m
	}
	if e, ok := x["error"].(map[string]any); ok {
		out["error"] = e["message"]
	}
	if r, ok := x["result"].(map[string]any); ok {
		out["bookIds"] = r["bookIds"]
	}
	return out
}

func list(v any) []raw {
	arr, _ := v.([]any)
	out := make([]raw, 0, len(arr))
	for _, x := range arr {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func (t *turnTools) books(v any) []raw {
	out := []raw{}
	for _, b := range list(v) {
		out = append(out, t.book(b))
	}
	return out
}

// localDate: an RFC 3339 time as the owner's local date (same clock as the turn context's "Now").
func localDate(s string) string {
	tm, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return s
	}
	return tm.In(zone()).Format("2006-01-02")
}

// ---------- arguments ----------

type args map[string]any

func (a args) s(k string) string { return strings.TrimSpace(str(a[k])) }
func (a args) n(k string) int64  { return num(a[k]) }
func (a args) ints(k string) []int64 {
	var out []int64
	for _, x := range anyList(a[k]) {
		if n := num(x); n > 0 {
			out = append(out, n)
		}
	}
	return out
}
func anyList(v any) []any { l, _ := v.([]any); return l }

// ---------- the registry ----------

type tool struct {
	name   string
	desc   string
	props  map[string]any // JSON Schema properties
	req    []string
	label  func(a args) string
	run    func(ctx context.Context, t *turnTools, a args) (any, error)
}

func prop(typ, desc string) map[string]any { return map[string]any{"type": typ, "description": desc} }
func enum(desc string, vals ...string) map[string]any {
	return map[string]any{"type": "string", "description": desc, "enum": vals}
}
func intList(desc string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": desc}
}

var tools []tool

func init() {
	kind := enum("ebook = 电子书, comic = 漫画", "ebook", "comic")
	tools = []tool{
		{name: "library_search", desc: "在书库里搜书、系列和作者（标题、副标题、系列、作者、标签、出版社、ISBN、拼音都能搜）。找某本书/某个作者是否在库里时用。",
			props: map[string]any{"query": prop("string", "关键词"), "kind": kind}, req: []string{"query"},
			label: func(a args) string { return "在书库找「" + a.s("query") + "」" },
			run: func(ctx context.Context, t *turnTools, a args) (any, error) {
				var r raw
				if err := t.get(ctx, "/api/search"+qs("q", a.s("query"), "kind", a.s("kind"), "limit", 15), &r); err != nil {
					return nil, err
				}
				var persons []raw
				for _, p := range list(r["persons"]) {
					persons = append(persons, t.person(p))
				}
				var series []raw
				for _, s := range list(r["series"]) {
					series = append(series, t.series(s))
				}
				return raw{"books": t.books(r["books"]), "series": series, "persons": persons}, nil
			}},
		{name: "list_books", desc: "按条件列出书库里的书：分类(genre)、标签、作者 id、系列 id、书单 id、我的阅读状态(unread 没读/reading 在读/finished 读完)、格式，排序 added 最近入库/title/updated/recent 最近读过。最近加了什么、某分类有哪些、我没读过的有哪些，都用它。",
			props: map[string]any{"kind": kind, "genre": prop("string", "分类名，来自 genres_tags"), "tag": prop("string", "标签"),
				"person": prop("integer", "作者 id"), "series": prop("integer", "系列 id"), "collection": prop("integer", "书单 id"),
				"status": enum("我的阅读状态", "unread", "reading", "finished"), "sort": enum("排序", "added", "title", "updated", "recent"),
				"limit": prop("integer", "默认 30，最多 100"), "offset": prop("integer", "翻页")},
			label: func(a args) string {
				switch {
				case a.s("status") == "finished":
					return "看读完的书"
				case a.s("status") == "reading":
					return "看在读的书"
				case a.s("sort") == "added" && a.s("genre") == "":
					return "看最近入库的书"
				case a.s("genre") != "":
					return "列出「" + a.s("genre") + "」类的书"
				}
				return "列出书库的书"
			},
			run: func(ctx context.Context, t *turnTools, a args) (any, error) {
				lim := a.n("limit")
				if lim <= 0 {
					lim = 30
				}
				if lim > 100 {
					lim = 100
				}
				var r raw
				if err := t.get(ctx, "/api/books"+qs("kind", a.s("kind"), "genre", a.s("genre"), "tag", a.s("tag"), "person", a.n("person"), "series", a.n("series"),
					"collection", a.n("collection"), "status", a.s("status"), "sort", a.s("sort"), "limit", lim, "offset", a.n("offset")), &r); err != nil {
					return nil, err
				}
				return raw{"total": r["total"], "offset": r["offset"], "books": t.books(r["items"])}, nil
			}},
		{name: "book_detail", desc: "一本书的详情：简介、作者与译者、系列、分类标签、评分、出版信息、格式、我的阅读进度。",
			props: map[string]any{"id": prop("integer", "书 id")}, req: []string{"id"},
			label: func(a args) string { return "看这本书的详情" },
			run: func(ctx context.Context, t *turnTools, a args) (any, error) {
				var b raw
				if err := t.get(ctx, fmt.Sprintf("/api/books/%d", a.n("id")), &b); err != nil {
					return nil, err
				}
				out := t.book(b)
				for _, k := range []string{"subtitle", "publisher", "publishedDate", "language", "isbn", "pageCount", "genres", "tags", "rating", "ratingSource", "formats"} {
					if v := b[k]; v != nil && str(v) != "" {
						out[k] = v
					}
				}
				out["description"] = cut(str(b["description"]), 600)
				var people []string
				for _, p := range list(b["people"]) {
					if str(p["role"]) != "author" {
						people = append(people, fmt.Sprintf("%s(%s, id %s)", str(p["name"]), str(p["role"]), str(p["id"])))
					}
				}
				if len(people) > 0 {
					out["otherPeople"] = people
				}
				var authors []raw
				for _, p := range list(b["authors"]) {
					authors = append(authors, raw{"id": p["id"], "name": p["name"]})
				}
				out["authorIds"] = authors
				var cols []string
				for _, c := range list(b["collections"]) {
					cols = append(cols, str(c["name"]))
				}
				if len(cols) > 0 {
					out["collections"] = cols
				}
				return out, nil
			}},
		{name: "series_detail", desc: "一个系列（漫画或丛书）的详情：简介、状态、作者、各卷/话及我读到哪、相关系列（续作/前作/外传）。",
			props: map[string]any{"id": prop("integer", "系列 id")}, req: []string{"id"},
			label: func(a args) string { return "看这个系列" },
			run: func(ctx context.Context, t *turnTools, a args) (any, error) {
				var s raw
				if err := t.get(ctx, fmt.Sprintf("/api/series/%d", a.n("id")), &s); err != nil {
					return nil, err
				}
				out := t.series(s)
				out["description"] = cut(str(s["description"]), 500)
				out["tags"] = s["tags"]
				bs := list(s["books"])
				slim := []raw{}
				for i, b := range bs {
					if len(bs) > 60 && i >= 20 && i < len(bs)-30 {
						continue
					}
					x := raw{"id": b["id"], "title": b["title"], "unit": b["unit"]}
					if p, ok := b["progress"].(map[string]any); ok {
						if p["finished"] == true {
							x["reading"] = "finished"
						} else {
							pct, _ := p["percentage"].(float64)
							x["reading"] = fmt.Sprintf("%d%%", int(pct*100+0.5))
						}
					}
					slim = append(slim, x)
				}
				out["books"] = slim
				if len(bs) > 60 {
					out["note"] = fmt.Sprintf("共 %d 本，只列了前 20 和最后 30", len(bs))
				}
				var rel []raw
				for _, r := range list(s["relations"]) {
					if rs, ok := r["series"].(map[string]any); ok {
						x := t.series(rs)
						x["relation"] = r["kind"]
						rel = append(rel, x)
					}
				}
				if len(rel) > 0 {
					out["relations"] = rel
				}
				return out, nil
			}},
		{name: "person_detail", desc: "作者/译者资料：简介、生卒、代表作（首次查询会联网查维基数据，可能要十几秒），以及书库里他/她的书。",
			props: map[string]any{"id": prop("integer", "人物 id")}, req: []string{"id"},
			label: func(a args) string { return "看作者资料" },
			run: func(ctx context.Context, t *turnTools, a args) (any, error) {
				var p raw
				if err := t.get(ctx, fmt.Sprintf("/api/persons/%d", a.n("id")), &p); err != nil {
					return nil, err
				}
				out := t.person(p)
				for _, k := range []string{"originalName", "roles", "born", "died"} {
					if v := p[k]; v != nil && str(v) != "" {
						out[k] = v
					}
				}
				out["bio"] = cut(str(p["bio"])+" "+str(p["description"]), 600)
				var works []string
				for i, w := range list(p["works"]) {
					if i >= 20 {
						break
					}
					works = append(works, strings.TrimSpace(str(w["title"])+" "+str(w["year"])))
				}
				out["knownWorks"] = works
				var r raw
				if err := t.get(ctx, "/api/books"+qs("person", a.n("id"), "limit", 30, "sort", "title"), &r); err == nil {
					out["inLibrary"] = t.books(r["items"])
				}
				return out, nil
			}},
		{name: "reading_overview", desc: "我的阅读状况：在读（继续阅读，按最近读的顺序）、最近读完的书、最近入库，以及各书库的数量。问『我在读什么』『最近读了啥』『继续阅读』时用。",
			props: map[string]any{},
			label: func(a args) string { return "看阅读记录" },
			run: func(ctx context.Context, t *turnTools, a args) (any, error) {
				var home raw
				if err := t.get(ctx, "/api/home", &home); err != nil {
					return nil, err
				}
				var fin raw
				t.get(ctx, "/api/books"+qs("status", "finished", "sort", "recent", "limit", 20), &fin)
				var recent []raw
				for i, it := range list(home["recent"]) {
					if i >= 12 {
						break
					}
					if b, ok := it["book"].(map[string]any); ok {
						recent = append(recent, t.book(b))
					} else if s, ok := it["series"].(map[string]any); ok {
						x := t.series(s)
						x["new"] = it["newCount"]
						recent = append(recent, x)
					}
				}
				var libs []raw
				for _, l := range list(home["libraries"]) {
					libs = append(libs, raw{"id": l["id"], "name": l["name"], "kind": l["kind"], "books": l["bookCount"], "series": l["seriesCount"]})
				}
				return raw{"continueReading": t.books(home["continueReading"]), "recentlyFinished": t.books(fin["items"]), "recentlyAdded": recent, "libraries": libs}, nil
			}},
		{name: "taste_summary", desc: "推荐用的口味摘要：我读完和在读的书里最多的分类、作者、标签，读完的书（含评分）。推荐书之前先看它，再结合记忆里的口味。",
			props: map[string]any{"kind": kind},
			label: func(a args) string { return "分析阅读口味" },
			run: func(ctx context.Context, t *turnTools, a args) (any, error) {
				var fin, reading raw
				if err := t.get(ctx, "/api/books"+qs("status", "finished", "sort", "recent", "kind", a.s("kind"), "limit", 40), &fin); err != nil {
					return nil, err
				}
				t.get(ctx, "/api/books"+qs("status", "reading", "sort", "recent", "kind", a.s("kind"), "limit", 15), &reading)
				genres, authors, tags := map[string]int{}, map[string]int{}, map[string]int{}
				var finished []raw
				all := append(list(fin["items"]), list(reading["items"])...)
				for i, b := range all {
					var d raw
					if t.get(ctx, fmt.Sprintf("/api/books/%d", num(b["id"])), &d) != nil {
						continue
					}
					for _, g := range anyList(d["genres"]) {
						genres[str(g)]++
					}
					for _, x := range anyList(d["tags"]) {
						tags[str(x)]++
					}
					for _, p := range list(d["authors"]) {
						authors[str(p["name"])]++
					}
					if i < len(list(fin["items"])) && len(finished) < 25 {
						x := raw{"id": d["id"], "title": d["title"], "authors": authorNames(d["authors"]), "genres": d["genres"]}
						if d["rating"] != nil {
							x["rating"] = d["rating"]
						}
						finished = append(finished, x)
					}
				}
				return raw{"finishedCount": fin["total"], "readingCount": reading["total"], "topGenres": top(genres, 10), "topAuthors": top(authors, 10),
					"topTags": top(tags, 15), "finished": finished}, nil
			}},
		{name: "annotations", desc: "我的划线、笔记和书签：给 bookId 看一本书的（按位置），不给就看最近的全部笔记（带书名）。总结读书笔记、找我划过的句子时用。",
			props: map[string]any{"bookId": prop("integer", "书 id，可选"), "limit": prop("integer", "默认 50")},
			label: func(a args) string {
				if a.n("bookId") > 0 {
					return "读这本书的笔记划线"
				}
				return "读最近的笔记"
			},
			run: func(ctx context.Context, t *turnTools, a args) (any, error) {
				lim := int(a.n("limit"))
				if lim <= 0 || lim > 200 {
					lim = 50
				}
				var items []raw
				if id := a.n("bookId"); id > 0 {
					var arr []any
					if err := t.get(ctx, fmt.Sprintf("/api/books/%d/annotations", id), &arr); err != nil {
						return nil, err
					}
					items = list(arr)
				} else {
					var r raw
					if err := t.get(ctx, "/api/annotations"+qs("limit", lim), &r); err != nil {
						return nil, err
					}
					items = list(r["items"])
				}
				out := []raw{}
				for i, x := range items {
					if i >= lim {
						break
					}
					y := raw{"kind": x["kind"], "text": cut(str(x["text"]), 300), "created": localDate(str(x["createdAt"]))}
					if n := str(x["note"]); n != "" {
						y["note"] = cut(n, 500)
					}
					if c := str(x["chapter"]); c != "" {
						y["chapter"] = c
					}
					if b := str(x["bookTitle"]); b != "" {
						y["book"] = b
						y["bookId"] = x["bookId"]
					}
					out = append(out, y)
				}
				return raw{"count": len(items), "annotations": out}, nil
			}},
		{name: "genres_tags", desc: "书库的分类（带书数）、常用标签和书单（id、名称、书数）。",
			props: map[string]any{"kind": kind},
			label: func(a args) string { return "看分类、标签和书单" },
			run: func(ctx context.Context, t *turnTools, a args) (any, error) {
				var genres, tags, cols []any
				t.get(ctx, "/api/genres"+qs("kind", a.s("kind")), &genres)
				t.get(ctx, "/api/tags", &tags)
				if len(tags) > 60 {
					tags = tags[:60]
				}
				if err := t.get(ctx, "/api/collections", &cols); err != nil {
					return nil, err
				}
				var cs []raw
				for _, c := range list(cols) {
					cs = append(cs, raw{"id": c["id"], "name": c["name"], "kind": c["kind"], "books": c["bookCount"]})
				}
				return raw{"genres": genres, "tags": tags, "collections": cs}, nil
			}},
		{name: "collection_add", desc: "把书加入书单（主人要求时才用）。collection 给书单 id 或名称；名称不存在时 create=true 新建一个手动书单。",
			props: map[string]any{"collection": prop("string", "书单 id 或名称"), "bookIds": intList("书 id"), "create": prop("boolean", "书单不存在时新建")},
			req:   []string{"collection", "bookIds"},
			label: func(a args) string { return "加入书单「" + a.s("collection") + "」" },
			run: func(ctx context.Context, t *turnTools, a args) (any, error) {
				ids := a.ints("bookIds")
				if len(ids) == 0 {
					return nil, &toolError{"bookIds 是空的"}
				}
				var cols []any
				if err := t.get(ctx, "/api/collections", &cols); err != nil {
					return nil, err
				}
				name := a.s("collection")
				var target raw
				for _, c := range list(cols) {
					if str(c["id"]) == name || str(c["name"]) == name {
						target = c
						break
					}
				}
				created := false
				if target == nil {
					if a["create"] != true {
						return nil, &toolError{"没有书单「" + name + "」；要新建就带 create=true"}
					}
					if err := t.do(ctx, http.MethodPost, "/api/collections", raw{"name": name, "kind": "manual"}, &target); err != nil {
						return nil, err
					}
					created = true
				}
				if str(target["kind"]) == "smart" {
					return nil, &toolError{"「" + str(target["name"]) + "」是智能书单，不能手动加书"}
				}
				if err := t.do(ctx, http.MethodPost, fmt.Sprintf("/api/collections/%d/items", num(target["id"])), raw{"bookIds": ids}, nil); err != nil {
					return nil, err
				}
				return raw{"collection": target["name"], "id": target["id"], "created": created, "added": len(ids)}, nil
			}},
		{name: "source_list", desc: "在线来源列表：每个来源的 id、名称、类型（ebook/comic）、能否搜索和下载、状态（需要验证/登录/配置时说明原因）。",
			props: map[string]any{},
			label: func(a args) string { return "看在线来源" },
			run: func(ctx context.Context, t *turnTools, a args) (any, error) {
				var srcs []any
				if err := t.get(ctx, "/api/sources", &srcs); err != nil {
					return nil, err
				}
				out := []raw{}
				for _, s := range list(srcs) {
					st, _ := s["status"].(map[string]any)
					caps, _ := s["caps"].(map[string]any)
					out = append(out, raw{"id": s["id"], "name": s["name"], "kind": s["kind"], "enabled": s["enabled"], "search": caps["search"],
						"download": caps["download"], "state": st["state"], "message": st["message"]})
				}
				return out, nil
			}},
		{name: "source_search", desc: "在线搜书/漫画：同时搜所有可用的在线来源（或 sources 指定的几个），每个来源给出前几条结果和各自的错误。每条结果有 ref（如 s3）和 card；看版本用 source_item，下载用 download，都只用 ref。inLibrary 表示书库里已有，inStore 表示服务器上已有（下载即加入书库，不重新下载）。",
			props: map[string]any{"query": prop("string", "书名或作者；中文书用中文，外文书用原文"), "kind": kind,
				"sources": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "来源 id（source_list），不给 = 全部可用的"},
				"limit":   prop("integer", "每个来源几条，默认 6")},
			req:   []string{"query"},
			label: func(a args) string { return "在线搜「" + a.s("query") + "」" },
			run:   runSourceSearch},
		{name: "source_item", desc: "一个在线结果的详情（ref 来自 source_search）：简介、可下载的版本（电子书：格式/大小/语言，编号 n）或章节（漫画：编号 n，已下载的标出）。",
			props: map[string]any{"ref": prop("string", "如 s3")}, req: []string{"ref"},
			label: func(a args) string { return "看在线条目详情" },
			run:   runSourceItem},
		{name: "download", desc: "下载一个在线结果并自动入库（主人要求或明确同意时才用）。ref 来自 source_search；电子书给 variant（source_item 里的编号 n，不给时只有一个版本才行，多个版本时优先 EPUB、中文、大小合理的）；漫画给 chapters（编号列表）或 latest（最新几话）或 all=true。",
			props: map[string]any{"ref": prop("string", "如 s3"), "variant": prop("integer", "电子书版本编号 n"), "chapters": intList("漫画章节编号 n"),
				"latest": prop("integer", "漫画：最新几话"), "all": prop("boolean", "漫画：全部章节"), "libraryId": prop("integer", "目标书库，默认同类第一个")},
			req:   []string{"ref"},
			label: func(a args) string { return "提交下载" },
			run:   runDownload},
		{name: "tasks", desc: "下载/入库等任务的状态（active = 进行中，recent = 最近 7 天）。",
			props: map[string]any{"state": enum("默认 recent", "active", "recent")},
			label: func(a args) string { return "看任务进度" },
			run: func(ctx context.Context, t *turnTools, a args) (any, error) {
				st := a.s("state")
				if st == "" {
					st = "recent"
				}
				var arr []any
				if err := t.get(ctx, "/api/tasks"+qs("state", st), &arr); err != nil {
					return nil, err
				}
				out := []raw{}
				for i, x := range list(arr) {
					if i >= 20 {
						break
					}
					out = append(out, t.task(x))
				}
				return out, nil
			}},
		{name: "list_chats", desc: "主人和你以前的对话：按关键词（书名、话题，空格分开任一命中）搜标题和问答，返回对话 id、标题、时间、命中片段（当前对话标 current）；没命中时给最近的对话。主人说『上次』『之前问过』『你推荐过的』时先用它，再用 read_chat。",
			props: map[string]any{"query": prop("string", "关键词"), "limit": prop("integer", "默认 10")},
			label: func(a args) string {
				if a.s("query") != "" {
					return "翻以前的对话「" + a.s("query") + "」"
				}
				return "翻以前的对话"
			},
			run: func(ctx context.Context, t *turnTools, a args) (any, error) {
				lim := int(a.n("limit"))
				if lim <= 0 || lim > 30 {
					lim = 10
				}
				return t.svc.chats.search(ctx, t.p.User.ID, a.s("query"), lim, t.chatID)
			}},
		{name: "read_chat", desc: "读一次以前对话的问答原文（id 来自 list_chats；当前对话已在上下文里，不用读）。",
			props: map[string]any{"id": prop("integer", "对话 id")}, req: []string{"id"},
			label: func(a args) string { return "读以前的对话" },
			run: func(ctx context.Context, t *turnTools, a args) (any, error) {
				return t.svc.chats.readText(ctx, t.p.User.ID, a.n("id"), 6000)
			}},
		{name: "memory_save", desc: "写一条记忆（一句话，自包含，写清具体对象）。kind：profile = 核心画像，每次都带（稳定的口味和规则：喜欢/不喜欢的类型和作者、语言和格式偏好，最多 12 条，宁可合并）；fact = 关于主人的事实；reading = 在读/想读/读完的感受；event = 发生过的事（下载了什么、某次推荐和反馈）；plan = 约定和待办。tags 1-4 个检索词。相近的同类记忆会自动更新；要改某条给 replaces=id。",
			props: map[string]any{"text": prop("string", "4-300 字"), "kind": enum("类型", MemoryKinds...),
				"tags": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, "replaces": prop("integer", "要替换的记忆 id")},
			req: []string{"text", "kind"},
			label: func(a args) string {
				if a.s("kind") == "profile" {
					return "更新口味画像"
				}
				return "记一笔"
			},
			run: func(ctx context.Context, t *turnTools, a args) (any, error) {
				var tags []string
				for _, x := range anyList(a["tags"]) {
					tags = append(tags, str(x))
				}
				m, action, err := t.svc.mem.Save(ctx, t.p.User.ID, a.s("text"), a.s("kind"), tags, a.n("replaces"), "ai")
				if err != nil {
					return nil, err
				}
				var replaced int64
				if action == "updated" {
					replaced = m.ID
				}
				t.saved(m.Text, replaced)
				return raw{"id": m.ID, "action": action}, nil
			}},
		{name: "memory_search", desc: "搜记忆（关键词，可限定 kind）。上下文里只带了核心画像和与本问题最相关的几条；问到『我说过…』『我想读什么』或写入前查重时用。",
			props: map[string]any{"query": prop("string", "关键词"), "kind": enum("类型", MemoryKinds...), "limit": prop("integer", "默认 10")},
			req:   []string{"query"},
			label: func(a args) string { return "翻记忆「" + a.s("query") + "」" },
			run: func(ctx context.Context, t *turnTools, a args) (any, error) {
				lim := int(a.n("limit"))
				if lim <= 0 || lim > 30 {
					lim = 10
				}
				return t.svc.mem.Search(ctx, t.p.User.ID, a.s("query"), a.s("kind"), lim)
			}},
		{name: "memory_forget", desc: "删除一条记忆（id 来自 memory_search 或上下文）。只在主人要求忘掉、或记忆明显过时/错误时用。",
			props: map[string]any{"id": prop("integer", "记忆 id")}, req: []string{"id"},
			label: func(a args) string { return "删掉一条记忆" },
			run: func(ctx context.Context, t *turnTools, a args) (any, error) {
				ok, err := t.svc.mem.Forget(ctx, t.p.User.ID, a.n("id"))
				return raw{"ok": ok}, err
			}},
	}
}

func top(m map[string]int, n int) []string {
	type kv struct {
		k string
		v int
	}
	var arr []kv
	for k, v := range m {
		if k != "" {
			arr = append(arr, kv{k, v})
		}
	}
	sort.Slice(arr, func(i, j int) bool { return arr[i].v > arr[j].v || arr[i].v == arr[j].v && arr[i].k < arr[j].k })
	var out []string
	for i, x := range arr {
		if i >= n {
			break
		}
		out = append(out, fmt.Sprintf("%s(%d)", x.k, x.v))
	}
	return out
}

// ---------- online sources ----------

func (t *turnTools) refFor(it raw, sourceName string) string {
	t.state.mu.Lock()
	defer t.state.mu.Unlock()
	if t.state.Refs == nil {
		t.state.Refs = map[string]*sourceRef{}
	}
	sid, iid := str(it["sourceId"]), str(it["id"])
	for k, r := range t.state.Refs {
		if r.SourceID == sid && r.ItemID == iid {
			return k
		}
	}
	ref := fmt.Sprintf("s%d", len(t.state.Refs)+1)
	t.state.Refs[ref] = &sourceRef{SourceID: sid, SourceName: sourceName, ItemID: iid, Title: str(it["title"]), Kind: str(it["kind"])}
	return ref
}

func (t *turnTools) ref(name string) (*sourceRef, error) {
	t.state.mu.Lock()
	defer t.state.mu.Unlock()
	r := t.state.Refs[strings.TrimPrefix(strings.TrimSpace(name), "item:")]
	if r == nil {
		return nil, &toolError{"没有 " + name + "：ref 只来自本对话里 source_search 的结果"}
	}
	cp := *r
	return &cp, nil
}

func (t *turnTools) item(it raw, sourceName string) raw {
	ref := t.refFor(it, sourceName)
	it["sourceName"] = sourceName
	cref, c := buildItem(ref, it)
	out := raw{"ref": ref, "card": t.state.card(cref, c), "title": it["title"], "authors": authorNames(it["authors"])}
	for _, k := range []string{"year", "language", "publisher", "size", "latestChapter"} {
		if v := it[k]; v != nil && str(v) != "" {
			out[k] = v
		}
	}
	if f := anyList(it["formats"]); len(f) > 0 {
		out["formats"] = f
	}
	if il, ok := it["inLibrary"].(map[string]any); ok && il != nil {
		out["inLibrary"] = il
	}
	if st, ok := it["inStore"].(map[string]any); ok && st != nil {
		out["inStore"] = st
	}
	return out
}

const sourceTimeout = 30 * time.Second

func runSourceSearch(ctx context.Context, t *turnTools, a args) (any, error) {
	var srcs []any
	if err := t.get(ctx, "/api/sources", &srcs); err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, s := range anyList(a["sources"]) {
		want[str(s)] = true
	}
	lim := int(a.n("limit"))
	if lim <= 0 || lim > 20 {
		lim = 6
	}
	type res struct {
		id, name string
		out      raw
	}
	var picked []raw
	for _, s := range list(srcs) {
		caps, _ := s["caps"].(map[string]any)
		st, _ := s["status"].(map[string]any)
		state := str(st["state"])
		// the clients' searchableSources rule: enabled, can search, set up
		if s["enabled"] != true || caps["search"] != true || state == "needs_setup" || state == "disabled" {
			continue
		}
		if len(want) > 0 && !want[str(s["id"])] || len(want) == 0 && a.s("kind") != "" && str(s["kind"]) != a.s("kind") {
			continue
		}
		picked = append(picked, s)
	}
	if len(picked) == 0 {
		return nil, &toolError{"没有可用的在线来源（source_list 看各来源状态）"}
	}
	results := make([]res, len(picked))
	var wg sync.WaitGroup
	for i, s := range picked {
		wg.Add(1)
		go func(i int, s raw) {
			defer wg.Done()
			id, name := str(s["id"]), str(s["name"])
			c, cancel := context.WithTimeout(ctx, sourceTimeout)
			defer cancel()
			var page raw
			err := t.get(c, "/api/sources/"+url.PathEscape(id)+"/search"+qs("q", a.s("query")), &page)
			out := raw{"source": id, "name": name, "kind": s["kind"]}
			if err != nil {
				if c.Err() != nil {
					err = &toolError{"超时（30 秒）"}
				}
				out["error"] = err.Error()
			} else {
				items := list(page["items"])
				out["total"] = page["total"]
				var slim []raw
				for j, it := range items {
					if j >= lim {
						break
					}
					slim = append(slim, t.item(it, name))
				}
				out["items"] = slim
				if len(items) == 0 {
					out["items"] = []raw{}
				}
			}
			results[i] = res{id, name, out}
		}(i, s)
	}
	wg.Wait()
	out := make([]raw, len(results))
	for i, r := range results {
		out[i] = r.out
	}
	return out, nil
}

func (t *turnTools) detail(ctx context.Context, name string) (*sourceRef, raw, error) {
	r, err := t.ref(name)
	if err != nil {
		return nil, nil, err
	}
	var d raw
	c, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if err := t.get(c, "/api/sources/"+url.PathEscape(r.SourceID)+"/items/"+url.PathEscape(r.ItemID), &d); err != nil {
		return nil, nil, err
	}
	var vs, cs []string
	for _, v := range list(d["variants"]) {
		vs = append(vs, str(v["id"]))
	}
	for _, c := range list(d["chapters"]) {
		cs = append(cs, str(c["id"]))
	}
	t.state.mu.Lock()
	key := strings.TrimPrefix(strings.TrimSpace(name), "item:")
	if x := t.state.Refs[key]; x != nil {
		x.Variants, x.Chapters, x.Kind = vs, cs, str(d["kind"])
		r = func() *sourceRef { cp := *x; return &cp }()
	}
	t.state.mu.Unlock()
	return r, d, nil
}

func runSourceItem(ctx context.Context, t *turnTools, a args) (any, error) {
	r, d, err := t.detail(ctx, a.s("ref"))
	if err != nil {
		return nil, err
	}
	out := t.item(d, r.SourceName)
	out["description"] = cut(str(d["description"]), 600)
	if tags := anyList(d["tags"]); len(tags) > 0 {
		out["tags"] = tags
	}
	var vs []raw
	for i, v := range list(d["variants"]) {
		x := raw{"n": i + 1, "label": v["label"], "format": v["format"], "size": v["size"], "language": v["language"]}
		if n := str(v["note"]); n != "" {
			x["note"] = n
		}
		vs = append(vs, x)
	}
	if len(vs) > 0 {
		out["variants"] = vs
	}
	chs := list(d["chapters"])
	if len(chs) > 0 {
		var slim []raw
		start := 0
		if len(chs) > 80 {
			start = len(chs) - 60
			out["chaptersNote"] = fmt.Sprintf("共 %d 话，只列最新 60 话（编号仍按全部算）", len(chs))
		}
		downloaded := 0
		for i, c := range chs {
			if c["downloaded"] != nil {
				downloaded++
			}
			if i < start {
				continue
			}
			x := raw{"n": i + 1, "title": c["title"]}
			if v := c["volume"]; v != nil {
				x["volume"] = v
			}
			if c["downloaded"] != nil {
				x["downloaded"] = true
			}
			slim = append(slim, x)
		}
		out["chapters"] = slim
		out["chapterCount"] = len(chs)
		out["downloadedCount"] = downloaded
	}
	var extra []string
	for _, e := range list(d["extra"]) {
		extra = append(extra, str(e["label"])+": "+str(e["value"]))
	}
	if len(extra) > 0 {
		out["extra"] = extra
	}
	return out, nil
}

func runDownload(ctx context.Context, t *turnTools, a args) (any, error) {
	r, err := t.ref(a.s("ref"))
	if err != nil {
		return nil, err
	}
	if len(r.Variants) == 0 && len(r.Chapters) == 0 {
		if r, _, err = t.detail(ctx, a.s("ref")); err != nil {
			return nil, err
		}
	}
	body := raw{"sourceId": r.SourceID, "itemId": r.ItemID, "title": r.Title}
	if id := a.n("libraryId"); id > 0 {
		body["libraryId"] = id
	}
	if len(r.Chapters) > 0 && (r.Kind == "comic" || len(r.Variants) == 0) {
		var ids []string
		switch {
		case a["all"] == true:
			ids = r.Chapters
		case a.n("latest") > 0:
			n := int(a.n("latest"))
			if n > len(r.Chapters) {
				n = len(r.Chapters)
			}
			ids = r.Chapters[len(r.Chapters)-n:]
		default:
			for _, n := range a.ints("chapters") {
				if n < 1 || int(n) > len(r.Chapters) {
					return nil, &toolError{fmt.Sprintf("没有第 %d 个章节（共 %d 个）", n, len(r.Chapters))}
				}
				ids = append(ids, r.Chapters[n-1])
			}
		}
		if len(ids) == 0 {
			return nil, &toolError{"漫画要给 chapters、latest 或 all=true"}
		}
		body["chapterIds"] = ids
	} else {
		v := a.n("variant")
		switch {
		case v >= 1 && int(v) <= len(r.Variants):
			body["variantId"] = r.Variants[v-1]
		case v == 0 && len(r.Variants) == 1:
			body["variantId"] = r.Variants[0]
		case len(r.Variants) == 0:
			return nil, &toolError{"这个条目没有可下载的版本"}
		default:
			return nil, &toolError{fmt.Sprintf("有 %d 个版本：先用 source_item 看，再给 variant 编号", len(r.Variants))}
		}
	}
	var task raw
	if err := t.do(ctx, http.MethodPost, "/api/downloads", body, &task); err != nil {
		return nil, err
	}
	return t.task(task), nil
}

// ---------- MCP ----------

// labelOf is a step's label. At a tool's start its input has not streamed yet: parts built from missing fields
// ("Find \"\" in the library") are dropped, so it reads "Find in the library" until the input arrives.
func labelOf(name string, input json.RawMessage) string {
	for _, d := range tools {
		if d.name != name {
			continue
		}
		var a args
		json.Unmarshal(input, &a)
		if a == nil {
			a = args{}
		}
		s := strings.ReplaceAll(d.label(a), "「」", "")
		s = strings.TrimSpace(strings.Join(strings.Fields(s), " "))
		if s == "" {
			return name
		}
		return s
	}
	return name
}

// mcpTools are this turn's tools for the per-turn MCP endpoint.
func (t *turnTools) mcpTools() []mcp.Tool {
	out := make([]mcp.Tool, 0, len(tools))
	for _, d := range tools {
		d := d
		schema := map[string]any{"type": "object", "properties": d.props}
		if len(d.req) > 0 {
			schema["required"] = d.req
		}
		out = append(out, mcp.Tool{Name: d.name, Description: d.desc, InputSchema: schema,
			Handler: func(ctx context.Context, in json.RawMessage) (string, bool) { return t.call(ctx, d, in) }})
	}
	return out
}

func (t *turnTools) call(ctx context.Context, d tool, in json.RawMessage) (string, bool) {
	var a args
	if err := json.Unmarshal(in, &a); err != nil {
		return "参数不是 JSON 对象", true
	}
	for _, k := range d.req {
		if _, ok := a[k]; !ok {
			return "缺少参数 " + k, true
		}
	}
	start := time.Now()
	v, err := d.run(ctx, t, a)
	if err != nil {
		log.Info("ai tool", "chat", t.chatID, "tool", d.name, "ok", false, "ms", time.Since(start).Milliseconds(), "err", err)
		return err.Error(), true
	}
	b, _ := json.Marshal(v)
	s := string(b)
	if r := []rune(s); len(r) > 12000 {
		s = string(r[:12000]) + "…（已截断，缩小范围再查）"
	}
	log.Info("ai tool", "chat", t.chatID, "tool", d.name, "ok", true, "ms", time.Since(start).Milliseconds(), "len", len(s))
	return s, false
}
