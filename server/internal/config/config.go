// Package config loads server configuration from the environment, optionally from an env file.
// This file is the single list of configuration keys (docs/DESIGN.md §2 summarises them).
package config

import (
	"bufio"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Config struct {
	Listen       string   // BOOKHUB_LISTEN
	DataDir      string   // BOOKHUB_DATA_DIR (absolute after Load)
	BaseURL      string   // BOOKHUB_BASE_URL
	LibraryRoots []string // BOOKHUB_LIBRARY_ROOTS (colon-separated allowlist; empty = anywhere)
	LogLevel     string   // BOOKHUB_LOG_LEVEL debug|info|warn

	// Outbound network. Proxy is the default for sources and metadata providers;
	// SourceProxy overrides it per source id ("direct" = no proxy).
	Proxy       string            // BOOKHUB_PROXY, default from HTTPS_PROXY / HTTP_PROXY
	NoProxy     string            // NO_PROXY
	SourceProxy map[string]string // BOOKHUB_SOURCE_PROXY "zlib=socks5://…,mangadex=direct"

	FlareSolverrURL string // FLARESOLVERR_URL
	// SolverCommand (dev only) replaces FlareSolverr with a local command that solves a challenge page and
	// prints cookies + User-Agent as JSON (docs/SOURCES.md "Shared infrastructure"). Added by the sources builder.
	SolverCommand string // BOOKHUB_SOLVER_COMMAND

	// Sources. Credentials are read from ZLIB_ENV_FILE / ZLIB_POOL_FILE at use time by the zlib source; never stored here.
	ZlibEnvFile     string   // ZLIB_ENV_FILE
	ZlibPoolFile    string   // ZLIB_POOL_FILE: JSON {"accounts":[{"email","password"}]}, download quota rotates over them
	ZlibMirrors     []string // ZLIB_MIRRORS
	AnnasMirrors    []string // ANNAS_MIRRORS
	LibgenMirrors   []string // LIBGEN_MIRRORS
	AnnasArchiveKey string   // ANNAS_ARCHIVE_KEY (secret)

	// Remote storage for libraries with storage "openlist" (docs/DESIGN.md §5 "Storage").
	OpenListURL       string // OPENLIST_URL: API base the server uses (internal address is fine)
	OpenListPublicURL string // OPENLIST_PUBLIC_URL: base of the signed /d/ links handed to clients (default OPENLIST_URL)
	OpenListToken     string // OPENLIST_TOKEN (secret)
	OpenListTokenFile string // OPENLIST_TOKEN_FILE: file holding the token (bare or OPENLIST_TOKEN=…), read at use time
	FileCacheMB       int    // BOOKHUB_FILE_CACHE_MB: local copies of remote book files (data/cache/files), default 2048

	// Metadata providers.
	GoogleBooksKey string // GOOGLE_BOOKS_KEY (optional, secret)
	HardcoverToken string // HARDCOVER_TOKEN (optional, secret)
	NeoDBToken     string // NEODB_TOKEN (optional, secret)
}

// Load reads BOOKHUB_ENV_FILE (default ./.env, missing is fine) and then the real environment,
// which wins over the file.
func Load() (*Config, error) {
	envFile := os.Getenv("BOOKHUB_ENV_FILE")
	explicit := envFile != ""
	if !explicit {
		envFile = ".env"
	}
	fileVals, err := ReadEnvFile(envFile)
	if err != nil && (explicit || !os.IsNotExist(err)) {
		return nil, fmt.Errorf("env file %s: %w", envFile, err)
	}
	get := func(k, def string) string {
		if v, ok := os.LookupEnv(k); ok {
			return v
		}
		if v, ok := fileVals[k]; ok {
			return v
		}
		return def
	}

	c := &Config{
		Listen:          get("BOOKHUB_LISTEN", "127.0.0.1:8090"),
		DataDir:         get("BOOKHUB_DATA_DIR", "./data"),
		BaseURL:         strings.TrimRight(get("BOOKHUB_BASE_URL", "http://127.0.0.1:8090"), "/"),
		LibraryRoots:    splitList(get("BOOKHUB_LIBRARY_ROOTS", ""), ":"),
		LogLevel:        get("BOOKHUB_LOG_LEVEL", "info"),
		Proxy:           get("BOOKHUB_PROXY", firstNonEmpty(get("HTTPS_PROXY", ""), get("https_proxy", ""), get("HTTP_PROXY", ""), get("http_proxy", ""))),
		NoProxy:         firstNonEmpty(get("NO_PROXY", ""), get("no_proxy", "")),
		SourceProxy:     parseMap(get("BOOKHUB_SOURCE_PROXY", "")),
		FlareSolverrURL: strings.TrimRight(get("FLARESOLVERR_URL", ""), "/"),
		SolverCommand:   get("BOOKHUB_SOLVER_COMMAND", ""),
		ZlibEnvFile:     get("ZLIB_ENV_FILE", ""),
		ZlibPoolFile:    get("ZLIB_POOL_FILE", ""),
		ZlibMirrors:     splitList(get("ZLIB_MIRRORS", ""), ","),
		AnnasMirrors:    splitList(get("ANNAS_MIRRORS", ""), ","),
		LibgenMirrors:   splitList(get("LIBGEN_MIRRORS", ""), ","),
		AnnasArchiveKey: get("ANNAS_ARCHIVE_KEY", ""),
		GoogleBooksKey:  get("GOOGLE_BOOKS_KEY", ""),
		HardcoverToken:  get("HARDCOVER_TOKEN", ""),
		NeoDBToken:      get("NEODB_TOKEN", ""),

		OpenListURL:       strings.TrimRight(get("OPENLIST_URL", ""), "/"),
		OpenListPublicURL: strings.TrimRight(get("OPENLIST_PUBLIC_URL", ""), "/"),
		OpenListToken:     get("OPENLIST_TOKEN", ""),
		OpenListTokenFile: get("OPENLIST_TOKEN_FILE", ""),
	}
	c.FileCacheMB = 2048
	if v := strings.TrimSpace(get("BOOKHUB_FILE_CACHE_MB", "")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("BOOKHUB_FILE_CACHE_MB: %q is not a number of megabytes", v)
		}
		c.FileCacheMB = n
	}
	abs, err := filepath.Abs(c.DataDir)
	if err != nil {
		return nil, err
	}
	c.DataDir = abs
	return c, nil
}

