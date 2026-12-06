package srcutil

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"bookhub/internal/model"
)

// Pacer spaces a source's requests at least Interval apart (polite use of public APIs and pages). Wait blocks
// until the caller's turn or until ctx ends.
type Pacer struct {
	Interval time.Duration
	mu       sync.Mutex
	next     time.Time
}

func (p *Pacer) Wait(ctx context.Context) error {
	p.mu.Lock()
	now := time.Now()
	at := p.next
	if at.Before(now) {
		at = now
	}
	p.next = at.Add(p.Interval)
	p.mu.Unlock()
	if d := time.Until(at); d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-t.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// Rating builds an index source's rating; value <= 0 (unrated) gives nil. label is put before the number
// ("Douban"); a 100-point scale is shown as a percentage ("Recommended 93.0%"), others with a star ("Douban ★ 8.9").
func Rating(label string, value, maxValue float64, count int) *model.Rating {
	if value <= 0 {
		return nil
	}
	r := &model.Rating{Value: value, Max: maxValue}
	if count > 0 {
		r.Count = &count
	}
	num := strconv.FormatFloat(value, 'f', 1, 64)
	switch {
	case maxValue == 100:
		if value == float64(int(value)) {
			num = strconv.Itoa(int(value))
		}
		r.Text = fmt.Sprintf("%s %s%%", label, num)
	case label == "":
		r.Text = "★ " + num
	default:
		r.Text = fmt.Sprintf("%s ★ %s", label, num)
	}
	return r
}

// Rank returns a pointer to n (n > 0), for ranking sections.
func Rank(n int) *int {
	if n <= 0 {
		return nil
	}
	return &n
}
