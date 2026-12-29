# 书库 (bookhub) — design

Personal ebook and comic server, managed the way Emby manages video: libraries are folders on disk, the server
scans and watches them, extracts metadata and covers, groups books into series / authors / collections, syncs
reading progress, and can search online sources, download a pick and ingest it into a library.
Clients: the web SPA (served by the server) and the iPhone app. Both read through one reader bundle.

Research behind the decisions: [research/managers.md](research/managers.md) (managers, metadata, Z-Library),
[research/readers.md](research/readers.md) (foliate-js, page curl, comic sources, source plugins).
The HTTP contract is [API.md](API.md); the reader bundle and its host protocol are [READER.md](READER.md).

## 1. Components

```
 web SPA (React, /)  ─┐                       ┌─ libraries on disk  (fsnotify) or in OpenList (115; scanned)
 iPhone app (Expo)  ──┼─ HTTPS /api, SSE ──▶ server (Go, one binary) ─┼─ SQLite (+FTS5)  data/bookhub.db
 KOReader / OPDS app ─┘  /opds, /kosync        │                      ├─ data/covers, data/cache, data/staging
                                               │                      └─ online sources (zlib, annas, libgen, mangadex, opds, prowlarr, venera:*)
 reader bundle ◀─ iframe of /reader/reader.html (web) / WebView of a local file copy (app), postMessage protocol
 iPhone app ── GET /api/files/{id}/link ──▶ signed OpenList /d/ link ──302──▶ storage CDN (book bytes, no server hop)
```

| Dir | What | Built with |
|---|---|---|
| `server/` | API, scanner, watcher, metadata, sources, tasks, OPDS, KOSync, serves web + reader | Go 1.25, `CGO_ENABLED=0`, chi, modernc.org/sqlite |
| `shared/` | `api-types.ts` (every API shape), `api-client.ts` (typed client, one function per endpoint), `reader-protocol.ts` (host ↔ reader messages, settings, locator) | plain TS, no deps; web and reader import via Vite alias `@shared`, the app via Metro `watchFolders` + tsconfig path |
| `reader/` | reader bundle: foliate-js (vendored) for text formats + own comic/PDF viewer + page-turn engine | Vite → `dist/reader.html` (+ lazy `dist/pdf/`) |
| `web/` | SPA: library, book pages, search & download, tasks, settings, reader host | Vite + React + TS |
| `app/` | iPhone app: same features, reader in a WebView | Expo SDK 58, RN 0.88, expo-router |

**How each client gets a book.** The web reader reads `/api/files/{id}/content` from the server (for OpenList files
the server serves its cached copy). The app never loads the reader or the book from the server at open time:

- The reader bundle ships inside every app JS bundle (`app/scripts/sync-reader.sh` → `app/assets/reader`, updated by
  OTA with the JS). `app/src/lib/readerBundle.ts` copies it once per version to `<documents>/bookhub/reader/<ver>/`
  and the WebView loads `reader.html` from there (`file://`).
- Book files live in `<documents>/bookhub/books/<fileId>-<etag>.<fmt>` (`app/src/lib/bookCache.ts`). A missing file
  is downloaded from `GET /api/files/{id}/link`: OpenList files straight from the CDN (`direct`, no auth header),
  local-library files from the server with the Bearer token. An open with a cached copy needs no network; progress,
  annotations and settings are synced after the first page, and the etag is rechecked in the background. Pinned
  books (下载到本机) stay; other copies and comic page sets are evicted oldest-opened first above 2 GB.
- 分享到其他 App (book More sheet) hands the phone copy (downloaded first if missing) to the iOS share sheet
  (`expo-sharing`) as `<cache>/share/<Title - Author>.<fmt>`, so Books, other readers and Files get a readable name.
- The app opens without a login screen. Server address, sign-in and sign-out are in 我的 → 设置 → 账号与服务器; the
  token is kept in the keychain. Signed out, the server tabs show 去设置登录 and the books already on the phone.

The server embeds `server/internal/webui/dist` (web build output) at `/` and `server/internal/webui/reader`
(reader build output) at `/reader/`. In development the web dev server proxies `/api`, `/reader`, `/opds` to
the Go server.

## 2. Configuration and data dir

Config comes from the environment, optionally loaded from an env file (`BOOKHUB_ENV_FILE`, default `./.env`;
real environment wins). Full list in `server/internal/config/config.go` (single source); the important keys:

