package ai

// Cards in the assistant's answers. Tools stamp a `card` ref ("book:12", "series:3", "person:7", "item:s4",
// "task:31") on every result that has a page, and register what the card shows from the raw route data. The model
// only lists refs in a ```cards block; the server sends each listed card as a `card` event while the block streams
// and stores it on the answer. A new kind of card = a builder here + a `card` field in its tool's output; the
// prompt's one rule does not grow, the model never copies image paths, and a card cannot point at an id no tool
// returned (refs it never saw are looked up once — books, series, people, tasks — or dropped).

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

// Card is what the clients draw (API: AiCard). Each client maps target to its own page.
type Card struct {
	Shape  string     `json:"shape"` // cover (2:3) | avatar (round) | row (list line)
	Title  string     `json:"title"`
	Sub    string     `json:"sub,omitempty"`
	Image  string     `json:"image,omitempty"` // /api/… path (client adds base URL + auth) or https URL
	Target CardTarget `json:"target"`
	Badge  *Badge     `json:"badge,omitempty"`
}

type CardTarget struct {
	Kind     string `json:"kind"` // book | series | person | item | task
	ID       int64  `json:"id,omitempty"`
	SourceID string `json:"sourceId,omitempty"`
	ItemID   string `json:"itemId,omitempty"`
}

type Badge struct {
	Text string `json:"text"`
	Tone string `json:"tone"` // success | primary | warn
}

const maxCards = 400

// cardStore is a chat's registered cards, oldest first (insertion order kept in keys).
type cardStore struct {
	Cards map[string]Card `json:"cards"`
	Keys  []string        `json:"keys"`
}

func (s *cardStore) put(ref string, c Card) string {
	if s.Cards == nil {
		s.Cards = map[string]Card{}
	}
	if _, ok := s.Cards[ref]; ok {
		for i, k := range s.Keys {
			if k == ref {
				s.Keys = append(s.Keys[:i], s.Keys[i+1:]...)
				break
			}
		}
	}
	s.Cards[ref] = c
	s.Keys = append(s.Keys, ref)
	for len(s.Keys) > maxCards {
		delete(s.Cards, s.Keys[0])
		s.Keys = s.Keys[1:]
	}
	return ref
}

type raw = map[string]any

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		if x == float64(int64(x)) {
			return fmt.Sprint(int64(x))
		}
		return fmt.Sprint(x)
	case nil:
		return ""
	}
	return fmt.Sprint(v)
}

func num(v any) int64 {
	if f, ok := v.(float64); ok {
		return int64(f)
	}
	return 0
}

func join(parts ...string) string {
	var out []string
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " · ")
}

func coverImage(c any) string {
	m, ok := c.(map[string]any)
	if !ok || str(m["url"]) == "" {
		return ""
	}
	u := str(m["url"])
	if strings.Contains(u, "?") {
		return u + "&w=320"
	}
	return u + "?w=320"
}

func authorNames(v any) string {
	list, _ := v.([]any)
	var names []string
	for _, a := range list {
		switch x := a.(type) {
		case map[string]any:
			names = append(names, str(x["name"]))
		case string:
			names = append(names, x)
		}
		if len(names) == 2 {
			break
		}
	}
	return strings.Join(names, "、")
}

var unitWord = map[string]string{"book": "本", "volume": "卷", "chapter": "话"}

// builders: raw route data (docs/API.md shapes) → ref, card
func buildBook(b raw) (string, *Card) {
	id := num(b["id"])
	if id == 0 {
		return "", nil
	}
	title := str(b["title"])
	if s, ok := b["series"].(map[string]any); ok && str(b["kind"]) == "comic" && !strings.Contains(title, str(s["name"])) {
		title = str(s["name"]) + " " + title
	}
	c := &Card{Shape: "cover", Title: title, Sub: authorNames(b["authors"]), Image: coverImage(b["cover"]), Target: CardTarget{Kind: "book", ID: id}}
	if p, ok := b["progress"].(map[string]any); ok {
		if p["finished"] == true {
			c.Badge = &Badge{Text: "读完", Tone: "success"}
		} else if pct, _ := p["percentage"].(float64); pct > 0 {
			c.Badge = &Badge{Text: fmt.Sprintf("在读 %d%%", int(pct*100+0.5)), Tone: "primary"}
		}
	}
	return fmt.Sprintf("book:%d", id), c
}

