// Package updates is the self-hosted Expo Updates (protocol v1) server for the iPhone app's over-the-air
// JS updates (docs/DEV.md "App OTA"). Layout: <data>/updates/<runtimeVersion>/<updateId>/{update.json, the
// `expo export` files}. An update directory is never modified after it is stored, so assets are immutable.
//
//	GET  /updates/manifest                     (public: expo-updates sends no credentials) → multipart manifest or 204
//	GET  /updates/assets/{rv}/{id}/{path...}   (public) the bundle and assets of a stored update
//	POST /api/admin/updates                    (admin) multipart: bundle (.tar.gz of `expo export` + expoConfig.json),
//	                                           runtimeVersion, message, commit → stored update
//	GET  /api/admin/updates?runtimeVersion=    (admin) stored updates, newest first
package updates

import (
	"archive/tar"
	"compress/gzip"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"bookhub/internal/logx"
	"bookhub/internal/model"
)

var log = logx.Logger("updates")

var safe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

const maxBundle = 200 << 20 // 200 MiB unpacked

type asset struct {
	Hash          string `json:"hash"`
	Key           string `json:"key"`
	ContentType   string `json:"contentType"`
	FileExtension string `json:"fileExtension,omitempty"`
	URL           string `json:"url"`
}

type manifest struct {
	ID             string            `json:"id"`
	CreatedAt      string            `json:"createdAt"`
	RuntimeVersion string            `json:"runtimeVersion"`
	LaunchAsset    asset             `json:"launchAsset"`
	Assets         []asset           `json:"assets"`
	Metadata       map[string]string `json:"metadata"`
	Extra          map[string]any    `json:"extra"`
}

// Update is one stored update.
type Update struct {
	ID             string              `json:"id"`
	CreatedAt      string              `json:"createdAt"`
	RuntimeVersion string              `json:"runtimeVersion"`
	Message        string              `json:"message"`
	Commit         string              `json:"commit"`
	Manifests      map[string]manifest `json:"manifests,omitempty"` // by platform
}

// Store keeps updates under dir; baseURL is the server's public URL (asset URLs in manifests).
type Store struct {
	dir     string
	baseURL string
}

func New(dir, baseURL string) *Store {
	return &Store{dir: dir, baseURL: strings.TrimRight(baseURL, "/")}
}