| Key | Default | Meaning |
|---|---|---|
| `BOOKHUB_LISTEN` | `127.0.0.1:8090` | HTTP listen address (nginx in front on the server host) |
| `BOOKHUB_DATA_DIR` | `./data` | db, covers, cache, staging, inbox, source state |
| `BOOKHUB_BASE_URL` | `http://127.0.0.1:8090` | public URL, used in OPDS links |
| `BOOKHUB_LIBRARY_ROOTS` | empty | colon-separated allowlist of folders libraries may live under (empty = anywhere) |
| `BOOKHUB_DEFAULT_QUOTA` | `200` | book quota (works; a series counts once) of new non-admin users; admins are unlimited ([MULTIUSER.md](MULTIUSER.md)) |
| `BOOKHUB_PROXY` | from `HTTPS_PROXY`/`HTTP_PROXY`/`NO_PROXY` | outbound proxy for sources and metadata |
| `BOOKHUB_SOURCE_PROXY` | empty | per-source override, `zlib=socks5://…,mangadex=direct` |
| `FLARESOLVERR_URL` | empty | optional challenge solver, used only by sources that need one (e.g. Anna's Archive behind DDoS-Guard, if that path is enabled); no source needs it today — Z-Library uses its EAPI |
| `BOOKHUB_SOLVER_COMMAND` | empty | optional, same use as `FLARESOLVERR_URL`: local-development solver command instead of FlareSolverr (`{url}` is replaced; prints JSON cookies + UA); config picks one solver, never both (docs/SOURCES.md) |
| `ZLIB_ENV_FILE` | empty | env file holding `ZLIB_EMAIL`/`ZLIB_PASSWORD` (never copied into the repo or DB) |
| `ZLIB_POOL_FILE` | empty | JSON `{"accounts":[{"email","password"}]}`: more Z-Library accounts; downloads rotate over their daily quotas (docs/SOURCES.md "zlib") |
| `ZLIB_MIRRORS`, `ANNAS_MIRRORS`, `LIBGEN_MIRRORS` | built-in lists | ordered mirror lists, comma-separated |
| `ANNAS_ARCHIVE_KEY` | empty | members key for `fast_download.json` |
| `BOOKHUB_LOG_LEVEL` | `info` | `debug` / `info` / `warn` |
| `OPENLIST_URL` | empty | OpenList API base the server uses for openlist libraries (an internal address is fine) |
| `OPENLIST_PUBLIC_URL` | `OPENLIST_URL` | base of the signed `/d/` links handed to clients (`/api/files/{id}/link`) |
| `OPENLIST_TOKEN` / `OPENLIST_TOKEN_FILE` | empty | OpenList token, or a file holding it (bare or `OPENLIST_TOKEN=…`, read at use time) |
| `BOOKHUB_FILE_CACHE_MB` | `2048` | local copies of remote book files (`data/cache/files`), least recently used removed first |
| `BOOKHUB_PROWLARR_URL`, `BOOKHUB_PROWLARR_API_KEY` / `_FILE` | empty | magnet source: Prowlarr base URL and API key (the file may be Prowlarr's `config.xml`) |
| `BOOKHUB_QB_URL`, `BOOKHUB_QB_USER`, `BOOKHUB_QB_PASSWORD` | empty | qBittorrent WebUI that runs magnet downloads |
| `BOOKHUB_QB_SAVE_PATH`, `BOOKHUB_QB_LOCAL_PATH` | empty / the save path | the folder torrents save into, as qBittorrent sees it and as this server sees it |
| `BOOKHUB_QB_CATEGORY`, `BOOKHUB_QB_KEEP` | `bookhub`, `false` | qBittorrent category; keep torrent and files after import |
| `BOOKHUB_QB_STALL_MINUTES`, `BOOKHUB_QB_METADATA_MINUTES` | `30`, `10` | fail a download without progress / a magnet without file list after this long |
| `AGENTD_URL`, `AGENTD_TOKEN`, `AI_MCP_BASE`, `AI_MODEL`, `AI_EFFORT`, `AI_WEB_SEARCH` | see AI.md | the AI assistant: agentd address and tenant token (secret; empty = assistant off), where agentd reaches our tools, defaults for model / thinking effort / web search |
| `BOOKHUB_SSO_ISSUER`, `_CLIENT_ID`, `_CLIENT_SECRET`, `_OWNER`, `_USER`, `_NAME` | off | single sign-on through an OpenID Connect provider for one account; passwords keep working (`server/.env.example`) |

Data dir layout:

```
data/
  bookhub.db            SQLite (WAL)
  covers/ab/abcdef….jpg  cover originals by content hash; thumbs in covers/thumbs/<w>/…
  cache/                 metadata HTTP cache, page cache, tmp; files/ = copies of remote (OpenList) book files
  staging/<taskId>/      downloads in progress and finished downloads waiting for import
  inbox/                 drop folder (BookDrop): files placed here become ingest items
  sources/<id>/          per-source state: cookies.json (0600), scripts (venera), session files
```

Secrets are never printed: logs say `set, N chars`. `scripts/sample-library.sh` builds `data/sample` (EPUB, PDF,
CBZ, page-image chapters) for offline tests; point two libraries at `data/sample/library-books` and
`data/sample/library-comics`, and the `sample` source serves `data/sample/books` and `data/sample/comics`.

## 3. Data model (SQLite)

Schema is `server/internal/db/migrations/*.sql` (single source; this is the overview).
All ids are `INTEGER PRIMARY KEY`; times are unix seconds in the DB and RFC 3339 UTC in JSON.

- `user(id, name UNIQUE, email UNIQUE NOCASE, password_hash, role[admin|user], book_quota NULL=unlimited, disabled,
  last_seen_at ms, invite_id, created_at)`;
  `token(id, user_id, name, hash UNIQUE, kind[session|api], created_at, last_used_at)` — opaque random tokens,
  only the SHA-256 is stored. `kosync_user(user_id, username UNIQUE, key_hash)` for KOReader.
- Multiple users ([MULTIUSER.md](MULTIUSER.md)): `user_book(user_id, book_id, added_at)` is each user's personal
  library over the shared store; `invite(id, code UNIQUE, note, max_uses, uses, quota, expires_at, disabled,
  created_by, created_at)`; `user_activity(user_id, day)` (days a user was active, for the admin statistics);
  `ingest_item.user_id` = who uploaded or downloaded a pending file (NULL = inbox: admins only).
- `library(id, name, kind[ebook|comic], root_path UNIQUE, watch, naming_pattern, auto_import, created_at, scanned_at,
  storage[local|openlist])`.
- `book(id, library_id, kind[ebook|comic], title, sort_title, subtitle, description, language, publisher,
  published_date, series_id, series_index REAL, unit[book|volume|chapter], volume REAL, cover_id, page_count,
  reading_direction[ltr|rtl], status[ok|missing|error], error_message, locked_fields JSON, added_at, updated_at, deleted_at)`.
  A **book is the work**; it has 1..n `book_file(id, book_id, path UNIQUE, format, size, mtime, partial_md5,
  page_count, analysed_at, status, error_message)` (EPUB + PDF + AZW3 of one title share one book).
  `deleted_at` = in the trash.
- **Works, volumes and chapters** (the model of Kavita's Series → Volume → Chapter and Komga's series-first shelves):
  a `series` is the work; each of its `book`s has a `unit` — `book` (a whole book, e.g. 三体 1 of an ebook series),
  `volume` (a 单行本 / 卷, number = `series_index`) or `chapter` (a 话, number = `series_index`, its volume in
  `volume`). ComicInfo `Number` makes a chapter (with `Volume` as its volume), only `Volume` a volume; without
  ComicInfo the file name decides (第3卷 / Vol.3 → volume, 第12话 / Ch.12 → chapter), else a comic of a series is a
  volume and an ebook a book; an online chapter download is always a chapter. Comic downloads become
  `<library>/<series>/<series> - <index>.cbz` carrying `ComicInfo.xml`. Ebook series use the same table.
  Shelves show works: 最近添加 lists a comic (or a batch of ≥ 2 books of one series) once as its series with
  「新增 N 话/卷/本」; the series page groups chapters under their volume.
- `series_relation(series_id, related_id, kind[sequel|prequel|spin_off|side_story|adaptation|other])` — 续作 / 前作 /
  衍生 / 外传 / 改编 / 相关 between works, stored from both sides (sequel ↔ prequel).
- `series(id, library_id, kind, name, sort_name, original_name, description, status[ongoing|completed|unknown],
  total_count, cover_id, locked_fields)`.
- `person(id, name, sort_name, original_name)` + `book_person(book_id, person_id, role[author|translator|illustrator|editor], position)`.
- `tag(id, name UNIQUE)` + `book_tag`. `collection(id, user_id NULL=shared, name, kind[manual|smart], rule JSON)` +
  `collection_item(collection_id, book_id, series_id, position)`.
- `external_id(entity[book|series|person], entity_id, provider, value)` — isbn, douban, neodb, bangumi, anilist,
  openlibrary, googlebooks, zlib, md5.
- `source_link(entity[book|series], entity_id, source_id, item_id, chapter_id, url, checked_at)` — where an item
  came from; used by the update scanner (new chapters) and to show 来源.
- `cover(id, hash, source[embedded|file|provider|upload|client], width, height, locked)`.
- Per user: `read_progress(user_id, book_id, book_file_id, locator JSON, percentage, finished, device, updated_at)`;
  `annotation(id, user_id, book_id, book_file_id, kind[bookmark|highlight|note], locator JSON, text, note, color,
  created_at, updated_at)`; `reader_settings(user_id, book_id NULL=global, settings JSON, updated_at)`.
- `kosync_progress(user_id, document, progress, percentage, device, device_id, updated_at)` — KOReader's own
  position string; mapped to ours by percentage only (document = KOReader partial MD5 = `book_file.partial_md5`).
- `task(id, kind, status, title, progress JSON, steps JSON, message, error JSON, payload JSON, result JSON,
  user_id, created_at, updated_at, finished_at)`.
- `ingest_item(id, task_id, staging_path, format, size, detected JSON, source JSON, metadata JSON,
  library_id, status[pending|approved|rejected|imported|failed], message, created_at)`.
- `metadata_cache(provider, key, value JSON, fetched_at)`; `source_state(source_id, key, value JSON, updated_at)`.
- Search: `book_fts` FTS5 table, `tokenize='trigram'` (so 三体 matches inside a longer title), one row per book
  (rowid = book id) rewritten by the indexer (`library.Index`) whenever a book, its people, series or tags change:
  title, subtitle, series name, people, tags, publisher, isbn, description and pinyin of title, series and people
  (full + initials, `santi`, `st`). Each query term of 3+ characters is a trigram phrase match (ranked by bm25, title
  weighted highest); shorter terms use `LIKE` on the same columns. `sort_title` / `sort_name` hold a sort key (pinyin
  for Han text, leading English articles dropped, numbering in natural order: 第二卷 after 第一卷, Vol 10 after Vol 9)
  so lists sort alphabetically across scripts. When the key rules change, `sortKeyVersion` makes startup rebuild the
  stored keys once (locked sort keys are kept).

## 4. Format registry

One table in code, `server/internal/formats/formats.go` — nothing else lists formats. Each entry: id, extensions,
MIME, magic-byte check, kind (ebook|comic), reader engine (`foliate` | `comic` | `pdf`), metadata extractor,
cover extractor.

| Format | Magic | Reader | Metadata | Cover |
|---|---|---|---|---|
| epub | ZIP + `mimetype`=application/epub+zip | foliate | OPF | OPF cover / first image |
| mobi, azw3 | `BOOKMOBI` at 60 | foliate | EXTH | EXTH cover |
| fb2 (+ fb2.zip) | `<FictionBook` | foliate | description | binary coverpage |
| cbz | ZIP, images | comic | ComicInfo.xml | first image (or `cover.*`) |
| cbr | `Rar!` | comic (unpacked once into `cache/pages/<file>-<mtime>/raw`, RAR has no random access) | ComicInfo.xml | first image |
| image folder | a folder of page images, comic libraries only | comic | `ComicInfo.xml` in the folder | first image |
| pdf | `%PDF` | pdf (PDF.js) | uncompressed Info dict, page tree `/Count` | rendered by the client (see 9) |
| txt | UTF-8 / UTF-16 / GB18030 text | foliate (server converts to EPUB on read, cached; chapters split on 第…章 / Chapter n headings) | file name (`书名 作者：某人`) | none |

CB7 and DjVu are listed as `unsupported` with a clear message. A file whose content does not match any format (or
cannot be read) still becomes a book with `status=error` and the reason, so the user sees it. RAR support uses the
pure-Go `nwaples/rardecode`.

## 5. Library: scan, watch, ingest

- **Storage** (`library.storage`, fixed at creation; `server/internal/library/storage.go`):
  - `local` — the root is a folder on the server host; files are read in place and watched with fsnotify.
  - `openlist` — the root is an OpenList path (the owner's 115 mount in 302 mode, e.g. `/115/书库/书籍` for ebooks and
    `/115/书库/漫画` for comics); `book_file.path` holds OpenList paths. The server host keeps only the DB, metadata,
    covers and a bounded file cache (`data/cache/files`, `BOOKHUB_FILE_CACHE_MB`, LRU). There is no watch: scans list the
    folder recursively with `fs/list` — on demand (重新扫描 also refreshes OpenList's directory cache), at startup and every
    6 h — import new files and report missing ones. A new or changed remote file (changed = other size; remote mtimes are
    not trusted) is downloaded into the cache once for analysis (format, metadata, embedded cover, page count, partial MD5).
    `/content`, comic pages and OPDS downloads read the cached copy and fill it on a miss (fills slower than 3 s are
    logged). Clients download through `GET /api/files/{id}/link`: a signed public OpenList `/d/` link that redirects to
    the storage CDN (115 links are bound to the User-Agent that asked `/d/`, so the phone follows the redirect itself).
    Ingest uploads with `fs/put` (folders made with `fs/mkdir`), checks the size with `fs/get` and keeps the staging file
    as the cached copy; deleting a book with its files calls `fs/remove`. Image folders are not read from OpenList (a
    scan skips them with a log line; pack them as CBZ). The OpenList client is `server/internal/openlist`; it uses the
    proxy of id `openlist` (`BOOKHUB_SOURCE_PROXY=openlist=direct` to bypass).
  - `bookhub migrate-library --library <id> --to-openlist <path>` (server stopped) uploads every file of a local library,
    verifies each size, then switches `root_path`/`book_file.path`/`storage` in one transaction (book ids, progress,
    annotations and edits stay) and only then deletes the local files. Files already uploaded with the same size are
    skipped, so a failed run can be repeated.

- **Watch**: one fsnotify watcher per library with `watch=1`, registered recursively (new dirs re-registered).
  Events are debounced per folder: the folder is rescanned (recursively) 5 s after its last event, so a copy in
  progress is not analysed half-written. `data/inbox` has its own (non-recursive) watcher.
  If the watcher cannot be set up (too many watches, network mount), the library shows
  `watch_error` with the reason and the 重新扫描 action — no polling replacement.
- **Scan** (one folder or whole library): stat files → new / changed / missing. Moved files are matched by
  `partial_md5` + size so progress and annotations survive. Missing → `book.status=missing`, and when the last
  file of a book is gone the book moves to the trash (`deleted_at`). Purge is an explicit action.
- **Stages** (Komga's split, each a `task` step): scan → analyse (format check, page count, embedded metadata,
  cover) → metadata (providers, only for fields not locked and only when the library setting allows) → index (FTS).
- **Startup**: one reconciliation scan per library, logged as a task. Manual 重新扫描 per library.
  Tasks left `running` by a restart become failed (服务重启，任务已中断, action 重试); queued tasks start again.
  A retried download resumes its `.part` file, and a retry after the import step only redoes 元数据 and 索引.
- **Ingest** — the only way new files enter a library besides the user copying files in:
  1. A file lands in `data/staging/<taskId>/` (download task), `data/inbox/` (drop folder), or arrives by upload.
  2. The format registry checks it by magic bytes; a mismatch fails the task with the detected type.
  3. An `ingest_item` is created with detected metadata (embedded) + source metadata (what the user picked). For a
     download the source item's title and authors win over the file's (a scanned PDF's embedded Title is often
     「封面」); they are applied and locked like user edits. A file the registry does not recognise becomes a
     `failed` item with the reason; 待入库 lists pending and failed items, and a failed one can only be removed.
  4. If the download request had `autoImport` (default true) or the library has `auto_import`, it is approved
     at once; otherwise it waits in 待入库 for the user to confirm the target library and metadata.
  5. Import moves the file to `<library root>/<naming pattern>` (default `{author}/{title}.{ext}` for ebooks,
     `{series}/{series} - {index}.{ext}` for comics; tokens `{author} {title} {series} {index} {ext} {language}`; an
     existing name gets ` (2)`), or next to the book it is another format of (`addAsFormatOf`). Import scans that one
     file right away (the watcher later sees it unchanged), applies the fields the user edited in 待入库 (and locks
     them), stores the full MD5 and records `source_link` (book; plus series for comic chapters).
  - Grouping: in ebook libraries a new file with the same folder and file stem as an existing book's file becomes
    another format of that book; otherwise it is a new book. In comic libraries every file or image folder is one
    book; the series comes from ComicInfo, else from the parent folder name, the index from ComicInfo `Number` or
    the last number in the file name.
  - Duplicates: an ingest item whose MD5 or ISBN is already in a library shows `duplicateOf` and is never
    auto-imported.

## 6. Download pipeline (search → pick → download → import → metadata → index)

```
client: GET /api/sources/{id}/search → GET /api/sources/{id}/items/{itemId} → POST /api/downloads
task (kind=download): steps  download → verify → import → metadata → index
  download   ebook: source.Fetch() returns a Download{Open(ctx, offset)}; tasks streams it into staging,
             resumable by Range, progress over SSE (bytes).
             comic: for each chapter: source.Pages() + FetchPage() into staging/<task>/<chapter>/, then pack
             a CBZ with ComicInfo.xml (series, number, title, writer, web, source ids). Progress = pages.
  verify     format registry magic check
  import     ingest_item → approved → moved into the library (section 5)
  metadata   empty, unlocked fields are filled from the source item the user picked (description, publisher, year,
             language, tags, authors, cover); online metadata providers are never applied automatically (§8)
  index      scanner + FTS; result.bookIds set; SSE library.changed
```

**Magnet downloads** (BitTorrent sources, `model.TorrentFetcher`; docs/SOURCES.md "prowlarr"). A qBittorrent on the
same host (its own container, WebUI on loopback) downloads into `BOOKHUB_QB_SAVE_PATH`; the server reads the finished
files from the same folder (`BOOKHUB_QB_LOCAL_PATH`). Steps 选种 (done in the client) → 添加到下载器 → 下载 → 取回文件 →
校验 → 入库 → 元数据 → 索引 → 清理:

```
queue      source.Torrent() → .torrent file or magnet; qBittorrent torrents/add (category bookhub, save path)
download   the server polls torrents/info every 5 s (clients still get task.updated over SSE); once the file list is
           known, files outside the pick are set to priority 0 (pick "all" = every file formats.ForLibrary accepts for
           the source's kind); fails after BOOKHUB_QB_METADATA_MINUTES without a file list, after
           BOOKHUB_QB_STALL_MINUTES without progress, or on a downloader error — the torrent stays for 重试
fetch      each picked file copied from BOOKHUB_QB_LOCAL_PATH into staging/<task>/files/<index>/ (paths outside it refused)
verify     format registry per file; files that are not books are skipped and named in the final message
import     every file is its own ingest item: an ebook takes its title and authors from the file (a release title
           names the torrent, not the book); a comic file becomes a volume of one series named after the release
           (group tags and volume ranges dropped), numbered from its name
cleanup    qBittorrent deletes the torrent with its files (BOOKHUB_QB_KEEP=true leaves both); deleting a failed or
           canceled task removes its torrent too
```

State for retries (`hash`, picked files, fetched files) is `staging/<task>/torrent.json`. Magnet tasks do not take one
of the two download slots (they wait on the downloader).

Every failure stops the task with `error {code, message, action}` and a log line. The user gets a toast with the
action (重试 / 重新验证 / 去登录 / 打开设置). There are no automatic retries; `POST /api/tasks/{id}/retry` is
the explicit retry (resumes the partial download).

## 7. Source registry

`server/internal/sources/registry.go` is the only list of sources (native Go sources plus installed Venera scripts
through one adapter). Interfaces are in `server/internal/model/source.go` (shared with core):

- `Source`: `Info()`, `Search(ctx, Query)`, `Detail(ctx, itemID)`.
- `EbookFetcher`: `Fetch(ctx, itemID, variantID) (*Download, error)` — a Variant is one file (format, size, language).
- `ComicFetcher`: `Pages(ctx, itemID, chapterID)`, `FetchPage(ctx, PageRef)`.
- `TorrentFetcher`: `Torrent(ctx, itemID)` → `.torrent` bytes or a magnet + info-hash (magnet downloads, §6).
- Optional: `Explorer` (sections / rankings), `StatusReporter` (state + detail rows shown in the UI),
  `Configurable` (settings form, secrets masked), `Actioner` (named actions such as `verify`, `login`, `logout`).

Sources: `zlib` (EAPI — `/eapi/user/login`, `/eapi/book/search`, `/eapi/book/{id}/{hash}/file` — through a tls-client
Chrome fingerprint; no challenge solver), `annas`,
`libgen` (mirror lists, MD5 as the join key), `mangadex`, `opds` (any OPDS feed incl. Komga/Kavita), `prowlarr` /
`prowlarr-comic` (BitTorrent through Prowlarr, downloads on qBittorrent, §6), `venera:<id>`
(Venera JS sources run in goja, one VM per source, deadlines, no file/process access). Shared infrastructure in
`server/internal/sources/`: `httpx` (proxy-aware clients from config), `solver` (optional FlareSolverr or
solver command, for sources behind a JS challenge), `cookiestore` (per-source file, 0600). Parser tests run on saved
fixtures in `testdata/`; live checks are opt-in (`-tags live`). Details live in `docs/SOURCES.md` (sources builder).

Item, variant and chapter ids are opaque, URL-safe strings (`[A-Za-z0-9._~-]`, sources base64url-encode
anything else). A `sample` source serves `data/sample` so the whole pipeline is testable offline.

### Source item page (app and web, the same interaction)

Reading comes first, as in Mihon / Kavita. Comics (`caps.pages`): the main button is 开始阅读 · 第 1 话, or 继续阅读 ·
<chapter> for the chapter last opened on this device (`bookhub.readMarks`, device-local: online chapters have no
server progress); a tap on a chapter reads it — online, or its library copy once downloaded; rows mark 已下载 and 上次读到.
下载 is the secondary button: a sheet / dialog with the target library, 下载后直接入库, 下载全部未下载 and 选择章节下载;
selecting (also by a long press in the app) shows a bar with 已选 N 话 · 存到 · 下载. Ebooks (no online reading) list
their versions, each with 下载, above the same target settings.

## 8. Metadata providers

`server/internal/metadata/registry.go` lists providers; each has `Search`, `Get`, kinds, languages, rate limit,
needs-key. Results cached in `metadata_cache`. Order per kind and language (configurable per library):

Implemented providers (registry order): 豆瓣读书 (`douban`, zh only: `subject_suggest` + subject page, 1 req/s),
Open Library, Google Books (`GOOGLE_BOOKS_KEY` optional; without it Google answers 429 quickly), Bangumi
(`POST api.bgm.tv/v0/search/subjects`, type 1 = books incl. manga; offered for comics and ebooks), AniList (comics,
GraphQL). NeoDB, Hardcover and MangaUpdates are not built (their config keys exist for later).

- Which providers answer: those of the book's kind, language-specific ones first (douban for `zh`); comics are
  searched by series name. Results are scored 0..1 (ISBN equality = 1, else title bigram similarity with an author
  bonus) and sorted.
- Matching is manual: `metadata/search` lists candidates per provider, `metadata/apply` copies the chosen fields,
  locks them and records the provider id in `external_id`. Search results are cached 1 day, details 30 days
  (`metadata_cache`). `POST /books/{id}/refresh` re-reads the book's files only.

A provider failure is returned per provider in the candidates response (`豆瓣：未能获取（403）`) with a retry; it
never silently falls through. Field locks: any field the user edits is added to `locked_fields` and never overwritten.
Known limit: douban's image CDN refuses plain requests (HTTP 418), so applying a douban cover fails with that error;
untick 封面 or use another provider's cover.

### Index (genres, automatic match, authors)

Open sources compared (2026-12): 豆瓣读书 (best for Chinese books: members' tags, rating, intro; no API, its author pages
are behind a challenge from servers), Open Library (CC0 works / authors / subjects, dumps; Western books), Google Books
(categories), Wikidata + Wikipedia (CC0 / CC BY-SA: authors' life dates, photos, bios and dated works, multilingual),
NeoDB (open-source 豆瓣-style catalog with an API, token needed — not built), Bangumi / AniList (comics). The same split
as Calibre (book metadata from providers into the DB) plus Audiobookshelf / Kavita (author pages, genres separate from
tags):

- **Genres** are a fixed list in `server/internal/metadata/genres.go` (the only list): each genre names its kinds and the
  tag keywords that map to it (Chinese, traditional and English). `book_genre` is rebuilt from the book's tags plus its
  series' tags by every tag write (`setTags`, series edits), so genres are never edited directly. `GET /api/genres`
  feeds the 书库 分类 filter.
- **Automatic match** (`library/enrich.go`): the 元数据 step of a download or an import searches the providers for the
  book's language (ISBN first: 豆瓣 `/isbn/{isbn}/`), takes the best candidate scoring ≥ 0.8 (ISBN = 1), and fills only
  empty, unlocked fields (description, publisher, date, ISBN, language, cover — not 豆瓣's, its CDN answers 418 —
  rating) and adds the provider's tags (豆瓣: the `criteria` member tags without shelf words). Nothing is locked, so a
  manual 匹配元数据 still applies. `book.enriched_at` marks the attempt; after startup the books never tried are
  matched one by one, and every book's genres are re-derived (the list changes between versions).
- **Authors** (`metadata/people.go`, `library.PersonProfile`): the first visit of a person page looks the name up on
  Wikidata (a human, a writing/drawing occupation preferred), takes birth/death, the zh Wikipedia summary (simplified)
  or en, a photo (stored in `data/covers/people/`) and the dated works (P50/P170; editions, translations and single
  volumes left out). Stored on `person` (`info_at`); found profiles are refreshed after 90 days, misses after 7.

## 9. Covers

Covers are stored by content hash in `data/covers`, thumbnails generated on demand (pure Go `x/image/draw`,
JPEG) at fixed widths (160, 320, 640; other widths are refused) and cached in `data/covers/thumbs/<w>/`. Comic pages
resized with `?w=` are cached in `data/cache/pages/`. The cover's average colour is stored for placeholders. Sources: embedded > file next to the book (`cover.jpg`) > provider > upload.
PDF covers cannot be rendered in pure Go: the reader renders page 1 with PDF.js when a PDF without cover is
opened and emits `cover`; the host uploads it with `PUT /api/books/{id}/cover` (`source=client`). Until then the
UI shows a generated placeholder (title on a tinted card).

## 10. Reading progress and sync

- One locator JSON for every reader (defined once in `shared/reader-protocol.ts`, explained in READER.md):
  `{type:"cfi", cfi, href?, fraction}` for reflowable text, `{type:"page", page, pages, fraction}` for comic/PDF.
- `PUT /api/books/{id}/progress` is last-writer-wins by the client's `updatedAt`. When a book is opened and the
  server copy is newer and differs by more than one page, the reader asks 「已在另一台设备读到 x%，是否跳转」 —
  it never jumps silently. Other devices learn about changes through the `progress.updated` SSE event.
- KOReader: `/kosync/*` implements the kosync protocol; positions are stored as-is and exposed to our clients only
  as a percentage hint.

## 11. Auth

Users with roles `admin` / `user`. First run: `POST /api/auth/setup` creates the admin (only while no user
exists). Others register with email + password + an invite code, or are created in the admin console; login takes
the name or the email; a disabled account cannot log in and loses its tokens. Login returns an opaque token (`kind=session`, named after the device); the web also gets it as an
HttpOnly cookie `bookhub_token` so `<img>`/`EventSource`/iframe requests work. The app sends
`Authorization: Bearer`. API tokens (`kind=api`) are for OPDS readers and scripts. OPDS accepts HTTP Basic
(username + password or username + API token). KOSync uses its own `x-auth-user`/`x-auth-key` with a separate
KOReader password. Admin-only: libraries, sources settings and actions, users and invites, trash and deleting books.
Each user sees only their personal library (`user_book`, [MULTIUSER.md](MULTIUSER.md)): every list, search and
detail route filters by it and book, file and cover routes answer 404 outside it — admins included, except on admin
routes. A folder scan or the inbox adds new books to every admin's library; an upload, an approved ingest item or a
download to the library of the user who started it. "Recently added" on the home screen is by the time a book joined
the user's library. Tasks and pending ingest items are the starting user's (admins see all). Progress, annotations,
collections (a shared list shows each user their own books of it) and settings are per user.

## 12. Events (SSE)

`GET /api/events` — one stream per client, `data: <json>` lines, `: ping` every 20 s, `id:` = sequence number,
`Last-Event-ID` replays up to 500 recent events. Types: `task.updated`, `task.removed`, `library.changed`,
`library.scan`, `ingest.changed`, `progress.updated`, `source.status`. Clients refetch what an event names;
they never poll for task progress. Exact shapes in API.md. Each event has an audience (`tasks.Audience`): events
naming books go only to users who have them (`library.changed` carries each user only their ids; admins get every
event), task events to the task's user and the admins, `ingest.changed` to the admins and the item's user.

## 13. OPDS and KOSync

- OPDS 1.2 at `/opds` (navigation: 继续阅读, 最近添加, libraries, series, authors; acquisition feeds with
  pagination; OpenSearch at `/opds/search.xml`; PSE page streaming for comics). Basic auth.
- KOSync at `/kosync` (`/users/auth`, `/syncs/progress`). User creation through KOReader is disabled; the
  KOReader account is set in 书库 settings.

## 14. Logging

Server logs through `log/slog` with a module attribute (`logger("scan")`). Every failure that reaches a user
leaves one log line with what failed and why; repeats are collapsed; secrets never appear.

## 15. Share links

A share opens one book, one series (the whole work, every volume and chapter) or one 书单 to anyone with the link, without an account (pattern of OpenList/AList and
cloud-drive shares: random token, optional password, expiry, revocable, a view counter).

- Table `share`: token (16 base62 chars), kind `book | series | collection`, target, owner, `allow_download`,
  bcrypt `password_hash`, `expires_at` (null = never), views, last view. Revoking deletes the row.
- Public URL `/s/{token}`: a standalone page outside the shell — book detail (cover, info, 在线阅读, downloads
  when allowed) or the list's books (`/s/{token}/b/{bookId}`); `/s/{token}/read/{bookId}/{fileId}` reads online
  with default settings and saves nothing. The header offers 登录 / 去首页; the rest of the library needs login.
  The server injects Open Graph tags for `/s/{token}` so chat apps show title, author, description and cover.
- Public API `/api/public/shares/{token}/…` checks every request: the share exists and has not expired, the
  password (header `X-Share-Password`) or the share key `k` (derived from token + password hash, put on cover,
  file and page URLs so `<img>` and the reader need no header), and that the book belongs to the share. A list
  share follows the list as it changes (owner's view). Reading online is always allowed (it is the same bytes);
  `download=1` needs `allow_download`.
- Errors: `share_expired` (410) for expired, revoked or unknown tokens; `share_password` (403, not 401 — 401
  sends clients to login) when a password is missing or wrong.
- Management: web 图书/书单 → 分享 (make + copy, this target's links) and 设置 → 分享管理; the app's 更多 →
  分享链接 and 书单 → 分享 hand the link to the iOS share sheet, 我的 → 分享管理 lists, copies, re-shares and
  revokes. A user manages their own shares; an admin sees all.

## 16. AI assistant

A per-user chat assistant (web side panel, app orb + sheet) for recommendations, finding books, reading state, notes,
online search, downloads and collections. The model runs in agentd, the host's shared Claude Agent SDK runtime; our
tools are served to it by a per-turn MCP endpoint (`/internal/mcp/<token>`, loopback only, 404 at nginx) and call the
`/api` routes in-process as the asking user. Chats, messages and memory live in SQLite (`ai_*`). Details in
[AI.md](AI.md); routes in API.md §13.
