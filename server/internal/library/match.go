package library

import (
	"context"
	"regexp"
	"strings"
	"unicode"

	"bookhub/internal/formats"
	"bookhub/internal/model"
)

// Matching an index item (Douban Books, Bangumi …: no source link, no MD5) against the library for Find downloads
// (docs/API.md §7 "Find downloads"): ISBN first, then the title with one of the authors; comics also by series name.

var (
	bracketRE = regexp.MustCompile(`[（(【\[《〈「『][^）)】\]》〉」』]*[）)】\]》〉」』]`)
)

// normTitle: lower case, bracketed parts ("(Commemorative edition)", "[US]") and everything but letters and digits removed.
func normTitle(s string) string {
	s = bracketRE.ReplaceAllString(strings.ToLower(s), "")
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// MatchItem returns the library book (or, for a comic, the series) an index item stands for; nil when none.
// titles are the item's title and its other names; authors may be empty (then the title alone decides).
func (m *Manager) MatchItem(ctx context.Context, kind model.Kind, isbn string, titles, authors []string) *model.InLibrary {
	if isbn = formats.CleanISBN(isbn); isbn != "" {
		var id int64
		m.db.QueryRowContext(ctx, `SELECT id FROM book WHERE isbn = ? AND deleted_at IS NULL LIMIT 1`, isbn).Scan(&id)
		if id > 0 {
			return &model.InLibrary{BookID: &id}
		}
	}
	want := map[string]bool{}
	for _, t := range titles {
		if n := normTitle(t); n != "" {
			want[n] = true
		}
	}
	if len(want) == 0 {
		return nil
	}
	names := map[string]bool{}
	for _, a := range authors {
		if n := normTitle(a); n != "" {
			names[n] = true
		}
	}
	if kind == model.KindComic {
		if id := m.matchSeries(ctx, want); id > 0 {
			return &model.InLibrary{SeriesID: &id}
		}
	}
	if id := m.matchBook(ctx, kind, titles, want, names); id > 0 {
		return &model.InLibrary{BookID: &id}
	}
	return nil
}

func (m *Manager) matchSeries(ctx context.Context, want map[string]bool) int64 {
	rows, err := m.db.QueryContext(ctx, `SELECT id, name, COALESCE(original_name, '') FROM series WHERE kind = 'comic'`)
	if err != nil {
		return 0
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name, orig string
		if rows.Scan(&id, &name, &orig) == nil && (want[normTitle(name)] || (orig != "" && want[normTitle(orig)])) {
			return id
		}
	}
	return 0
}

// matchBook looks at books whose title contains the first few characters of one of the titles, then compares the
// normalized titles and, when the item names authors, requires one of them.
func (m *Manager) matchBook(ctx context.Context, kind model.Kind, titles []string, want, names map[string]bool) int64 {
	for _, t := range titles {
		key := []rune(strings.TrimSpace(bracketRE.ReplaceAllString(t, "")))
		if len(key) == 0 {
			continue
		}
		key = key[:min(len(key), 4)]
		rows, err := m.db.QueryContext(ctx, `SELECT b.id, b.title, COALESCE((SELECT group_concat(p.name, '|') FROM book_person bp
			JOIN person p ON p.id = bp.person_id WHERE bp.book_id = b.id AND bp.role = 'author'), '')
			FROM book b WHERE b.deleted_at IS NULL AND b.kind = ? AND instr(lower(b.title), lower(?)) > 0 LIMIT 200`, string(kind), string(key))
		if err != nil {
			log.Warn("match book", "err", err)
			return 0
		}
		var found int64
		for rows.Next() {
			var id int64
			var title, people string
			if rows.Scan(&id, &title, &people) != nil || !want[normTitle(title)] {
				continue
			}
			if len(names) == 0 || anyName(people, names) {
				found = id
				break
			}
		}
		rows.Close()
		if found > 0 {
			return found
		}
	}
	return 0
}

func anyName(people string, names map[string]bool) bool {
	for _, p := range strings.Split(people, "|") {
		if names[normTitle(p)] {
			return true
		}
	}
	return false
}

// PersonIDs maps author names (as an index source writes them: "[US] Lori Gottlieb" in Chinese) to persons with a
// book in the user's library.
func (m *Manager) PersonIDs(ctx context.Context, userID int64, names []string) map[string]int64 {
	out := map[string]int64{}
	for _, n := range names {
		clean := strings.TrimSpace(bracketRE.ReplaceAllString(n, ""))
		if clean == "" {
			continue
		}
		var id int64
		m.db.QueryRowContext(ctx, `SELECT p.id FROM person p WHERE (p.name = ? OR p.name = ? OR p.original_name = ?) AND EXISTS (SELECT 1 FROM book_person bp
			JOIN book b ON b.id = bp.book_id AND b.deleted_at IS NULL WHERE bp.person_id = p.id AND `+member+`) LIMIT 1`, n, clean, clean, userID).Scan(&id)
		if id > 0 {
			out[n] = id
		}
	}
	return out
}
