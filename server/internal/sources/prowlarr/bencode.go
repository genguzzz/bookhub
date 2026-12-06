package prowlarr

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"path"
	"strconv"
	"strings"
)

// TorrentFile is what bookhub needs from a .torrent: name, v1 info-hash and the file list in torrent order (the order
// qBittorrent numbers files by).
type TorrentFile struct {
	Name     string
	InfoHash string // lowercase hex
	Files    []TorrentEntry
}

type TorrentEntry struct {
	Path string // "Folder/sub/book.epub" for multi-file torrents (the torrent name is the first element)
	Size int64
}

var errBencode = errors.New("not a valid .torrent file")

// ParseTorrent reads a bencoded .torrent (BEP 3; v1 or hybrid; pad files of BEP 47 are left out).
func ParseTorrent(b []byte) (*TorrentFile, error) {
	d := &decoder{b: b, infoStart: -1}
	v, err := d.value(0)
	if err != nil {
		return nil, err
	}
	root, ok := v.(map[string]any)
	if !ok || d.infoStart < 0 {
		return nil, errBencode
	}
	info, ok := root["info"].(map[string]any)
	if !ok {
		return nil, errBencode
	}
	sum := sha1.Sum(b[d.infoStart:d.infoEnd])
	t := &TorrentFile{InfoHash: hex.EncodeToString(sum[:])}
	t.Name = str(info["name.utf-8"])
	if t.Name == "" {
		t.Name = str(info["name"])
	}
	if files, ok := info["files"].([]any); ok {
		for _, f := range files {
			fm, ok := f.(map[string]any)
			if !ok {
				return nil, errBencode
			}
			if attr := str(fm["attr"]); strings.Contains(attr, "p") {
				continue // padding file
			}
			parts, _ := fm["path.utf-8"].([]any)
			if len(parts) == 0 {
				parts, _ = fm["path"].([]any)
			}
			segs := []string{t.Name}
			for _, p := range parts {
				segs = append(segs, str(p))
			}
			n, _ := fm["length"].(int64)
			t.Files = append(t.Files, TorrentEntry{Path: path.Join(segs...), Size: n})
		}
	} else {
		n, _ := info["length"].(int64)
		t.Files = []TorrentEntry{{Path: t.Name, Size: n}}
	}
	if t.Name == "" || len(t.Files) == 0 {
		return nil, errBencode
	}
	return t, nil
}

func str(v any) string {
	if b, ok := v.([]byte); ok {
		return string(b)
	}
	return ""
}

type decoder struct {
	b                  []byte
	i                  int
	infoStart, infoEnd int
}

const maxDepth = 64

func (d *decoder) value(depth int) (any, error) {
	if depth > maxDepth || d.i >= len(d.b) {
		return nil, errBencode
	}
	switch c := d.b[d.i]; {
	case c == 'i':
		end := strings.IndexByte(string(d.b[d.i+1:min(len(d.b), d.i+32)]), 'e')
		if end < 0 {
			return nil, errBencode
		}
		n, err := strconv.ParseInt(string(d.b[d.i+1:d.i+1+end]), 10, 64)
		if err != nil {
			return nil, errBencode
		}
		d.i += end + 2
		return n, nil
	case c == 'l':
		d.i++
		var out []any
		for d.i < len(d.b) && d.b[d.i] != 'e' {
			v, err := d.value(depth + 1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		if d.i >= len(d.b) {
			return nil, errBencode
		}
		d.i++
		return out, nil
	case c == 'd':
		d.i++
		out := map[string]any{}
		for d.i < len(d.b) && d.b[d.i] != 'e' {
			k, err := d.bytes()
			if err != nil {
				return nil, err
			}
			start := d.i
			v, err := d.value(depth + 1)
			if err != nil {
				return nil, err
			}
			if depth == 0 && string(k) == "info" {
				d.infoStart, d.infoEnd = start, d.i
			}
			out[string(k)] = v
		}
		if d.i >= len(d.b) {
			return nil, errBencode
		}
		d.i++
		return out, nil
	case c >= '0' && c <= '9':
		return d.bytes()
	}
	return nil, errBencode
}

func (d *decoder) bytes() ([]byte, error) {
	colon := strings.IndexByte(string(d.b[d.i:min(len(d.b), d.i+21)]), ':')
	if colon < 0 {
		return nil, errBencode
	}
	n, err := strconv.Atoi(string(d.b[d.i : d.i+colon]))
	if err != nil || n < 0 || d.i+colon+1+n > len(d.b) {
		return nil, errBencode
	}
	s := d.b[d.i+colon+1 : d.i+colon+1+n]
	d.i += colon + 1 + n
	return s, nil
}
