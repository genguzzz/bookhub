// Package srcutil holds small helpers shared by the source implementations: HTML traversal, id
// encoding, size parsing, persisted settings and status builders. It has no knowledge of any one site.
package srcutil

import (
	"context"
	"encoding/base64"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"

	"bookhub/internal/model"
)

// ---------- ids ----------

var safeRE = regexp.MustCompile(`^[A-Za-z0-9._~-]+$`)

// SafeID reports whether s is a URL-safe opaque id ([A-Za-z0-9._~-]).
func SafeID(s string) bool { return safeRE.MatchString(s) }

// EncodeID base64url-encodes anything into a URL-safe id.
func EncodeID(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }

// DecodeID reverses EncodeID; a malformed id is a bad_request error.
func DecodeID(id string) (string, error) {
	b, err := base64.RawURLEncoding.DecodeString(id)
	if err != nil {
		return "", model.Errorf(model.CodeBadRequest, "无效的条目编号")
	}
	return string(b), nil
}

// BadID is the error for an id that does not match the expected shape.
func BadID() *model.UserError { return model.Errorf(model.CodeBadRequest, "无效的条目编号") }

// ---------- values ----------

func Str(s string) *string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}

func Int(s string) *int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n == 0 {
		return nil
	}
	return &n
}

func Float(s string) *float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return nil
	}
	return &f
}

func I64(n int64) *int64 {
	if n <= 0 {
		return nil
	}
	return &n
}

var sizeRE = regexp.MustCompile(`(?i)([\d.,]+)\s*([KMGT]?i?B|bytes?)`)

// ParseSize parses "2.48 MB", "554 KB", "1,2 GB", "1024 bytes" into bytes (0 = unknown).
func ParseSize(s string) int64 {
	m := sizeRE.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	f, err := strconv.ParseFloat(strings.ReplaceAll(m[1], ",", "."), 64)
	if err != nil {
		return 0
	}
	mult := map[string]float64{"B": 1, "BYTE": 1, "BYTES": 1, "KB": 1 << 10, "KIB": 1 << 10, "MB": 1 << 20, "MIB": 1 << 20,
		"GB": 1 << 30, "GIB": 1 << 30, "TB": 1 << 40, "TIB": 1 << 40}[strings.ToUpper(m[2])]
	return int64(f * mult)
}

// HumanSize formats bytes as "2.5 MB".
func HumanSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// LangLabel maps common language names/codes to the Chinese label shown in variant labels.
func LangLabel(lang string) string {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "zh", "zh-cn", "zh-hans", "zh-hk", "zh-tw", "zh-hant", "chinese", "中文", "chi", "zho":
		return "中文"
	case "en", "english", "eng", "英语":
		return "英文"
	case "ja", "japanese", "jpn", "日语":
		return "日文"
	case "":
		return ""
	default:
		return lang
	}
}

// VariantLabel builds "EPUB · 2.1 MB · Chinese" (language name in Chinese).
func VariantLabel(format string, size int64, lang string) string {
	parts := []string{strings.ToUpper(format)}
	if size > 0 {
		parts = append(parts, HumanSize(size))
	}
	if l := LangLabel(lang); l != "" {
		parts = append(parts, l)
	}
	return strings.Join(parts, " · ")
}

// ---------- HTML ----------

// Parse parses an HTML document.
func Parse(b []byte) (*html.Node, error) { return html.Parse(strings.NewReader(string(b))) }

// Attr returns an attribute value ("" if absent).
func Attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func HasAttr(n *html.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Key == key {
			return true
		}
	}
	return false
}

// HasClass reports whether the element's class list contains cls.
func HasClass(n *html.Node, cls string) bool {
	for _, c := range strings.Fields(Attr(n, "class")) {
		if c == cls {
			return true
		}
	}
	return false
}

// FindAll returns all element descendants (depth-first) matching pred. Content of <template> is
// skipped: sites hide bot-trap links there.
func FindAll(n *html.Node, pred func(*html.Node) bool) []*html.Node {
	var out []*html.Node
	var walk func(*html.Node)
	walk = func(x *html.Node) {
		for c := x.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode {
				if c.Data == "template" {
					continue
				}
				if pred(c) {
					out = append(out, c)
				}
			}
			walk(c)
		}
	}
	walk(n)
	return out
}

// Find returns the first matching descendant or nil.
func Find(n *html.Node, pred func(*html.Node) bool) *html.Node {
	if n == nil {
		return nil
	}
	if all := FindAll(n, pred); len(all) > 0 {
		return all[0]
	}
	return nil
}

// Tag matches elements by tag name; TagClass by tag (or "" = any) and class.
func Tag(tag string) func(*html.Node) bool {
	return func(n *html.Node) bool { return n.Data == tag }
}

