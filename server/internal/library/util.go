package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/mozillazg/go-pinyin"

	"bookhub/internal/model"
)

// small helpers shared by the library files

type queryer interface {
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
	ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error)
}

func nullStr(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func strp(ns sql.NullString) *string {
	if !ns.Valid || ns.String == "" {
		return nil
	}
	s := ns.String
	return &s
}

func floatp(nf sql.NullFloat64) *float64 {
	if !nf.Valid {
		return nil
	}
	f := nf.Float64
	return &f
}

func intp(ni sql.NullInt64) *int {
	if !ni.Valid {
		return nil
	}
	v := int(ni.Int64)
	return &v
}

func unix(t int64) time.Time { return time.Unix(t, 0).UTC() }

func timep(ni sql.NullInt64) *time.Time {
	if !ni.Valid {
		return nil
	}
	t := unix(ni.Int64)
	return &t
}

func jsonList(s string) []string {
	var out []string
	json.Unmarshal([]byte(s), &out)
	if out == nil {
		out = []string{}
	}
	return out
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func placeholders(n int) string {
	if n <= 0 {
		return "NULL"
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func int64Args(ids []int64) []any {
	out := make([]any, len(ids))
	for i, v := range ids {
		out[i] = v
	}
	return out
}

func collectIDs(rows *sql.Rows, err error) ([]int64, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

var pinyinArgs = func() pinyin.Args {
	a := pinyin.NewArgs()
	return a
}()

// pinyinForms returns the full pinyin ("santi") and the initials ("st") of the Han characters in s.
func pinyinForms(s string) (full, initials string) {
	var f, i strings.Builder
	for _, syl := range pinyin.LazyPinyin(s, pinyinArgs) {
		if syl == "" {
			continue
		}
		f.WriteString(syl)
		i.WriteByte(syl[0])
	}
	return f.String(), i.String()
}

func hasHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

var leadingArticle = regexp.MustCompile(`(?i)^(the|a|an)\s+`)

// sortKey makes titles and names sortable across scripts: Han → pinyin with spaces, leading
// English articles dropped, lower case.
// sortKey is the stored sort key of a title or name: lower case, leading article dropped, Han characters as
// pinyin, and numbers in natural order (volume 2 after volume 1, Vol 10 after Vol 9): numbering written in Chinese
// numerals ("chapter twelve", "three volumes") becomes digits and every digit run is zero-padded. Bump sortKeyVersion when the
// rules change, so stored keys are rebuilt at startup (RefreshSortKeys).
func sortKey(s string) string {
	s = strings.TrimSpace(s)
	s = cnNumberingRE.ReplaceAllStringFunc(s, func(m string) string {
		sub := cnNumberingRE.FindStringSubmatch(m)
		num, pre, post := sub[2], sub[1], sub[3]
		if num == "" {
			num = sub[4]
			pre, post = "", sub[5]
		}
		if n, ok := cnNumber(num); ok {
			return pre + strconv.Itoa(n) + post
		}
		return m
	})
	s = digitsRE.ReplaceAllStringFunc(s, func(d string) string {
		d = strings.TrimLeft(d, "0")
		if len(d) >= 8 {
			return d
		}
		return strings.Repeat("0", 8-len(d)) + d
	})
	if hasHan(s) {
		var b strings.Builder
		for _, r := range s {
			if unicode.Is(unicode.Han, r) {
				p := pinyin.SinglePinyin(r, pinyinArgs)
				if len(p) > 0 {
					b.WriteString(p[0])
					b.WriteByte(' ')
					continue
				}
			}
			b.WriteRune(unicode.ToLower(r))
		}
		return strings.Join(strings.Fields(b.String()), " ")
	}
	return strings.ToLower(leadingArticle.ReplaceAllString(s, ""))
}

var numberRE = regexp.MustCompile(`(\d+(?:\.\d+)?)`)

// indexFromName finds the volume/chapter number in a file or folder name ("Some Comic - 2", "Vol.03").
func indexFromName(name string) *float64 {
	m := numberRE.FindAllString(name, -1)
	if len(m) == 0 {
		return nil
	}
	f, err := strconv.ParseFloat(m[len(m)-1], 64)
	if err != nil {
		return nil
	}
	return &f
}

var (
	volumeNameRE  = regexp.MustCompile(`(?i)(第\s*[\d一二三四五六七八九十百]+\s*[卷册冊部]|单行本|單行本|\bvol(ume)?\.?\s*\d|\bv\d+\b|\btome\b)`)
	chapterNameRE = regexp.MustCompile(`(?i)(第\s*[\d一二三四五六七八九十百千.]+\s*[话話回章集]|\bch(apter|ap)?\.?\s*\d|\bep(isode)?\.?\s*\d|\b#\d)`)
)

// unitFromName guesses what a file of a series is from its name: "Vol.3" (or its Chinese form) a volume, "Ch.12" (or its Chinese form)
// a chapter; "" when the name does not say.
func unitFromName(name string) string {
	switch {
	case chapterNameRE.MatchString(name):
		return "chapter"
	case volumeNameRE.MatchString(name):
		return "volume"
	}
	return ""
}

// bookUnit is the unit a new book gets: the file's own (ComicInfo), else its name's, else a comic in a series is
// a volume (a loose CBZ of a series is usually a tankobon) and anything else a whole book.
func bookUnit(extracted, name string, kind model.Kind, inSeries bool) string {
	if extracted != "" {
		return extracted
	}
	if !inSeries {
		return "book"
	}
	if u := unitFromName(name); u != "" {
		return u
	}
	if kind == model.KindComic {
		return "volume"
	}
	return "book"
}

// stem is the file name without extension (".fb2.zip" counts as one extension).
func stem(p string) string {
	b := filepath.Base(p)
	if strings.HasSuffix(strings.ToLower(b), ".fb2.zip") {
		return b[:len(b)-8]
	}
	return strings.TrimSuffix(b, filepath.Ext(b))
}

// safeComponent makes one path component safe for any filesystem.
func safeComponent(s string) string {
	s = strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return '_'
		}
		if r < 32 {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	s = strings.Trim(s, ". ")
	r := []rune(s)
	if len(r) > 100 {
		s = string(r[:100])
	}
	if s == "" {
		s = "未命名"
	}
	return s
}

func isHidden(name string) bool {
	return strings.HasPrefix(name, ".") || name == "@eaDir" || name == "#recycle" || name == "$RECYCLE.BIN" || name == "__MACOSX"
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

const sortKeyVersion = "sort_key_v2"

var (
	digitsRE = regexp.MustCompile(`\d+`)
	// ordinal prefix and/or unit suffix (volume, chapter, book …) with the number in Chinese numerals
	cnNumberingRE = regexp.MustCompile(`(第)([零〇一二两三四五六七八九十百千]+)([卷册部集话話章回篇辑輯期编編季]?)|([零〇一二两三四五六七八九十百千]+)([卷册部集话話章回篇辑輯期编編季])`)
)

// cnNumber parses a Chinese numeral up to 9999 (12, 20, 105, 2000 written in Chinese).
func cnNumber(s string) (int, bool) {
	digit := map[rune]int{'零': 0, '〇': 0, '一': 1, '二': 2, '两': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}
	unit := map[rune]int{'十': 10, '百': 100, '千': 1000}
	total, cur := 0, 0
	seenUnit := false
	for _, r := range s {
		if d, ok := digit[r]; ok {
			cur = cur*10 + d // digit-by-digit strings ("one nine eight four") as well
			continue
		}
		u, ok := unit[r]
		if !ok {
			return 0, false
		}
		seenUnit = true
		if cur == 0 {
			cur = 1 // "ten two" = 12
		}
		total += cur * u
		cur = 0
	}
	if !seenUnit {
		return cur, true
	}
	return total + cur, true
}

// RefreshSortKeys rebuilds stored sort keys once after the sortKey rules change (recorded in
// schema_migrations as sortKeyVersion). Keys the user locked (sortTitle / sortName) are kept.
func RefreshSortKeys(ctx context.Context, db *sql.DB) error {
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE name = ?`, sortKeyVersion).Scan(&n); err != nil || n > 0 {
		return err
	}
	type row struct {
		id   int64
		name string
	}
	read := func(q string) ([]row, error) {
		rs, err := db.QueryContext(ctx, q)
		if err != nil {
			return nil, err
		}
		defer rs.Close()
		var out []row
		for rs.Next() {
			var r row
			if err := rs.Scan(&r.id, &r.name); err != nil {
				return nil, err
			}
			out = append(out, r)
		}
		return out, rs.Err()
	}
	for _, t := range []struct{ sel, upd string }{
		{`SELECT id, title FROM book WHERE locked_fields NOT LIKE '%"sortTitle"%'`, `UPDATE book SET sort_title = ? WHERE id = ?`},
		{`SELECT id, name FROM series WHERE locked_fields NOT LIKE '%"sortName"%'`, `UPDATE series SET sort_name = ? WHERE id = ?`},
		{`SELECT id, name FROM person`, `UPDATE person SET sort_name = ? WHERE id = ?`},
	} {
		rows, err := read(t.sel)
		if err != nil {
			return err
		}
		for _, r := range rows {
			if _, err := db.ExecContext(ctx, t.upd, sortKey(r.name), r.id); err != nil {
				return err
			}
		}
	}
	_, err := db.ExecContext(ctx, `INSERT INTO schema_migrations (name, applied_at) VALUES (?, ?)`, sortKeyVersion, time.Now().Unix())
	log.Info("sort keys rebuilt", "version", sortKeyVersion)
	return err
}
