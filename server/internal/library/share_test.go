package library

import (
	"errors"
	"path/filepath"
	"testing"

	"bookhub/internal/model"
	"bookhub/internal/testutil"
)

func code(err error) string {
	var ue *model.UserError
	if errors.As(err, &ue) {
		return ue.Code
	}
	return ""
}

func TestShares(t *testing.T) {
	e := setup(t)
	testutil.EPUB(filepath.Join(e.root, "A", "one.epub"), "一", "甲", "zh", "", 0)
	testutil.EPUB(filepath.Join(e.root, "B", "two.epub"), "二", "乙", "zh", "", 0)
	e.library(t, model.KindEbook)
	page, _ := e.m.Books(e.ctx, e.uid, BookQuery{Sort: "title"})
	if len(page.Items) != 2 {
		t.Fatalf("books %d", len(page.Items))
	}
	one, two := page.Items[0], page.Items[1]

	// a book share opens that book only
	sh, err := e.m.CreateShare(e.ctx, e.uid, ShareInput{Kind: "book", TargetID: one.ID})
	if err != nil || sh.Title != one.Title || sh.HasPassword || sh.ExpiresAt != nil {
		t.Fatalf("create %+v %v", sh, err)
	}
	ps, err := e.m.PublicShare(e.ctx, sh.Token, "", "")
	if err != nil || ps.Book == nil || ps.Book.Title != one.Title || len(ps.Book.Files) != 1 {
		t.Fatalf("public %+v %v", ps, err)
	}
	if _, err := e.m.PublicBook(e.ctx, sh.Token, "", "", two.ID); code(err) != model.CodeNotFound {
		t.Errorf("other book through a book share: %v", err)
	}
	if _, _, _, err := e.m.PublicFile(e.ctx, sh.Token, "", ps.Book.Files[0].ID, true); err != nil {
		t.Errorf("download: %v", err)
	}

	// a list share opens the list's books
	name := "单"
	c, err := e.m.CreateCollection(e.ctx, e.uid, CollectionInput{Name: &name})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.m.AddToCollection(e.ctx, e.uid, c.ID, []int64{two.ID}); err != nil {
		t.Fatal(err)
	}
	no := false
	cs, err := e.m.CreateShare(e.ctx, e.uid, ShareInput{Kind: "collection", TargetID: c.ID, AllowDownload: &no})
	if err != nil {
		t.Fatal(err)
	}
	pc, err := e.m.PublicShare(e.ctx, cs.Token, "", "")
	if err != nil || pc.Collection == nil || len(pc.Collection.Books) != 1 || pc.Collection.Books[0].ID != two.ID {
		t.Fatalf("list %+v %v", pc, err)
	}
	b2, err := e.m.PublicBook(e.ctx, cs.Token, "", "", two.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := e.m.PublicFile(e.ctx, cs.Token, "", b2.Files[0].ID, true); code(err) != model.CodeForbidden {
		t.Errorf("download from a no-download share: %v", err)
	}
	if _, _, _, err := e.m.PublicFile(e.ctx, cs.Token, "", b2.Files[0].ID, false); err != nil {
		t.Errorf("reading from a no-download share: %v", err)
	}
	if _, err := e.m.PublicBook(e.ctx, cs.Token, "", "", one.ID); code(err) != model.CodeNotFound {
		t.Errorf("a book outside the list: %v", err)
	}

	// password: asked, wrong, right; the key opens covers and files
	pw := "secret"
	ws, _ := e.m.CreateShare(e.ctx, e.uid, ShareInput{Kind: "book", TargetID: one.ID, Password: &pw})
	if _, err := e.m.PublicShare(e.ctx, ws.Token, "", ""); code(err) != model.CodeSharePassword {
		t.Errorf("no password: %v", err)
	}
	if _, err := e.m.PublicShare(e.ctx, ws.Token, "nope", ""); code(err) != model.CodeSharePassword {
		t.Errorf("wrong password: %v", err)
	}
	ok, err := e.m.PublicShare(e.ctx, ws.Token, pw, "")
	if err != nil || ok.Key == "" {
		t.Fatalf("right password: %+v %v", ok, err)
	}
	if _, _, _, err := e.m.PublicFile(e.ctx, ws.Token, ok.Key, ok.Book.Files[0].ID, false); err != nil {
		t.Errorf("file with key: %v", err)
	}
	if _, _, _, err := e.m.PublicFile(e.ctx, ws.Token, "", ok.Book.Files[0].ID, false); code(err) != model.CodeSharePassword {
		t.Errorf("file without key: %v", err)
	}

	// expiry and revoke
	e.m.db.Exec(`UPDATE share SET expires_at = 1 WHERE id = ?`, sh.ID)
	if _, err := e.m.PublicShare(e.ctx, sh.Token, "", ""); code(err) != model.CodeShareExpired {
		t.Errorf("expired: %v", err)
	}
	if err := e.m.DeleteShare(e.ctx, e.uid, false, cs.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.PublicShare(e.ctx, cs.Token, "", ""); code(err) != model.CodeShareExpired {
		t.Errorf("revoked: %v", err)
	}
	list, _ := e.m.Shares(e.ctx, e.uid, false, "", 0)
	if len(list) != 2 || list[0].ID != ws.ID || list[0].Expired || !list[1].Expired {
		t.Errorf("list (newest first, expired flagged): %d %+v %+v", len(list), list[0], list[len(list)-1])
	}
	if v, _ := e.m.Share(e.ctx, e.uid, false, ws.ID); v.Views != 1 {
		t.Errorf("views = %d", v.Views)
	}
}
