package qbit_test

import (
	"context"
	"errors"
	"testing"

	"bookhub/internal/qbit"
	"bookhub/internal/qbit/qbittest"
)

const hash = "0123456789abcdef0123456789abcdef01234567"

func TestClient(t *testing.T) {
	for _, v5 := range []bool{false, true} {
		t.Run(map[bool]string{false: "4.x", true: "5.x"}[v5], func(t *testing.T) { testClient(t, v5) })
	}
}

func testClient(t *testing.T, v5 bool) {
	fake := qbittest.New()
	fake.V5 = v5
	defer fake.Close()
	fake.Seed(hash, qbittest.File{Name: "Pack/a.epub", Data: []byte("aaaa")}, qbittest.File{Name: "Pack/readme.nfo", Data: []byte("n")})
	c := qbit.New(qbit.Options{URL: fake.URL, User: qbittest.User, Password: qbittest.Password})
	ctx := context.Background()

	if v, err := c.Version(ctx); err != nil || v != "v4.6.7" {
		t.Fatalf("version: %q %v", v, err)
	}
	if err := c.Add(ctx, "magnet:?xt=urn:btih:"+hash+"&dn=x", nil, "/dl/bookhub/7", "bookhub"); err != nil {
		t.Fatal(err)
	}
	if got := fake.Added[0]; got.Get("savepath") != "/dl/bookhub/7" || got.Get("category") != "bookhub" {
		t.Fatalf("add form: %v", got)
	}
	ti, err := c.Info(ctx, hash)
	if err != nil || ti == nil || ti.HasMetadata() {
		t.Fatalf("first info must be metaDL: %+v %v", ti, err)
	}
	ti, _ = c.Info(ctx, hash)
	if !ti.HasMetadata() || ti.SavePath != "/dl/bookhub/7/" {
		t.Fatalf("info: %+v", ti)
	}
	files, err := c.Files(ctx, hash)
	if err != nil || len(files) != 2 || files[1].Index != 1 || files[0].Name != "Pack/a.epub" || files[0].Size != 4 {
		t.Fatalf("files: %+v %v", files, err)
	}
	// an expired session: one 403, a new login, the call goes through
	fake.Expire()
	if err := c.SetPriority(ctx, hash, []int{1}, 0); err != nil {
		t.Fatal(err)
	}
	if p := fake.Priorities(hash); p[0] != 1 || p[1] != 0 || fake.Logins != 2 {
		t.Fatalf("priorities %v logins %d", p, fake.Logins)
	}
	if missing, err := c.Info(ctx, "ffffffffffffffffffffffffffffffffffffffff"); err != nil || missing != nil {
		t.Fatalf("unknown hash: %+v %v", missing, err)
	}
	if err := c.Delete(ctx, hash, true); err != nil || fake.Has(hash) {
		t.Fatalf("delete: %v", err)
	}

	bad := qbit.New(qbit.Options{URL: fake.URL, User: "x", Password: "y"})
	if _, err := bad.Version(ctx); !errors.Is(err, qbit.ErrLogin) {
		t.Fatalf("wrong password: %v", err)
	}
	if qbit.New(qbit.Options{}) != nil {
		t.Fatal("no URL must give nil")
	}
}
