package srcutil

import (
	"strings"
	"sync"
	"time"
)

// Memo caches results of a source's calls for a while and merges concurrent calls for the same key into one, so a
// screen that asks for the same list several times (or several users at once) costs the site one request. Errors are
// not cached. Callers copy what they hand out if the caller of theirs mutates results.
type Memo[T any] struct {
	ttl  time.Duration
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

// NewMemo keeps up to max results for ttl.
func NewMemo[T any](ttl time.Duration, max int) *Memo[T] {
	return &Memo[T]{ttl: ttl, max: max, m: map[string]memoEntry[T]{}, busy: map[string]*memoCall[T]{}}
}

// Do returns the cached value for key, or the result of fn (shared with calls for the same key that arrive meanwhile).
func (c *Memo[T]) Do(key string, fn func() (T, error)) (T, error) {
	c.mu.Lock()
	if e, ok := c.m[key]; ok && time.Since(e.at) < c.ttl {
		c.mu.Unlock()
		return e.v, nil
	}
	if call, ok := c.busy[key]; ok {
		c.mu.Unlock()
		<-call.done
		return call.v, call.err
	}
	call := &memoCall[T]{done: make(chan struct{})}
	c.busy[key] = call
	c.mu.Unlock()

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
	return call.v, call.err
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
		if time.Since(e.at) >= c.ttl {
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