// Path joins elements under the data dir.
func (c *Config) Path(elem ...string) string {
	return filepath.Join(append([]string{c.DataDir}, elem...)...)
}

// ProxyFunc returns the proxy function for outbound requests of a source or provider id
// (empty id = default). Every outbound http.Client must use it (directly or via sources/httpx).
func (c *Config) ProxyFunc(id string) func(*http.Request) (*url.URL, error) {
	raw := c.Proxy
	if v, ok := c.SourceProxy[id]; ok && id != "" {
		raw = v
	}
	if raw == "" || raw == "direct" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return func(*http.Request) (*url.URL, error) {
			return nil, fmt.Errorf("invalid proxy %q for %s: %w", raw, id, err)
		}
	}
	noProxy := splitList(c.NoProxy, ",")
	return func(r *http.Request) (*url.URL, error) {
		host := r.URL.Hostname()
		for _, np := range noProxy {
			np = strings.TrimPrefix(np, ".")
			if host == np || strings.HasSuffix(host, "."+np) {
				return nil, nil
			}
		}
		return u, nil
	}
}

// ProxyURL is the proxy URL string for an id ("" = direct). Used by clients that take a URL
// (tls-client, FlareSolverr's proxy field).
func (c *Config) ProxyURL(id string) string {
	raw := c.Proxy
	if v, ok := c.SourceProxy[id]; ok && id != "" {
		raw = v
	}
	if raw == "direct" {
		return ""
	}
	return raw
}

// ReadEnvFile parses KEY=VALUE lines (# comments, optional quotes, optional "export ").
func ReadEnvFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return map[string]string{}, err
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			v = v[1 : len(v)-1]
		}
		out[strings.TrimSpace(k)] = v
	}
	return out, sc.Err()
}

func splitList(s, sep string) []string {
	var out []string
	for _, p := range strings.Split(s, sep) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parseMap(s string) map[string]string {
	out := map[string]string{}
	for _, p := range splitList(s, ",") {
		if k, v, ok := strings.Cut(p, "="); ok {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
