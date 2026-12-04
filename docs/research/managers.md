# Research: ebook/comic library managers and book sources

Status: research input for 书库 (bookhub) design, written 2026-12-04. Facts marked **(verify)** come from
memory or third-party docs and must be checked against the live service before code depends on them.
Facts marked **(observed)** were seen from the dev machine on 2026-12-04.

Contents

1. Survey of existing managers
2. Cross-cutting design comparison (data model, scanning, metadata, covers, OPDS/KOSync, search, downloads)
3. Aggregated source search (Anna's Archive, LibGen, Z-Library)
4. The owner's current Python implementation (ebook-search-download skill)
5. What a Go port of the sources needs
6. Recommendations for 书库

---

## 1. Survey

### Calibre-Web / Calibre-Web-Automated (CWA)

- Python/Flask on top of an existing **Calibre `metadata.db`** (SQLite). The Calibre schema is the data model:
  `books`, `authors`, `series`, `tags`, `publishers`, `languages`, `identifiers` (isbn/goodreads/douban…),
  `comments`, `data` (one row per format file of a book), many-to-many link tables (`books_authors_link`…).
  A book is a folder `Author/Title (id)/` holding every format plus `cover.jpg` and `metadata.opf`.
- Calibre-Web adds its own `app.db`: users, shelves, read status, Kobo sync state, bookmarks.
- CWA adds the ingest pipeline: a watched folder (`/cwa-book-ingest`) using **inotify** (polling only for
  network shares / Docker Desktop). Each file: convert to the target format (EPUB default; MOBI/AZW3/KEPUB/PDF
  configurable) → import into `metadata.db` → optional auto metadata fetch (Hardcover, Kobo, LitRes, isbndb;
  "fill missing" vs "overwrite") → **metadata and cover enforcement** (edits written back into the file so
  other devices see them) → original moved to `processed_books` backup → source deleted.
- Duplicate detection: SQL + fuzzy title/author match, merge UI, optional auto-resolve.
- **KOSync** server built in at `/kosync` (Basic Auth with CWA accounts), book identity = KOReader partial MD5.
  OPDS 1.x at `/opds`. Kobo sync emulation. Send-to-eReader by email after a configurable delay.
- Lesson: the "drop folder → normalize → library" flow is the part users value most; the Calibre DB schema is
  rigid and single-writer, not something to copy.

### Kavita

- C#/.NET + SQLite (EF Core), Angular UI. Comics, manga, books (EPUB/PDF), image folders.
- Model: `Library` (type: Manga / Comic / Book / LightNovel / Image) → `Series` → `Volume` → `Chapter` →
  `MangaFile`. Specials are chapters flagged `IsSpecial` (volume 0 / "Specials" folder). `SeriesMetadata`,
  `ChapterMetadata` (people with roles, genres, tags, age rating, language). `Collection` (series groups),
  `ReadingList` (ordered chapters across series), `AppUserProgress` (per user per chapter: pages read,
  `BookScrollId` for EPUB position), `AppUserBookmark`, `AppUserRating`, want-to-read, smart filters.
- Scanner: series grouping is **parsed** (filename regexes + ComicInfo + folder name), not the folder tree.
  One series per folder is the rule; ComicInfo `Series`/`LocalizedSeries` override parsed names. Change detection
  is **folder last-write time at minute precision**; unchanged folders are skipped. Separate tasks for
  "Refresh covers" and "Analyze files" (word counts), each skipping unchanged files.
- Folder watching exists (FileSystemWatcher, opt-in, was "experimental"); events queue a scan of the affected
  series folder after a cool-down. Known weakness: a change in a nested folder rescans the whole parent folder.
- Cover: first image of archive (or `cover`/`folder` image), extracted to a covers dir as WebP thumbnails;
  user-uploaded covers are "locked" and survive rescans.
- Metadata: ComicInfo.xml, EPUB OPF, PDF info. External metadata via **Kavita+** (paid; AniList, MAL,
  MangaUpdates scrobbling and matching). OPDS 1.2 + OPDS-PSE (page streaming). KOReader sync supported.
- Search: SQL `LIKE` over normalized names (`NormalizedName`, `NormalizedLocalizedName`), not a full-text index.
- Lesson: keep normalized name columns for matching; lock flags per field ("user edited, do not overwrite").

### Komga

- Kotlin/Spring + SQLite (jOOQ), Vue UI. Comics/manga first; EPUB and PDF supported.
- Model: `Library` → `Series` (= **any folder that directly contains books**, at any depth) → `Book`
  (one file). `SeriesMetadata` / `BookMetadata` with **per-field `*Lock` booleans** (titleLock, summaryLock…).
  `Collection` (series), `ReadList` (books, ordered), `ReadProgress` (user, book, page, completed, device),
  `Thumbnail*` tables, `PageHash` (duplicate page detection), `User` with library ACLs and age restrictions.
- Pipeline: **scan** (diff folder tree against DB; folder mtime shortcut; "deep scan" compares every file)
  → **analysis** of changed books (container type, page list with dimensions/media types, page count; errors
  surface as `ERROR`/`UNSUPPORTED` status in a Media Management view) → **refresh metadata** from sidecars.
- File hashing: optional full-file hash used to detect moves/renames so read progress survives (moved file
  keeps book id). Missing books go to **trash** (marked deleted, purged after scan if "empty trash" enabled),
  which avoids losing progress on a temporarily unmounted disk.
- Scan triggers: on startup, periodic interval (hourly/6h/daily/weekly) — no fsnotify (verify current version).
- Sidecars: ComicInfo.xml (Series, Number, Volume, Year/Month/Day, creators → authors with roles, Tags, GTIN
  ISBN, Manga=YesAndRightToLeft → RTL, SeriesGroup → collection, StoryArc → read list), EPUB OPF (`dc:*`,
  `belongs-to-collection`/`group-position` → series and number, `page-progression-direction`), Mylar
  `series.json`, ISBN barcode detection on first/last 3 pages. Local artwork: `cover.*`/`poster.*` in series
  folder, `<bookname>-1.jpg` style for books.
- External metadata deliberately left to plugins/companions (Komf: AniList, MangaUpdates, Kodansha, Bangumi…).
- Search: Lucene index (per entity, rebuilt on demand); OPDS 1.2 + OPDS-PSE, OPDS 2.0; KOReader sync added 2025.
- Lesson: the clean three-phase pipeline (scan → analyze → refresh), error status per book, trash instead of
  delete, per-field locks.

### Booklore (now maintenance mode; successor BookOrbit)

- Java/Spring Boot + MariaDB, Angular UI. Books (EPUB/PDF/CBZ/…), now also audiobooks.
- Libraries with watched paths ("monitoring"), BookDrop folder: dropped files are detected, metadata looked up
  (Google Books, Open Library, Amazon, Goodreads, Hardcover, Comicvine), shown in a **review queue**, user
  approves → moved into a library with a naming pattern.
- Shelves (manual) and **Magic Shelves** (saved rule queries), per-user progress, annotations/highlights in the
  built-in EPUB/PDF readers, KOReader sync, Kobo sync, OPDS, OIDC.
- `DISK_TYPE=NETWORK` disables file writes for NAS mounts.
- Lesson: the **review queue between download and library** is the right UX for search→download→ingest;
  writing metadata back into files must be optional.

### Audiobookshelf (book side)

- Node.js + SQLite (Sequelize), Vue/Nuxt (React rewrite underway). Library types `book` and `podcast`.
- Model: `Library` → `LibraryFolder`; `LibraryItem` (one folder or one file = one item) → `Book`
  (title, subtitle, description, isbn, asin, language, explicit, `ebookFile`, `audioFiles`, `chapters`);
  `Author` and `Series` many-to-many with `BookAuthor`, `BookSeries(sequence)`; `Collection`, `Playlist`;
  `MediaProgress` (user, item, currentTime / ebookLocation CFI, ebookProgress, isFinished, timestamps).
- Watcher: chokidar-style folder watcher with a **pending-changes queue and debounce**; scan of only the
  affected library item folders after files settle. Full scan on demand / schedule.
- Metadata providers: Google Books, Open Library, iTunes, Audible (by region), FantLab, Audnexus (authors,
  chapters), plus **custom metadata providers** over a small documented HTTP API — a clean registry pattern.
- Sidecars: `metadata.json` (own format) or `metadata.abs`, reads `.opf` and `desc.txt`/`reader.txt`;
  can store covers/metadata in the item folder or in `/metadata/items/<id>`.
- Ebook reader is epub.js; progress stored as CFI string.
- Lesson: provider registry with a pluggable HTTP contract; item = folder; progress as CFI + percentage.

### Readarr, LazyLibrarian, Shelfmark (search → download → ingest)

- **Readarr** (Servarr, C#): Author → Book → Edition model wanting Goodreads-style metadata. Officially
  **retired 2025** because its closed metadata server died; community forks point at `rreading-glasses`
  (open metadata server on Hardcover/Goodreads data). Download pipeline is the Sonarr pattern: indexers via
  Prowlarr (Newznab/Torznab) → download client (qBittorrent/SABnzbd) → "completed download handling" polls the
  client, imports, renames. Lesson: **do not depend on a single proprietary metadata backend**.
- **LazyLibrarian** (Python): wanted-list driven, searches Newznab/Torznab/RSS/direct providers incl. LibGen
  and Anna's-style "direct" sources, matches by author/title fuzzy score, post-processes into Calibre
  (`calibredb add`) or folder. Metadata from Google Books, OpenLibrary, Goodreads/Hardcover.
- **Shelfmark** (formerly calibre-web-automated-book-downloader): Flask app; "direct" mode searches Anna's
  Archive (user-supplied mirror list, tried in order, `annas-archive.gl` recommended Aug 2026) and resolves
  downloads through Anna's partner mirrors / LibGen / Z-Library links; "universal" mode searches metadata first
  (Hardcover / Open Library / Google Books / DNB …) then releases across Prowlarr/Jackett, torrent, usenet,
  IRC, Soulseek, debrid. Cloudflare / DDoS-Guard solved by **bundled Chromium** (full image) or **external
  FlareSolverr** (lite image). Output to an `INGEST_DIR` that is meant to be CWA's or Grimmory's ingest
  folder. Lesson: **search metadata and releases separately**, normalize every source into one release record,
  and hand files to an ingest folder.

### Stump

- Rust (Axum, SeaORM, SQLite), React web, Expo mobile, Tauri desktop. Formats EPUB, PDF, CBZ/ZIP, CBR/RAR.
- Model: `Library` → `Series` → `Media`; `ReadingList`, `BookClub`, smart lists (saved filters), tags,
  `ReadProgress`, `FinishedReadingSession`, library scan history/jobs table with a job queue.
- Folder = series like Komga; scanner as background job with progress over websocket/SSE; OPDS 1.2 (+PSE) and
  OPDS 2.0; KOReader and Kobo sync. EPUB reader with annotations.
- Lesson: same stack shape we want (typed server + React + Expo); jobs table with persisted history.

### Suwayomi (Tachidesk)

- Kotlin/JVM server running **Tachiyomi/Mihon extensions** (APKs converted with dex2jar) to browse online manga
  sources, plus a local source. GraphQL + REST API, WebUI, downloads chapters as folders or CBZ into a downloads
  dir, tracker sync (AniList, MAL, Kitsu, MangaUpdates). Model: `Source` → `Manga` → `Chapter` → page,
  categories, per-chapter read/last-page/bookmark.
- Lesson for comics: online comic sources are an **extension registry** (source id, name, lang, search,
  latest/popular, manga details, chapter list, page list). We will not run Tachiyomi APKs (JVM), but the source
  interface shape is the right one for a Go comic-source registry.

---

## 2. Cross-cutting comparison

### 2.1 Data model

| Concept | Calibre(-Web) | Kavita | Komga | ABS | Stump |
|---|---|---|---|---|---|
| Library with type | no (one DB) | yes (Manga/Comic/Book/LN) | yes | yes (book/podcast) | yes |
| Series | name + index on book | Series → Volume → Chapter | folder | many-to-many + sequence | folder |
| Book unit | work with N format files | Chapter with files | one file | item folder | one file |
| Authors | m2m | People with roles | authors with roles | m2m | metadata |
| Collections / lists | shelves | Collection + ReadingList | Collection + ReadList | Collection + Playlist | ReadingList, BookClub |
| Progress | Kobo/KOSync tables | per chapter pages / scroll id | page + completed | CFI + % | page / epubcfi |
| Field locks | no | cover lock | per field | no | no |

Takeaways: two good shapes exist. Komga/Stump "one file = one book, folder = series" is simplest for comics.
Calibre/ABS "one work, several format files" is right for ebooks where the same title exists as EPUB+PDF+AZW3.
书库 should use **Book (work) with 1..n BookFile** so both cases fit (a comic volume is a Book with one file).

### 2.2 Scanning and file watching

- Everyone does a full/incremental **scan** (folder mtime shortcut) and treats watching as an accelerator.
  Watchers alone are unreliable (network mounts, missed events on rename, editor temp files, overflow).
- Good patterns: debounce per folder until files are stable (size/mtime unchanged for N seconds); scan only the
  affected folder; persist scan jobs with status; analysis is a separate phase with per-book error status;
  trash (soft delete) instead of hard delete; file hash to recognize moves and keep progress.
- Fit with owner rules: fsnotify is the event source; a startup reconciliation scan and a manual "重新扫描"
  action are explicit, logged operations, not a hidden polling fallback. If the watcher fails to register (e.g.
  inotify limit) the library shows "未能监视文件夹" with the error and a 重新扫描 action.

### 2.3 Metadata providers

| Provider | Covers | Access | Notes |
|---|---|---|---|
| Embedded OPF (EPUB) | cover item | local | `dc:title/creator/identifier/language/publisher/date/description`, `calibre:series`, EPUB3 `belongs-to-collection` + `group-position` |
| ComicInfo.xml (CBZ) | n/a | local | Series, Number, Volume, Count, Title, Summary, Year/Month/Day, Writer/Penciller/…, Publisher, Genre, Tags, LanguageISO, Manga (RTL), AgeRating, GTIN, SeriesGroup, StoryArc, LocalizedSeries, Web |
| Open Library | yes (`covers.openlibrary.org/b/isbn/{isbn}-L.jpg`, `/b/id/{cover_i}-L.jpg`) | free, no key | `search.json?q=&title=&author=&isbn=`, `/isbn/{isbn}.json`, works/editions split; weak for Chinese |
| Google Books | yes (thumbnail, zoom param) | free, key optional (quota) | `volumes?q=intitle:..+inauthor:..` / `isbn:`; decent for Chinese ISBNs |
| Hardcover | yes | GraphQL, user token | used by CWA/Shelfmark/rreading-glasses; good for English series data |
| Douban 豆瓣读书 | yes | no official API since 2019 | Anonymous: `book.douban.com/j/subject_suggest?q=` (JSON: id, title, author_name, year, pic) and `book.douban.com/subject/{id}/` HTML (info block: 作者/出版社/出品方/原作名/译者/出版年/页数/定价/装帧/丛书/ISBN, 内容简介, 作者简介, 评分); `book.douban.com/isbn/{isbn}/` redirects to subject **(verify)**. Frodo app API needs signed requests; reports conflict whether it still works — do not depend on it. Rate-limit strictly (1 req/s, cache), set `bid` cookie, honour 403 as "已被豆瓣限流" |
| NeoDB | yes | public API (`/api/catalog/search?query=&category=book`), OAuth token optional **(verify)** | federated catalog that imports Douban/Goodreads/Google items; a stable fallback for Chinese books |
| Bangumi (bgm.tv) | yes | `POST api.bgm.tv/v0/search/subjects` `{keyword, filter:{type:[1]}}` (type 1 = 书籍, includes manga/light novels), `GET /v0/subjects/{id}`, `/v0/subjects/{id}/subjects` (volumes) — needs a descriptive User-Agent, token optional | best for Chinese/Japanese manga + 轻小说; `platform` = 漫画/小说; infobox key/value list |
| AniList | yes | GraphQL `graphql.anilist.co`, no key, 90 req/min | `Media(type: MANGA, search:)`: titles (romaji/english/native), synonyms, staff, genres, volumes, status, cover |
| MangaUpdates | partial | REST v1, no key for search | series/volumes, scanlation groups, good for chapter/volume counts |
| ComicVine | yes | API key | western comics |

Matching rule used by all good managers: identifier first (ISBN-13 from OPF/ComicInfo GTIN/filename), then
title+author fuzzy score with normalized strings (NFKC, 全角→半角, 繁→简 for matching only, strip punctuation
and edition noise like "（全3册）", "精装"), always presented to the user as candidates with a score; auto-apply
only above a threshold and never over locked fields.

### 2.4 Cover handling

- Sources in priority order: user upload (locked) → local artwork file (`cover.jpg|png|webp`, `folder.jpg`,
  `poster.jpg` in series folder) → embedded (EPUB cover manifest item / `meta name="cover"`; first image of CBZ
  in natural sort order, skipping `backcover`; PDF first page render) → provider cover.
- Everyone stores **derived thumbnails** in a cache dir keyed by entity id + content hash, generated in a
  background job (WebP/JPEG, two sizes), served with long-cache headers and an ETag; original never modified
  unless "write back" is enabled.
- PDF first-page render needs a renderer: in pure Go (CGO_ENABLED=0) options are limited — use the provider
  cover or render on the client (pdf.js in the reader bundle) and upload the PNG back. **(decision needed)**

### 2.5 OPDS and KOSync

- OPDS 1.2 (Atom) is what KOReader, Moon+ Reader, KyBook, Panels, Chunky use; OPDS-PSE adds
  `pse:stream` links for page-by-page comic streaming (`/pages/{n}?width=`). OPDS 2.0 (JSON) is supported by
  Thorium, Readium-based apps, Stump/Komga. Minimum useful set: root nav, recent, libraries, series, authors,
  search (`OpenSearchDescription`), acquisition links per BookFile, cover/thumbnail links, PSE for CBZ.
  Auth: HTTP Basic (or an API-key-in-path variant for clients without Basic).
- KOSync protocol (KOReader "progress sync" plugin; server reference `koreader-sync-server`):
  `POST /users/create`, `GET /users/auth` (headers `x-auth-user`, `x-auth-key` = MD5 of password),
  `PUT /syncs/progress` body `{document, progress, percentage, device, device_id}` → `{document, timestamp}`,
  `GET /syncs/progress/{document}` → `{document, progress, percentage, device, device_id, timestamp}`.
  `document` = KOReader **partial MD5** (MD5 over 1024-byte samples at offsets `1024 << (2*i)` for
  i = -1..10, i.e. 256, 1K, 4K, 16K … up to 1 GiB) or MD5 of the file name depending on client setting;
  `progress` is a KOReader xpointer for reflowable docs or a page number for fixed layout.
  To support it, store `partial_md5` per BookFile at analysis time and keep KOReader progress as a separate
  device position, mapped to our own progress only via `percentage` (xpointer ≠ CFI).

### 2.6 Search index

- Kavita: SQL LIKE on normalized columns. Komga: Lucene. Calibre: in-memory. Anna's Archive: Elasticsearch.
- For one SQLite file: **FTS5** external-content table over `book(title, subtitle, series, authors, tags,
  publisher, isbn, description)` with triggers to keep it in sync, `bm25()` with column weights (title ≫
  series/author ≫ tags ≫ description).
- Chinese: the default `unicode61` tokenizer treats a run of CJK characters as one token, so substring search
  for "三体" inside "三体II黑暗森林" fails. Use the built-in **`trigram` tokenizer** (SQLite ≥ 3.34; modernc
  ships it) for title/author/series columns (substring, case-insensitive, works for CJK, needs ≥3 chars;
  1–2 char queries fall back to `LIKE` on the same columns — this is a documented query rule, not a retry),
  plus pinyin/initials columns (generated at write time with a Go pinyin lib such as `mozillazg/go-pinyin`)
  so "stx" / "santi" find 三体. Store simplified-converted copies of titles for 繁/简 matching.

### 2.7 Download-client integration

- *arr pattern: indexer (Torznab/Newznab via Prowlarr) → release list → push to client → poll client →
  import. Polling is inherent there; qBittorrent has no push events except "run external program on finish".
- Direct-download pattern (Shelfmark, LazyLibrarian, owner's skill): source-specific resolver turns a release
  into a URL, server downloads it itself with progress, writes to a staging dir, then ingest.
- For 书库 the direct pattern is primary (Z-Library, Anna's/LibGen). Prowlarr (already on the owner's NAS) can
  be a later source type in the same registry; completion can be pushed by qBittorrent's "run on completion"
  hook calling a bookhub webhook instead of polling.

---

## 3. Aggregated source search

- **Anna's Archive** is a metadata aggregator + search engine, not primarily a file host. It merges records from
  LibGen (.rs "lgrs" and .li "lgli"), Z-Library (`zlib` ids), Internet Archive, Sci-Hub, DuXiu (读秀, many
  Chinese scans), Nexus/STC, etc. into `aarecords`, keyed by **file MD5** (`/md5/{md5}`), with other ids
  (isbn, zlib id, ol id, doi) cross-referenced. Backend is Elasticsearch (main + aux index for journals/digital
  lending) fed from MariaDB dumps; it publishes its whole metadata as torrents.
  - Search: `GET /search?q=&ext=epub&lang=zh&content=book_any&sort=` returns HTML; result links `/md5/{md5}`,
    title, author, publisher/year, and a file-path line with extension/size/language **(verify current markup)**.
  - Download: members get `GET /dyn/api/fast_download.json?md5=&key=&path_index=&domain_index=` →
    `{download_url}`; non-members get `/slow_download/...` (wait/captcha, not automatable) or follow the
    record's external links (LibGen, Z-Library). Mirrors rotate (`.gl`, `.li`, `.in`, `.pm`; `.org` dead); the
    owner's script also scrapes `open-slum.pages.dev` for new mirror TLDs. Often behind DDoS-Guard / CF.
- **LibGen**: several forks; `libgen.li` (lgli) is the live one with search `index.php?req=…&columns[]=t&…`
  and file pages `ads.php?md5=` → `get.php?md5=…&key=…` direct link **(verify)**; older `/main/{md5[:2]}/…`
  and `library.lol` patterns in the owner's script are mostly dead. MD5 is the universal join key with Anna's.
- **Z-Library**: own catalog, own ids (`/book/{id}/{hash}`), daily download limit per account (free tier
  around 5–10/day; shown on profile / eapi profile `downloads_today` / `downloads_limit` **(verify)**),
  rotating mirrors, user-specific "personal domains". Now behind **DiamWall** (section 5).
- How aggregation works in practice (Anna's, Shelfmark, LazyLibrarian): run each source search in parallel,
  normalize to a release record `{source, source_id, md5?, isbn?, title, authors, publisher, year, language,
  ext, size_bytes, cover_url, detail_url}`, dedupe by MD5 first then by normalized (title, author, ext,
  size±1%), rank by language/format preference and title match score, and keep per-source errors visible in the
  result ("Z-Library：未能搜索（需要重新过盾）") instead of hiding them.

---

## 4. Owner's current implementation (`ebook-search-download` skill)

Location: `<ebook-skill-dir>` (SKILL.md, references/zlib.md, scripts/*.py).
Credentials and session files (`scripts/.env/zlib`, `scripts/.session/*`) were not read.

### Z-Library (`zlib_http.py`, `zlib_auth.py`, `zlib_search.py`, `zlib_dl.py`)

- Base URL `https://zh.z-library.sk`, overridable by `ZLIB_BASE`. Impersonation profile `chrome124`
  (`ZLIB_IMPERSONATE`).
- **Challenge**: when a request looks blocked (HTTP 513, or body contains `DiamWall` / `Verifying your browser`
  in the first 1.5 KB), it opens a real Chrome through the sibling **shield-bypass** skill (Patchright; attach to
  a running CDP session or launch headed Chrome under Xvfb), navigates to `BASE/?ts=2007`, runs the generic
  "wait for load + networkidle" plugin (DiamWall clears itself in a real browser; no click needed), waits until
  the title no longer contains `DiamWall`/`Verifying`, then exports cookies (`__diamwall`, `bsrv`, `c_token`,
  `remix_*`, `siteLanguage`, `selectedSiteMode`) filtered to `z-library.sk`, plus `User-Agent`, `Accept`,
  `Accept-Language`, `sec-ch-ua*` headers. Stored as Netscape cookie file + meta JSON.
- **Requests**: `curl_cffi` session with `impersonate=chrome124`, cookies set on `.z-library.sk` and the host,
  the exported browser headers. If `__diamwall` is missing/expiring (<30 s TTL) it re-runs the browser step
  first; on a challenge response it forces one browser refresh and retries once. Set-Cookies are merged back.
- **Login**: performed **inside the browser page** via `fetch(BASE + '/api/login', POST form-urlencoded
  {email, password, site_mode: 'books', action: 'login'}, headers X-Requested-With: XMLHttpRequest)`; success =
  JSON `response.user_id` and `response.user_key` with no `errors`, and cookies `remix_userid` +
  `remix_userkey` (≈42 days) present afterwards.
- **Search**: `GET /s/{urlquoted query}?page=N` (zlib_dl) or `GET /s?q=…&page=N` (zlib_search). Parsing splits
  on `<div class="book-item resItemBoxBooks">` and reads attributes of `<z-bookcard>`: `id`, `href` (book page
  `/book/{id}/{hash}/{slug}.html`), `download` (`/dl/{…}` — present only when logged in), `publisher`,
  `language`, `year`, `extension`, `filesize` (string like "1.2 MB"), `rating`, and the slotted children
  `<div slot="title">`, `<div slot="author">`. Fallback: regex `href="/book/{id}/{slug}"` links.
- **Download**: `GET /dl/{…}` with auth cookies, follow redirects; final URL is a CDN; filename from the CDN
  URL `filename=` query or `Content-Disposition` (RFC 5987 `filename*=UTF-8''`), default `book.epub`. If still on
  the z-library host and the body is non-HTML > 1 KB, it is the file. Otherwise `aria2c -x4 -s4` with only the
  User-Agent header (the CDN does not need the DiamWall cookies/fingerprint). There is no daily-limit detection:
  an HTML "limit reached" page would be saved or reported as a generic failure.
- Legacy `zlib_challenge.py`: old 503 SHA1 proof-of-work (`c_token` = constant + nonce where
  `sha1(...)[n1:n1+2] == b0 0b`); no longer used.

### Anna's Archive (`annas.py`)

- Mirrors `annas-archive.gl/.li/.in/.pm`, HEAD probe per mirror, discovery by scraping
  `open-slum.pages.dev` for `annas_archive_<tld>` keys.
- Search: `GET /search?q=&ext=&sort=year_desc`, regex-scrapes unique `/md5/{32 hex}` links and nearby
  title/author/publisher/file-path markup.
- Download: members API `fast_download.json` with `ANNAS_ARCHIVE_KEY`; without a key it gives up (manual link).

### LibGen (`libgen_dl.py`)

- Direct `/{main|foreignfiction|adult}/{md5[:2]}/{md5[2:4]}/{md5}/` on several mirrors and HTML link scraping;
  search via `search.php`. Most of these mirrors/patterns are stale.

### Observed DiamWall behaviour (2026-12-04, from the dev machine via a local HTTP proxy)

- Plain client, no cookies: `HTTP/2 307` to the same URL, `Server: openresty`, body says DiamWall,
  `Set-Cookie: __diamwall=0x…; Expires=+5 min; Domain=.z-library.sk; Secure; SameSite=None`. Same for
  `/eapi/...` and `/s/...`, so the mobile **eapi is also behind DiamWall**.
- Following the redirect with that cookie from curl (OpenSSL/curl TLS fingerprint): **HTTP 517
  "Access Denied | DiamWall"** loading `diamwall/load/html/unusual.html` and setting a `dwid` cookie from JS.
  So DiamWall classifies the TLS/HTTP2 fingerprint before any JS challenge; a non-browser fingerprint is
  denied outright, a browser-like one gets the JS challenge (513 per the skill's notes).
- Status codes to recognise: 307 (cookie bootstrap), 513 (JS challenge), 517 (denied / unusual client).

---

## 5. What a Go port of the sources needs

> **Superseded for Z-Library (2026-12-04).** The shipped source does not use FlareSolverr or the web pages:
> it talks to the EAPI (`POST /eapi/user/login`, `POST /eapi/book/search`, `GET /eapi/book/{id}/{hash}/file`)
> through a tls-client Chrome fingerprint, which DiamWall lets through without a JS challenge. The DiamWall /
> FlareSolverr / `/dl/` plan below is kept as research only; see docs/SOURCES.md (zlib) for what is built.

### 5.1 HTTP layer

- `net/http` cannot pass DiamWall (Go's TLS ClientHello is fingerprinted like curl's). Options, all pure Go
  (CGO_ENABLED=0 compatible):
  - **`github.com/bogdanfinn/tls-client`** (BSD-3, built on `bogdanfinn/fhttp` + `bogdanfinn/utls`): browser
    profiles (Chrome up to 15x, Firefox, Safari) covering TLS ClientHello **and** HTTP/2 SETTINGS / window /
    pseudo-header order / priority frames, header order via `http.HeaderOrderKey`, cookie jar, HTTP + SOCKS5
    proxy via `tls_client.WithProxyUrl`. Recommended: it is the closest equivalent of curl_cffi.
  - `refraction-networking/utls` + `golang.org/x/net/http2` hand-wired: TLS only; HTTP/2 fingerprint would differ
    from Chrome, so likely still flagged. Not recommended.
- Proxy: tls-client does **not** read `HTTPS_PROXY` by itself. The source package must read the proxy from
  config (default: `http.ProxyFromEnvironment` semantics on `HTTPS_PROXY`/`HTTP_PROXY`/`NO_PROXY`) and pass it
  with `WithProxyUrl`. Same for the plain `net/http` clients (metadata providers, CDN downloads), which honour
  env by default only when `Transport.Proxy = http.ProxyFromEnvironment` is kept.
- The tls-client profile's Chrome major version **must equal** the User-Agent / `sec-ch-ua` we send, and that
  UA must equal the one the challenge was solved with (DiamWall binds the clearance to UA + fingerprint, and
  most likely to the egress IP).

### 5.2 Challenge solving (DiamWall)

- Detection: status 513 or 517, or 307 whose `Location` equals the request URL with a `__diamwall`
  Set-Cookie (first step only), or `<title>…DiamWall` in the first 2 KB. 307 bootstrap can be followed by the
  client itself; 513 needs a browser; 517 means our fingerprint/UA/IP combination is rejected (surface it,
  do not loop).
- Solver: **FlareSolverr** at the configurable URL (already running on the server host). Call
  `POST {FLARESOLVERR_URL}/v1` with `{"cmd":"request.get","url":BASE+"/","maxTimeout":60000,
  "session":"bookhub-zlib","proxy":{"url":…}}`. Use `sessions.create` once and reuse the session — each new
  session re-solves (~15 s), a warm session answers in 1–4 s (owner's experience in mediahub `catalog/http.ts`).
  Response `solution.{status, url, cookies[], userAgent, response}`.
  - FlareSolverr's internal detection targets Cloudflare/DDoS-Guard titles; for DiamWall it simply loads the
    page and waits, which is what shield-bypass's generic plugin does, so it should work, but this is
    **(verify)** on the server host before building on it. If FlareSolverr returns the DiamWall page (title still
    DiamWall), report "未能通过 Z-Library 验证" with the solver output in the log.
  - Take `solution.userAgent` and set the tls-client profile to the matching Chrome major (keep a small map
    major→profile in the source; if no exact profile exists, log and fail with an actionable message rather
    than sending a mismatched pair).
  - FlareSolverr and bookhub must leave via the **same egress IP**. On the server host both run side by side; if bookhub
    uses a proxy for Z-Library, pass the same proxy to FlareSolverr in the `proxy` field.
- Keep the cookies `__diamwall`, `bsrv`, `c_token`, `dwid` and all `remix_*` in a persisted per-source jar
  (data dir, 0600) with expiry, and expose state in the UI: 验证有效至 HH:MM, 登录状态, 今日下载 n/m.
- Flow per request: if no valid `__diamwall` → solve (one explicit, logged step) → request. If the request
  still returns a challenge → mark the session invalid, log the response code/title, return an error with the
  user action "重新验证". No silent retry loops.

### 5.3 Login

- Credentials from config: `ZLIB_EMAIL` / `ZLIB_PASSWORD` loaded from an env file path
  (`ZLIB_ENV_FILE` pointing at a local env file outside the repo, on the dev machine and the server host alike), never stored in the repo or the DB, never logged.
- Login request after DiamWall is clear, from the tls-client session:
  `POST /api/login` `Content-Type: application/x-www-form-urlencoded`, `X-Requested-With: XMLHttpRequest`,
  `Accept: application/json, text/javascript, */*; q=0.01`, `Origin`/`Referer` = BASE, body
  `email, password, site_mode=books, action=login`. Success: JSON without `errors`, `response.user_id` and
  `response.user_key`, Set-Cookie `remix_userid` / `remix_userkey`. Whether this works from tls-client (the
  Python does it inside the browser) is **(verify)**; fallback is FlareSolverr `request.post` with `postData`
  (form-urlencoded string) in the same session, then read cookies from `solution.cookies`. If both are
  implemented, it must be a configured choice, not an automatic fallback.
- If the login JSON returns errors, show the server message ("账号或密码错误" etc.).
- `remix_*` last ~42 days; re-login only when a request reports logged-out (search results without `download`
  attributes, or `/dl/` redirecting to login).

### 5.4 Search

- `GET /s/{url.PathEscape(query)}?page=N` (filters to verify: `extensions[]=epub`, `languages[]=chinese`,
  `yearFrom`, `yearTo`, `order=popular|bestmatch|date|year`). Parse with `golang.org/x/net/html` (or goquery):
  select `z-bookcard` elements; read attributes `id`, `isbn`, `href`, `download`, `publisher`, `language`,
  `year`, `extension`, `filesize`, `rating`, `quality`; children `[slot=title]`, `[slot=author]`; cover from
  the inner `<img data-src>`. Attribute names other than the ones used by the Python parser are **(verify)**
  against a saved fixture.
- Keep a captured HTML fixture under `server/internal/sources/zlib/testdata/` (taken once on the server host, scrubbed of
  account data) so parser tests run offline.
- Map to the common release record; parse `filesize` ("1.23 MB") to bytes; `href` → detail URL;
  `download` → resolvable only when logged in.

### 5.5 Download

- `GET /dl/{…}` with the tls-client session **without auto-redirect**; read `Location`. Cases:
  - 302/301 to a CDN host → download the CDN URL with a plain `net/http` client (proxy-aware), UA header only
    (owner's aria2c path proves fingerprint/cookies are not needed there **(verify on the server host)**), stream to
    `data/staging/<task>/` with progress events (bytes, total from Content-Length) over SSE; support Range resume.
  - 200 non-HTML → the body is the file.
  - 200 HTML → parse for the daily limit message / login form; return "今日下载次数已用完（n/m）" or "需要登录".
- Filename: `filename*=UTF-8''…` / `filename="…"` from Content-Disposition, else CDN `filename=` query, else
  `{title}.{extension}` from the search record. Verify the file by magic bytes (ZIP for EPUB/CBZ, `%PDF`,
  `BOOKMOBI` at offset 60 for MOBI/AZW3) before handing it to ingest.

### 5.6 Anna's Archive and LibGen in Go

- Plain `net/http` may work for Anna's search on some mirrors; when it returns a DDoS-Guard/CF page, use the
  same FlareSolverr solver interface (one solver implementation shared by all sources).
- Mirror list comes from config (ordered); the source tries them in order and records which one answered and
  why the others failed — visible in the source status page, not silently.
- Download: members key (`ANNAS_ARCHIVE_KEY`, optional) → `fast_download.json`; otherwise resolve the MD5
  through LibGen (`ads.php?md5=` → `get.php`) **(verify)** or through the Z-Library source when the record has
  a zlib id. Each resolver is an explicit, ordered strategy listed in the source registry.

---

## 6. Recommendations for 书库

### 6.1 Data model (SQLite)

```
user(id, name, password_hash, role, created_at)
library(id, name, kind[book|comic], root_path, watch bool, naming_pattern, created_at)
book(id, library_id, kind[ebook|comic], title, sort_title, subtitle, description, language,
     publisher, published_date, isbn13, series_id NULL, series_index REAL NULL, cover_id NULL,
     page_count, word_count, reading_direction[ltr|rtl], status[ok|missing|error], error_message,
     locked_fields JSON, added_at, updated_at, deleted_at NULL)          -- deleted_at = trash
book_file(id, book_id, path UNIQUE, format, size, mtime, sha256 NULL, partial_md5,
          analysed_at, page_count, status, error_message)               -- 1..n per book (EPUB+PDF…)
series(id, library_id, name, sort_name, original_name, description, status, total_count, cover_id, locked_fields)
person(id, name, sort_name, original_name)       -- authors, translators, illustrators
book_person(book_id, person_id, role[author|translator|illustrator|editor], position)
tag(id, name), book_tag(book_id, tag_id)
collection(id, user_id NULL, name, kind[manual|smart], rule JSON NULL), collection_item(collection_id, book_id|series_id, position)
external_id(entity, entity_id, provider, value)  -- isbn, douban, bangumi, anilist, openlibrary, zlib, md5
cover(id, source[file|embedded|provider|upload], hash, width, height, locked)
read_progress(user_id, book_id, book_file_id, locator JSON, percentage, page, finished, device, updated_at)
bookmark / highlight(id, user_id, book_id, locator JSON, text, note, color, created_at)
kosync_progress(user_id, document, progress, percentage, device, device_id, updated_at)
source_account(source, state JSON, updated_at)   -- cookie jar / session state, no passwords
task(id, kind[scan|analyse|metadata|download|ingest], status, progress, message, payload JSON, created_at, finished_at)
ingest_item(id, task_id, staging_path, detected JSON, candidate_metadata JSON, status[pending|approved|rejected|imported])
book_fts (FTS5 trigram, external content on book + joined authors/series/tags)
```

Notes: comic volumes are `book` rows with `series_id` + `series_index`; webtoon chapters can be the same with
fractional index. `locator` is one JSON shape for both readers (`{type:"cfi", cfi, href, progression}` for
foliate EPUB, `{type:"page", page}` for comics/PDF) — the reader package owns that format and it is documented
once in docs/. KOReader positions stay in `kosync_progress` and are only mapped by percentage.

### 6.2 Scanning / ingest

- Per library: fsnotify (recursive registration, re-register on new dirs) → per-folder debounce until files are
  stable (≈5 s with unchanged size) → scan only that folder → analysis job → metadata job. Startup does one
  reconciliation scan per library (logged as a task). Missing files → trash with `deleted_at`, purged by an
  explicit action; moved files matched by `partial_md5`+size, then sha256, keep progress.
- Downloads land in `data/staging/`, become `ingest_item` rows in a review queue (Booklore BookDrop idea): show
  detected + provider metadata, user confirms (or auto-approve when ISBN matches and the setting is on), then
  the file is moved into the library with the naming pattern; fsnotify then picks it up like any file. One path
  into the library for everything.
- Format registry (one table in code): extension, MIME, magic bytes, kind, reader (foliate / comic / pdf),
  metadata extractor (OPF / ComicInfo / PDF info / FB2 description), cover extractor.

### 6.3 Metadata providers (registry)

- Interface: `Search(ctx, query{title, author, isbn, kind, lang}) ([]Candidate, error)`,
  `Get(ctx, id) (Metadata, error)`, `Capabilities` (book/comic, cover, series, languages). One registry; each
  provider declares rate limit and needs-key; results cached in SQLite with TTL.
- Order for **Chinese books**: embedded OPF → Douban (suggest JSON + subject HTML, cached, 1 req/s) → NeoDB →
  Google Books → Open Library.
- Order for **English books**: embedded OPF → Open Library → Google Books → Hardcover (if token configured).
- Order for **comics/manga**: ComicInfo.xml → Bangumi (Chinese/Japanese) → AniList → MangaUpdates.
- Every provider failure is reported in the candidates UI ("豆瓣：未能获取（403，可能被限流）") with a retry
  button; no silent fallthrough that hides an outage.

### 6.4 Source port (search → download)

- Source registry: `zlib`, `annas`, `libgen` now; `prowlarr`, comic sources later. Interface:
  `Search(ctx, q) ([]Release, error)`, `Resolve(ctx, release) (DownloadPlan, error)`, `Status(ctx)`.
- Shared infrastructure: `httpx` (proxy-from-config, browser-impersonating client via bogdanfinn/tls-client,
  plain client), `solver` (FlareSolverr client with persistent sessions), `cookiestore` (per-source, file in
  data dir, 0600), `downloader` (resumable, progress events to the task bus → SSE).
- Z-Library specifics as in section 5; build the parser and the flow against saved fixtures first, and do the
  first live verification on the server host (same IP as FlareSolverr). From the dev machine, outbound goes through a
  local HTTP proxy, so FlareSolverr on the server host and a client on the dev machine would have different IPs — live
  Z-Library testing from the dev machine needs FlareSolverr reached with the same proxy egress, or must happen on the
  server host. (Superseded: the EAPI path needs no solver and was verified from the dev machine.)

### Open questions to verify before coding

1. Does FlareSolverr (server host) clear DiamWall, and does the tls-client Chrome profile reuse its cookies (no 517)?
2. Does `POST /api/login` from tls-client succeed, or must login go through the browser?
3. Current `z-bookcard` attribute set and filter query parameters on the mirror.
4. Does the `/dl/` CDN accept a plain Go client (no fingerprint, no cookies)?
5. Douban anonymous endpoints from the server host's IP (rate limit / 403 behaviour); NeoDB API auth requirements.
6. PDF cover rendering under CGO_ENABLED=0 (client-side render vs provider cover).
