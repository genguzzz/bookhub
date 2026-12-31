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

	"bookhub/internal/sso"
)

type Config struct {
	Listen       string   // BOOKHUB_LISTEN
	DataDir      string   // BOOKHUB_DATA_DIR (absolute after Load)
	BaseURL      string   // BOOKHUB_BASE_URL
	LibraryRoots []string // BOOKHUB_LIBRARY_ROOTS (colon-separated allowlist; empty = anywhere)
	LogLevel     string   // BOOKHUB_LOG_LEVEL debug|info|warn
	DefaultQuota int      // BOOKHUB_DEFAULT_QUOTA: book quota (works) of new non-admin users, default 200 (docs/MULTIUSER.md)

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

	// Magnet source (docs/SOURCES.md "prowlarr"): search through Prowlarr, download on a qBittorrent on this host, take
	// the finished files from the folder it saves into.
	ProwlarrURL        string // BOOKHUB_PROWLARR_URL: Prowlarr base URL (an internal address is fine)
	ProwlarrAPIKey     string // BOOKHUB_PROWLARR_API_KEY (secret)
	ProwlarrAPIKeyFile string // BOOKHUB_PROWLARR_API_KEY_FILE: file with the key (bare, KEY=VALUE or Prowlarr's config.xml), read at use time
	QBURL              string // BOOKHUB_QB_URL: qBittorrent WebUI base URL
	QBUser             string // BOOKHUB_QB_USER
	QBPassword         string // BOOKHUB_QB_PASSWORD (secret)
	QBCategory         string // BOOKHUB_QB_CATEGORY: category of bookhub's torrents, default bookhub
	QBSavePath         string // BOOKHUB_QB_SAVE_PATH: folder bookhub's torrents save into, as qBittorrent sees it (in its container)
	QBLocalPath        string // BOOKHUB_QB_LOCAL_PATH: the same folder as this server sees it (default BOOKHUB_QB_SAVE_PATH)
	QBKeep             bool   // BOOKHUB_QB_KEEP: keep torrent and files on the downloader after import (default: remove)
	QBStallMinutes     int    // BOOKHUB_QB_STALL_MINUTES: fail a download without progress for this long, default 30
	QBMetadataMinutes  int    // BOOKHUB_QB_METADATA_MINUTES: fail a magnet whose file list did not arrive in time, default 10

	// Metadata providers.
	GoogleBooksKey string // GOOGLE_BOOKS_KEY (optional, secret)
	HardcoverToken string // HARDCOVER_TOKEN (optional, secret)
	NeoDBToken     string // NEODB_TOKEN (optional, secret)

	// AI assistant (docs/AI.md): the model runs in agentd, the host's shared Claude Agent SDK runtime.
	AgentdURL   string // AGENTD_URL, default http://127.0.0.1:8795
	AgentdToken string // AGENTD_TOKEN: this app's tenant token (secret); empty = assistant off
	AIMCPBase   string // AI_MCP_BASE: URL agentd's CLI uses for our per-turn tools, default http://<BOOKHUB_LISTEN>/internal/mcp/
	AIModel     string // AI_MODEL, default sonnet (a line; agentd runs its newest version)
	AIEffort    string // AI_EFFORT off|low|medium|high, default medium
	AIWebSearch bool   // AI_WEB_SEARCH (0 = off), default on

	// Single sign-on (optional): one account signs in through an OpenID Connect provider as well.
	SSO     sso.Config // BOOKHUB_SSO_ISSUER, _CLIENT_ID, _CLIENT_SECRET (secret), _OWNER (subject), _NAME, _FRESH
	SSOUser string     // BOOKHUB_SSO_USER: the account it signs in to, default the first admin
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

		AgentdURL:   strings.TrimRight(get("AGENTD_URL", "http://127.0.0.1:8795"), "/"),
		AgentdToken: get("AGENTD_TOKEN", ""),
		AIModel:     get("AI_MODEL", ""),
		AIEffort:    get("AI_EFFORT", ""),
		AIWebSearch: get("AI_WEB_SEARCH", "1") != "0",

		SSO:     sso.FromEnv(func(k string) string { return get(k, "") }, "BOOKHUB_"),
		SSOUser: get("BOOKHUB_SSO_USER", ""),

		OpenListURL:       strings.TrimRight(get("OPENLIST_URL", ""), "/"),
		OpenListPublicURL: strings.TrimRight(get("OPENLIST_PUBLIC_URL", ""), "/"),
		OpenListToken:     get("OPENLIST_TOKEN", ""),
		OpenListTokenFile: get("OPENLIST_TOKEN_FILE", ""),

		ProwlarrURL:        strings.TrimRight(get("BOOKHUB_PROWLARR_URL", ""), "/"),
		ProwlarrAPIKey:     get("BOOKHUB_PROWLARR_API_KEY", ""),
		ProwlarrAPIKeyFile: get("BOOKHUB_PROWLARR_API_KEY_FILE", ""),
		QBURL:              strings.TrimRight(get("BOOKHUB_QB_URL", ""), "/"),
		QBUser:             get("BOOKHUB_QB_USER", ""),
		QBPassword:         get("BOOKHUB_QB_PASSWORD", ""),
		QBCategory:         get("BOOKHUB_QB_CATEGORY", "bookhub"),
		QBSavePath:         strings.TrimRight(get("BOOKHUB_QB_SAVE_PATH", ""), "/"),
	}
	c.QBLocalPath = strings.TrimRight(get("BOOKHUB_QB_LOCAL_PATH", c.QBSavePath), "/")
	switch v := strings.ToLower(strings.TrimSpace(get("BOOKHUB_QB_KEEP", ""))); v {
	case "", "0", "false", "no":
	case "1", "true", "yes":
		c.QBKeep = true
	default:
		return nil, fmt.Errorf("BOOKHUB_QB_KEEP: %q is not true/false", v)
	}
	for _, n := range []struct {
		key string
		dst *int
		def int
	}{{"BOOKHUB_QB_STALL_MINUTES", &c.QBStallMinutes, 30}, {"BOOKHUB_QB_METADATA_MINUTES", &c.QBMetadataMinutes, 10}} {
		*n.dst = n.def
		if v := strings.TrimSpace(get(n.key, "")); v != "" {
			x, err := strconv.Atoi(v)
			if err != nil || x <= 0 {
				return nil, fmt.Errorf("%s: %q is not a number of minutes", n.key, v)
			}
			*n.dst = x
		}
	}
	c.AIMCPBase = get("AI_MCP_BASE", "")
	if c.AIMCPBase == "" {
		c.AIMCPBase = "http://" + loopbackAddr(c.Listen) + "/internal/mcp/"
	}
	c.AIMCPBase = strings.TrimRight(c.AIMCPBase, "/") + "/"
	c.DefaultQuota = 200
	if v := strings.TrimSpace(get("BOOKHUB_DEFAULT_QUOTA", "")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("BOOKHUB_DEFAULT_QUOTA: %q is not a number of works", v)
		}
		c.DefaultQuota = n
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

// TorrentMissing names the downloader settings of the magnet source that are not set ("" = downloads can run).
func (c *Config) TorrentMissing() string {
	var miss []string
	for _, k := range []struct{ name, v string }{{"BOOKHUB_QB_URL", c.QBURL}, {"BOOKHUB_QB_SAVE_PATH", c.QBSavePath},
		{"BOOKHUB_QB_LOCAL_PATH", c.QBLocalPath}} {
		if k.v == "" {
			miss = append(miss, k.name)
		}
	}
	return strings.Join(miss, "、")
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

// loopbackAddr turns a listen address into one a local client can dial (":8090" / "0.0.0.0:8090" → 127.0.0.1:8090).
func loopbackAddr(listen string) string {
	i := strings.LastIndex(listen, ":")
	if i < 0 {
		return listen
	}
	host, port := listen[:i], listen[i+1:]
	if host == "" || host == "0.0.0.0" || host == "[::]" || host == "::" {
		host = "127.0.0.1"
	}
	return host + ":" + port
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
