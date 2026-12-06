package library

import (
	"testing"

	"bookhub/internal/model"
)

func TestMatchItem(t *testing.T) {
	e := setup(t)
	db := e.m.db
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(e.ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(`INSERT INTO library (id, name, kind, root_path, created_at) VALUES (90, 'm', 'ebook', '/tmp/match-e', 0), (91, 'c', 'comic', '/tmp/match-c', 0)`)
	mustExec(`INSERT INTO book (id, library_id, kind, title, sort_title, isbn, added_at, updated_at) VALUES
		(901, 90, 'ebook', '三体Ⅱ：黑暗森林', 's', '9787536693968', 0, 0),
		(902, 90, 'ebook', '活着', 's', NULL, 0, 0),
		(903, 90, 'ebook', '活着', 's', NULL, 0, 0)`)
	mustExec(`INSERT INTO person (id, name, sort_name) VALUES (71, '余华', 'yuhua'), (72, '洛莉·戈特利布', 'l')`)
	mustExec(`INSERT INTO book_person (book_id, person_id, role) VALUES (903, 71, 'author')`)
	mustExec(`INSERT INTO series (id, library_id, kind, name, sort_name, original_name, created_at, updated_at) VALUES (81, 91, 'comic', '进击的巨人', 's', '進撃の巨人', 0, 0)`)

	if got := e.m.MatchItem(e.ctx, model.KindEbook, "978-7-5366-9396-8", []string{"三体Ⅱ"}, nil); got == nil || *got.BookID != 901 {
		t.Errorf("isbn match: %+v", got)
	}
	// title + author: the book with Yu Hua among its authors, not the other "To Live"
	if got := e.m.MatchItem(e.ctx, model.KindEbook, "", []string{"活着（新版）"}, []string{"余华"}); got == nil || *got.BookID != 903 {
		t.Errorf("title+author match: %+v", got)
	}
	if got := e.m.MatchItem(e.ctx, model.KindEbook, "", []string{"活着"}, []string{"别人"}); got != nil {
		t.Errorf("wrong author matched: %+v", got)
	}
	if got := e.m.MatchItem(e.ctx, model.KindComic, "", []string{"進擊的巨人", "進撃の巨人"}, []string{"諫山創"}); got == nil || got.SeriesID == nil || *got.SeriesID != 81 {
		t.Errorf("series match: %+v", got)
	}
	// persons link only when one of their books is in the user's library
	mustExec(`INSERT INTO book_person (book_id, person_id, role) VALUES (902, 72, 'translator')`)
	if ids := e.m.PersonIDs(e.ctx, e.uid, []string{"余华"}); len(ids) != 0 {
		t.Errorf("person outside the library: %v", ids)
	}
	mustExec(`INSERT INTO user_book (user_id, book_id, added_at) VALUES (?, 902, 0), (?, 903, 0)`, e.uid, e.uid)
	ids := e.m.PersonIDs(e.ctx, e.uid, []string{"[美] 洛莉·戈特利布", "余华", "无名"})
	if ids["[美] 洛莉·戈特利布"] != 72 || ids["余华"] != 71 || len(ids) != 2 {
		t.Errorf("persons %v", ids)
	}
}