func TagClass(tag, cls string) func(*html.Node) bool {
	return func(n *html.Node) bool { return (tag == "" || n.Data == tag) && HasClass(n, cls) }
}

func TagAttr(tag, key, val string) func(*html.Node) bool {
	return func(n *html.Node) bool { return (tag == "" || n.Data == tag) && Attr(n, key) == val }
}

// Text returns the whitespace-collapsed text content.
func Text(n *html.Node) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(x *html.Node) {
		if x.Type == html.TextNode {
			b.WriteString(x.Data)
			b.WriteByte(' ')
		}
		if x.Type == html.ElementNode && (x.Data == "script" || x.Data == "style" || x.Data == "template") {
			return
		}
		for c := x.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return strings.Join(strings.Fields(b.String()), " ")
}

// Title returns the document <title>.
func Title(doc *html.Node) string { return Text(Find(doc, Tag("title"))) }

// ---------- settings ----------

// Settings is a source's small persisted key/value settings (Store key "settings").
type Settings struct {
	mu     sync.Mutex
	store  model.SourceStore
	source string
	vals   map[string]string
}

func LoadSettings(ctx context.Context, store model.SourceStore, sourceID string) *Settings {
	s := &Settings{store: store, source: sourceID, vals: map[string]string{}}
	if store != nil {
		if _, err := store.Get(ctx, sourceID, "settings", &s.vals); err != nil {
			s.vals = map[string]string{}
		}
	}
	return s
}

func (s *Settings) Get(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.vals[key]
}

// Apply sets (nil = clear) values and persists them.
func (s *Settings) Apply(ctx context.Context, values map[string]*string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range values {
		if v == nil || strings.TrimSpace(*v) == "" {
			delete(s.vals, k)
		} else {
			s.vals[k] = strings.TrimSpace(*v)
		}
	}
	if s.store == nil {
		return nil
	}
	return s.store.Put(ctx, s.source, "settings", s.vals)
}

// ---------- status ----------

// Status builds a SourceStatus with non-nil slices.
func Status(state, msg string, details []model.LabelValue, actions ...model.SourceAction) model.SourceStatus {
	if details == nil {
		details = []model.LabelValue{}
	}
	if actions == nil {
		actions = []model.SourceAction{}
	}
	st := model.SourceStatus{State: state, Details: details, Actions: actions}
	if msg != "" {
		st.Message = &msg
	}
	return st
}

// Checked sets CheckedAt to now.
func Checked(st model.SourceStatus) model.SourceStatus {
	now := time.Now().UTC()
	st.CheckedAt = &now
	return st
}

var (
	ActVerify = model.SourceAction{ID: "verify", Label: "重新验证"}
	ActLogin  = model.SourceAction{ID: "login", Label: "登录"}
	ActLogout = model.SourceAction{ID: "logout", Label: "退出登录", Destructive: true}
	ActCheck  = model.SourceAction{ID: "check", Label: "检测连接"}
)

// UnknownAction is the error for an action id a source does not have.
func UnknownAction(id string) error {
	return model.Errorf(model.CodeBadRequest, "这个来源没有操作：%s", id)
}

// ---------- text ----------

var (
	blankLinesRE  = regexp.MustCompile(`\n{3,}`)
	spaceRunRE    = regexp.MustCompile(`[ \t\f\r\v]+`)
	introHeaderRE = regexp.MustCompile(`^(内容简介|作品简介|作者简介|简介)[\s·・.。:：]*\n`)
)

// PlainText turns a description that may hold HTML (<p>, <br>, entities) into plain text: block tags and
// <br> become line breaks, other tags are dropped, entities decoded, blank runs collapsed. A leading
// "Description · · ·" header (copied from book sites) is removed. Plain text passes through unchanged.
func PlainText(s string) string {
	if !strings.ContainsAny(s, "<&") {
		return strings.TrimSpace(s)
	}
	var b strings.Builder
	z := html.NewTokenizer(strings.NewReader(s))
	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			out := spaceRunRE.ReplaceAllString(b.String(), " ")
			lines := strings.Split(out, "\n")
			for i, l := range lines {
				lines[i] = strings.TrimSpace(l)
			}
			out = strings.TrimSpace(blankLinesRE.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
			return strings.TrimSpace(introHeaderRE.ReplaceAllString(out+"\n", ""))
		case html.TextToken:
			b.WriteString(strings.ReplaceAll(string(z.Text()), "\n", " "))
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			switch string(name) {
			case "br":
				b.WriteString("\n")
			case "p", "div", "li", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "tr", "ul", "ol":
				b.WriteString("\n\n")
			}
		}
	}
}
