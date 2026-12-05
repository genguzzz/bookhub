package srcutil

import (
	"context"
	"testing"
	"time"
)

func TestRating(t *testing.T) {
	for _, c := range []struct {
		label    string
		v, max   float64
		want     string
		wantNone bool
	}{
		{"豆瓣", 8.9, 10, "豆瓣 ★ 8.9", false},
		{"推荐值", 93, 100, "推荐值 93%", false},
		{"推荐值", 88.3, 100, "推荐值 88.3%", false},
		{"", 4.317, 5, "★ 4.3", false},
		{"豆瓣", 0, 10, "", true},
	} {
		r := Rating(c.label, c.v, c.max, 12)
		if c.wantNone {
			if r != nil {
				t.Errorf("%v: want nil, got %+v", c, r)
			}
			continue
		}
		if r == nil || r.Text != c.want || r.Max != c.max || *r.Count != 12 {
			t.Errorf("%v: got %+v", c, r)
		}
	}
}

func TestPacer(t *testing.T) {
	p := Pacer{Interval: 30 * time.Millisecond}
	start := time.Now()
	for range 3 {
		if err := p.Wait(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 55*time.Millisecond {
		t.Errorf("3 calls in %s", d)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p.Wait(context.Background())
	if err := p.Wait(ctx); err == nil {
		t.Error("cancelled wait returned nil")
	}
}
