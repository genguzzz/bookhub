package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strings"

	"bookhub/internal/filecache"
)

// coverCache is the disk copy of the cover images proxied for online sources (data/cache/covers). The key is the
// signed ref, which names exactly one image, so a hit is always that image; the content type is kept in the file
// name's extension. Least recently used covers go when the folder exceeds its limit.
const coverCacheMB = 512

var coverTypes = map[string]string{
	"image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp", "image/gif": ".gif", "image/avif": ".avif",
}

type covers struct{ c *filecache.Cache }

func (s *Server) coverCache() *covers {
	s.coverOnce.Do(func() {
		s.covers = &covers{c: filecache.New(s.Cfg.Path("cache", "covers"), coverCacheMB<<20)}
	})
	return s.covers
}

func coverKey(sourceID, ref string) string {
	sum := sha256.Sum256([]byte(sourceID + "\x00" + ref))
	return hex.EncodeToString(sum[:])
}

// get returns the cached file and its content type.
func (v *covers) get(sourceID, ref string) (string, string, bool) {
	key := coverKey(sourceID, ref)
	for ct, ext := range coverTypes {
		if p, ok := v.c.Get(key, "cover"+ext); ok {
			return p, ct, true
		}
	}
	return "", "", false
}

// put stores one cover; an image type it does not know is not cached (it is still served).
func (v *covers) put(sourceID, ref, ctype string, body []byte) {
	ext, ok := coverTypes[strings.ToLower(strings.TrimSpace(strings.SplitN(ctype, ";", 2)[0]))]
	if !ok || len(body) == 0 {
		return
	}
	v.c.Fill(context.Background(), coverKey(sourceID, ref), "cover"+ext, int64(len(body)), func(_ context.Context, w io.Writer) (int64, error) {
		n, err := w.Write(body)
		return int64(n), err
	})
}
