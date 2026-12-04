// Package filecache is the bounded local copy of book files that live in remote storage (OpenList):
// data/cache/files/<hash>-<file name>. The server reads a file from here to analyse it, serve
// /content and comic pages; a miss fills it from the storage. Least recently used files are removed
// when the total exceeds the limit (BOOKHUB_FILE_CACHE_MB).
package filecache

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type Cache struct {
	dir string
	max int64

	mu    sync.Mutex
	fills map[string]*sync.Mutex
}

func New(dir string, maxBytes int64) *Cache {
	os.MkdirAll(dir, 0o755)
	if stale, _ := filepath.Glob(filepath.Join(dir, ".fill-*")); len(stale) > 0 { // fills cut off by a restart
		for _, p := range stale {
			os.Remove(p)
		}
	}
	return &Cache{dir: dir, max: maxBytes, fills: map[string]*sync.Mutex{}}
}

// Dir is the cache folder.
func (c *Cache) Dir() string { return c.dir }

// path is the cache file of a key; name (the file's base name) keeps the extension so format
// detection works on the copy as on the original.
func (c *Cache) path(key, name string) string {
	h := sha1.Sum([]byte(key))
	name = filepath.Base(name)
	if len(name) > 120 { // keep the end (extension); stay on a UTF-8 boundary
		name = name[len(name)-120:]
		for len(name) > 0 && !utf8.RuneStart(name[0]) {
			name = name[1:]
		}
	}
	return filepath.Join(c.dir, hex.EncodeToString(h[:10])+"-"+name)
}

// Get returns the cached copy and marks it used.
func (c *Cache) Get(key, name string) (string, bool) {
	p := c.path(key, name)
	if _, err := os.Stat(p); err != nil {
		return "", false
	}
	now := time.Now()
	os.Chtimes(p, now, now)
	return p, true
}

func (c *Cache) lock(key string) func() {
	c.mu.Lock()
	l := c.fills[key]
	if l == nil {
		l = &sync.Mutex{}
		c.fills[key] = l
	}
	c.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// Fill returns the cached copy, fetching it once with fetch on a miss (concurrent callers of the
// same key wait for one fetch). want > 0 is the expected size; a different size fails the fill.
func (c *Cache) Fill(ctx context.Context, key, name string, want int64, fetch func(ctx context.Context, w io.Writer) (int64, error)) (string, error) {
	if p, ok := c.Get(key, name); ok {
		return p, nil
	}
	unlock := c.lock(key)
	defer unlock()
	if p, ok := c.Get(key, name); ok {
		return p, nil
	}
	p := c.path(key, name)
	tmp, err := os.CreateTemp(c.dir, ".fill-*")
	if err != nil {
		return "", err
	}
	n, err := fetch(ctx, tmp)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil && want > 0 && n != want {
		err = fmt.Errorf("size mismatch: got %d bytes, want %d", n, want)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	c.evict(p)
	return p, nil
}

// Adopt moves (or copies, across filesystems) a local file into the cache under key.
func (c *Cache) Adopt(key, name, src string) (string, error) {
	p := c.path(key, name)
	if err := os.Rename(src, p); err != nil {
		in, err := os.Open(src)
		if err != nil {
			return "", err
		}
		defer in.Close()
		tmp, err := os.CreateTemp(c.dir, ".fill-*")
		if err != nil {
			return "", err
		}
		if _, err := io.Copy(tmp, in); err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
			return "", err
		}
		tmp.Close()
		if err := os.Rename(tmp.Name(), p); err != nil {
			os.Remove(tmp.Name())
			return "", err
		}
		os.Remove(src)
	}
	now := time.Now()
	os.Chtimes(p, now, now)
	c.evict(p)
	return p, nil
}

// Remove drops a cached copy (file deleted from the storage).
func (c *Cache) Remove(key, name string) { os.Remove(c.path(key, name)) }

// evict removes the least recently used files until the cache fits; keep is never removed.
func (c *Cache) evict(keep string) {
	if c.max <= 0 {
		return
	}
	ents, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}
	type item struct {
		p    string
		size int64
		t    time.Time
	}
	var items []item
	var total int64
	for _, e := range ents {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".fill-") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		items = append(items, item{filepath.Join(c.dir, e.Name()), info.Size(), info.ModTime()})
		total += info.Size()
	}
	if total <= c.max {
		return
	}
	sort.Slice(items, func(i, j int) bool { return items[i].t.Before(items[j].t) })
	for _, it := range items {
		if total <= c.max {
			break
		}
		if it.p == keep {
			continue
		}
		if os.Remove(it.p) == nil {
			total -= it.size
		}
	}
}
