package srcutil

import (
	"strings"
	"sync"
	"time"
)

// Memo caches results of a source's calls for a while and merges concurrent calls for the same key into one, so a
// screen that asks for the same list several times (or several users at once) costs the site one request. Errors are
// not cached. Callers copy what they hand out if the caller of theirs mutates results.
//
// A value past its ttl is still served, once, while it is refreshed in the background (up to stale after the ttl):
// a ranking that is half an hour old opens at once instead of making the reader wait for a site that takes seconds.
type Memo[T any] struct {
	ttl   time.Duration
	stale time.Duration
	max  int
	mu   sync.Mutex
	m    map[string]memoEntry[T]
	busy map[string]*memoCall[T]
}

type memoEntry[T any] struct {
	v  T
	at time.Time
}

type memoCall[T any] struct {
	done chan struct{}
	v    T
	err  error
}

// NewMemo keeps up to max results for ttl, serving them for a further 24h while they refresh in the background.
func NewMemo[T any](ttl time.Duration, max int) *Memo[T] {
	return &Memo[T]{ttl: ttl, stale: 24 * time.Hour, max: max, m: map[string]memoEntry[T]{}, busy: map[string]*memoCall[T]{}}
}

// NewIndexMemo is the list cache of the recommendation indexes (Douban, WeChat Read, Open Library, Bangumi,
// AniList): fresh for 30 minutes, then served for up to a week while it refreshes in the background. Rankings
// change slowly and the sites take seconds to answer (Open Library and Bangumi even from next door), so a list
// nobody opened for a day still opens at once instead of waiting for the site.
func NewIndexMemo[T any]() *Memo[T] {
	c := NewMemo[T](30*time.Minute, 200)
	c.stale = 7 * 24 * time.Hour
	return c
}

// Do returns the cached value for key, or the result of fn (shared with calls for the same key that arrive meanwhile).
func (c *Memo[T]) Do(key string, fn func() (T, error)) (T, error) {
	c.mu.Lock()
	if e, ok := c.m[key]; ok {
		if age := time.Since(e.at); age < c.ttl {
			c.mu.Unlock()
			return e.v, nil
		} else if age < c.ttl+c.stale {
			if _, busy := c.busy[key]; !busy { // one refresh at a time; the rest read the old value
				call := &memoCall[T]{done: make(chan struct{})}
				c.busy[key] = call
				go c.fill(key, call, fn)
			}
			c.mu.Unlock()
			return e.v, nil
		}
	}
	if call, ok := c.busy[key]; ok {
		c.mu.Unlock()
		<-call.done
		return call.v, call.err
	}
	call := &memoCall[T]{done: make(chan struct{})}
	c.busy[key] = call
	c.mu.Unlock()
	c.fill(key, call, fn)
	return call.v, call.err
}

// fill runs fn and stores its result under key (the caller registered call in busy).
func (c *Memo[T]) fill(key string, call *memoCall[T], fn func() (T, error)) {
	call.v, call.err = fn()
	c.mu.Lock()
	delete(c.busy, key)
	if call.err == nil {
		if len(c.m) >= c.max {
			c.evict()
		}
		c.m[key] = memoEntry[T]{v: call.v, at: time.Now()}
	}
	c.mu.Unlock()
	close(call.done)
}

// Forget drops the cached values whose key starts with prefix.
func (c *Memo[T]) Forget(prefix string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.m {
		if strings.HasPrefix(k, prefix) {
			delete(c.m, k)
		}
	}
}

// evict drops expired entries, then the oldest one if still full (called with mu held).
func (c *Memo[T]) evict() {
	var oldest string
	var at time.Time
	for k, e := range c.m {
		if time.Since(e.at) >= c.ttl+c.stale {
			delete(c.m, k)
			continue
		}
		if oldest == "" || e.at.Before(at) {
			oldest, at = k, e.at
		}
	}
	if len(c.m) >= c.max && oldest != "" {
		delete(c.m, oldest)
	}
}