// List returns the stored updates of a runtime version, newest first.
func (s *Store) List(rv string) ([]Update, error) {
	if !safe.MatchString(rv) {
		return []Update{}, nil
	}
	ents, err := os.ReadDir(filepath.Join(s.dir, rv))
	if errors.Is(err, os.ErrNotExist) {
		return []Update{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Update{}
	for _, e := range ents {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(s.dir, rv, e.Name(), "update.json"))
		if err != nil {
			continue // incomplete directory
		}
		var u Update
		if json.Unmarshal(b, &u) == nil {
			out = append(out, u)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out, nil
}

// ServeManifest is GET /updates/manifest (Expo Updates protocol v1).
func (s *Store) ServeManifest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("expo-protocol-version", "1")
	w.Header().Set("expo-sfv-version", "0")
	w.Header().Set("Cache-Control", "private, max-age=0")
	platform := r.Header.Get("expo-platform")
	rv := r.Header.Get("expo-runtime-version")
	if platform != "ios" && platform != "android" {
		http.Error(w, "bad expo-platform", http.StatusBadRequest)
		return
	}
	if v := r.Header.Get("expo-protocol-version"); v != "" && v != "1" {
		http.Error(w, "protocol v1 only", http.StatusNotAcceptable)
		return
	}
	list, err := s.List(rv)
	if err != nil {
		log.Error("updates not listed", "runtime", rv, "err", err)
		http.Error(w, "updates unavailable", http.StatusInternalServerError)
		return
	}
	var latest *manifest
	for _, u := range list {
		if m, ok := u.Manifests[platform]; ok {
			latest = &m
			break
		}
	}
	current := r.Header.Get("expo-current-update-id")
	log.Info("updates manifest", "platform", platform, "runtime", rv, "current", current, "served", func() string {
		if latest == nil || latest.ID == current {
			return ""
		}
		return latest.ID
	}())
	if latest == nil || latest.ID == current {
		w.WriteHeader(http.StatusNoContent) // nothing newer for this binary
		return
	}
	body, _ := json.Marshal(latest)
	accept := r.Header.Get("Accept")
	if !strings.Contains(accept, "multipart/mixed") && regexp.MustCompile(`application/(expo\+)?json`).MatchString(accept) {
		w.Header().Set("Content-Type", "application/expo+json")
		w.Write(body)
		return
	}
	boundary := "bookhub-" + randHex(8)
	w.Header().Set("Content-Type", "multipart/mixed; boundary="+boundary)
	fmt.Fprintf(w, "--%s\r\ncontent-disposition: form-data; name=\"manifest\"\r\ncontent-type: application/json; charset=utf-8\r\n\r\n%s\r\n--%s--\r\n", boundary, body, boundary)
}

// ServeAssets is GET /updates/assets/* (mount with StripPrefix("/updates/assets")).
func (s *Store) ServeAssets() http.Handler {
	fs := http.FileServer(http.Dir(s.dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := path.Clean("/" + r.URL.Path)
		if strings.Contains(p, "/.") || strings.HasSuffix(p, "/update.json") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		r.URL.Path = p
		fs.ServeHTTP(w, r)
	})
}

// Store unpacks a .tar.gz of `expo export` output (metadata.json at its root, optional expoConfig.json) as a
// new update of runtime version rv.
func (s *Store) Store(bundle io.Reader, rv, message, commit string) (*Update, error) {
	if !safe.MatchString(rv) {
		return nil, model.Errorf(model.CodeBadRequest, "runtimeVersion 不合法")
	}
	id := uuid()
	tmp := filepath.Join(s.dir, ".incoming-"+id)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(tmp)
		}
	}()
	if err := untar(bundle, tmp); err != nil {
		return nil, model.Errorf(model.CodeBadRequest, "更新包无法解开：%v", err)
	}
	var meta struct {
		FileMetadata map[string]struct {
			Bundle string `json:"bundle"`
			Assets []struct {
				Path string `json:"path"`
				Ext  string `json:"ext"`
			} `json:"assets"`
		} `json:"fileMetadata"`
	}
	b, err := os.ReadFile(filepath.Join(tmp, "metadata.json"))
	if err != nil || json.Unmarshal(b, &meta) != nil || len(meta.FileMetadata) == 0 {
		return nil, model.Errorf(model.CodeBadRequest, "更新包里没有可用的 metadata.json")
	}
	var expoConfig any = map[string]any{}
	if b, err := os.ReadFile(filepath.Join(tmp, "expoConfig.json")); err == nil {
		json.Unmarshal(b, &expoConfig)
	}
	created := time.Now().UTC().Format(time.RFC3339Nano)
	base := fmt.Sprintf("%s/updates/assets/%s/%s", s.baseURL, rv, id)
	describe := func(rel string, launch bool, ext string) (asset, error) {
		if !filepath.IsLocal(rel) {
			return asset{}, fmt.Errorf("bad asset path %q", rel)
		}
		data, err := os.ReadFile(filepath.Join(tmp, rel))
		if err != nil {
			return asset{}, err
		}
		sh := sha256.Sum256(data)
		mh := md5.Sum(data)
		a := asset{Hash: base64.RawURLEncoding.EncodeToString(sh[:]), Key: hex.EncodeToString(mh[:]), URL: base + "/" + filepath.ToSlash(rel)}
		if launch {
			a.ContentType = "application/javascript"
		} else {
			a.ContentType = mime.TypeByExtension("." + ext)
			if a.ContentType == "" {
				a.ContentType = "application/octet-stream"
			}
			a.FileExtension = "." + ext
		}
		return a, nil
	}
	u := &Update{ID: id, CreatedAt: created, RuntimeVersion: rv, Message: message, Commit: commit, Manifests: map[string]manifest{}}
	for platform, fm := range meta.FileMetadata {
		launch, err := describe(fm.Bundle, true, "")
		if err != nil {
			return nil, model.Errorf(model.CodeBadRequest, "更新包缺少 %s 的 bundle：%v", platform, err)
		}
		m := manifest{ID: id, CreatedAt: created, RuntimeVersion: rv, LaunchAsset: launch, Assets: []asset{}, Metadata: map[string]string{},
			Extra: map[string]any{"expoClient": expoConfig, "message": message, "commit": commit}}
		for _, a := range fm.Assets {
			d, err := describe(a.Path, false, a.Ext)
			if err != nil {
				return nil, model.Errorf(model.CodeBadRequest, "更新包缺少资源：%v", err)
			}
			m.Assets = append(m.Assets, d)
		}
		u.Manifests[platform] = m
	}
	out, _ := json.Marshal(u)
	if err := os.WriteFile(filepath.Join(tmp, "update.json"), out, 0o644); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(s.dir, rv), 0o755); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, filepath.Join(s.dir, rv, id)); err != nil {
		return nil, err
	}
	ok = true
	log.Info("update stored", "id", id, "runtime", rv, "message", message, "commit", commit)
	return u, nil
}

func untar(r io.Reader, dst string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	var total int64
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(filepath.Clean(h.Name), "./")
		if name == "." {
			continue
		}
		if !filepath.IsLocal(name) {
			return fmt.Errorf("unsafe path %q", h.Name)
		}
		p := filepath.Join(dst, name)
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(p, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			total += h.Size
			if total > maxBundle {
				return errors.New("bundle too large")
			}
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			f, err := os.Create(p)
			if err != nil {
				return err
			}
			_, err = io.Copy(f, io.LimitReader(tr, h.Size))
			f.Close()
			if err != nil {
				return err
			}
		default:
			// links and devices are never part of an export: skipped
		}
	}
}

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func uuid() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