func buildSeries(s raw) (string, *Card) {
	id := num(s["id"])
	if id == 0 {
		return "", nil
	}
	n := num(s["bookCount"])
	sub := join(authorNames(s["authors"]), fmt.Sprintf("%d %s", n, unitWord[str(s["unit"])]))
	c := &Card{Shape: "cover", Title: str(s["name"]), Sub: sub, Image: coverImage(s["cover"]), Target: CardTarget{Kind: "series", ID: id}}
	if u := num(s["unreadCount"]); u > 0 && u < n {
		c.Badge = &Badge{Text: fmt.Sprintf("%d 未读", u), Tone: "primary"}
	}
	return fmt.Sprintf("series:%d", id), c
}

func buildPerson(p raw) (string, *Card) {
	id := num(p["id"])
	if id == 0 || str(p["name"]) == "" {
		return "", nil
	}
	c := &Card{Shape: "avatar", Title: str(p["name"]), Target: CardTarget{Kind: "person", ID: id}}
	if n := num(p["bookCount"]); n > 0 {
		c.Sub = fmt.Sprintf("%d 本", n)
	}
	if p["photo"] == true {
		c.Image = fmt.Sprintf("/api/persons/%d/photo", id)
	}
	return fmt.Sprintf("person:%d", id), c
}

// buildItem: an online-source item, under the short ref the search gave it.
func buildItem(ref string, it raw) (string, *Card) {
	if str(it["sourceId"]) == "" || str(it["id"]) == "" {
		return "", nil
	}
	year := ""
	if y := num(it["year"]); y > 0 {
		year = fmt.Sprint(y)
	}
	c := &Card{Shape: "cover", Title: str(it["title"]), Sub: join(authorNames(it["authors"]), year, str(it["sourceName"])),
		Image: str(it["coverUrl"]), Target: CardTarget{Kind: "item", SourceID: str(it["sourceId"]), ItemID: str(it["id"])}}
	if il, ok := it["inLibrary"].(map[string]any); ok && il != nil {
		c.Badge = &Badge{Text: "已在书库", Tone: "success"}
	} else if st, ok := it["inStore"].(map[string]any); ok && st != nil {
		c.Badge = &Badge{Text: "服务器已有", Tone: "primary"}
	}
	return "item:" + ref, c
}

var taskStatus = map[string]string{"queued": "排队中", "running": "进行中", "done": "已完成", "failed": "失败", "canceled": "已取消"}

func buildTask(t raw) (string, *Card) {
	id := num(t["id"])
	if id == 0 {
		return "", nil
	}
	c := &Card{Shape: "row", Title: str(t["title"]), Sub: join(taskStatus[str(t["status"])], str(t["message"])), Target: CardTarget{Kind: "task", ID: id}}
	if str(t["status"]) == "failed" {
		c.Badge = &Badge{Text: "失败", Tone: "warn"}
	}
	return fmt.Sprintf("task:%d", id), c
}

var refRe = regexp.MustCompile(`^\s*[-*]?\s*([a-z]+:[^\s|｜]+)`)
var blockRe = regexp.MustCompile("```cards[ \\t]*\\n([\\s\\S]*?)(?:```|$)")

// refsIn lists the refs of the ```cards blocks of a (possibly still streaming) answer: one per line, "ref | note".
func refsIn(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range blockRe.FindAllStringSubmatch(text, -1) {
		lines := strings.Split(m[1], "\n")
		if !strings.HasSuffix(m[0], "```") {
			lines = lines[:len(lines)-1] // the last line of an open block may still be streaming
		}
		for _, l := range lines {
			if r := refRe.FindStringSubmatch(l); r != nil && !seen[r[1]] {
				seen[r[1]] = true
				out = append(out, r[1])
			}
		}
	}
	return out
}

// lookupCard builds a card for a ref no tool registered in this chat (an older answer's, or one the model formed).
func (t *turnTools) lookupCard(ctx context.Context, ref string) *Card {
	kind, id, ok := strings.Cut(ref, ":")
	if !ok {
		return nil
	}
	var n int64
	if _, err := fmt.Sscan(id, &n); err != nil || n <= 0 {
		return nil
	}
	var r raw
	var build func(raw) (string, *Card)
	switch kind {
	case "book":
		build = buildBook
	case "series":
		build = buildSeries
	case "person":
		build = buildPerson
	case "task":
		build = buildTask
	default:
		return nil
	}
	path := map[string]string{"book": "/api/books/%d", "series": "/api/series/%d", "person": "/api/persons/%d", "task": "/api/tasks/%d"}[kind]
	if err := t.get(ctx, fmt.Sprintf(path, n), &r); err != nil {
		return nil
	}
	_, c := build(r)
	return c
}
