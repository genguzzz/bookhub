# Online sources

Owned by the sources builder. Describes each source in `server/internal/sources/registry.go`: hosts, settings,
status details and actions, how search / detail / fetch work, known failure codes, and how to test it
(offline fixtures in `testdata/`, live checks only where stated — Z-Library, see below).

Design and interfaces: [DESIGN.md §7](DESIGN.md), `server/internal/model/source.go`, [API.md §7](API.md).

| id | kind | status (live checks 2026-12-04 from the dev machine through a local HTTP proxy) |
|---|---|---|
| `zlib` | ebook | works — EAPI + Chrome TLS impersonation; login, search, detail, download + resume verified |
| `annas` | ebook | **blocked from the dev machine**: search answers HTTP 403 DDoS-Guard to the Go client (curl passed earlier the same day); parser and LibGen download path verified with fixtures; re-test on the server host |
| `libgen` | ebook | works — search, detail, download (32 MB PDF) + Range resume verified |
| `mangadex` | comic | works — search, detail/chapters, at-home pages, explore verified |
| `baozi` | comic | works via mirror `www.twmanga.com` (`www.baozimh.com` → 403 from this exit); search, chapters, pages verified |
| `opds` | ebook + comic | production: Project Gutenberg (`url` https://www.gutenberg.org/ebooks.opds/ + `search` template); Standard Ebooks needs a patron login (401) |
| `sample` | ebook | dev only — registered when `data/sample` exists (scripts/sample-library.sh), offline pipeline tests |
| `sample-comic` | comic | dev only — `data/sample/comics/<title>/<chapter>/` page images |
| `venera:*` | comic | planned (goja sandbox; `InstallScript` returns 501) |

Run all live checks: `go test -tags live -run TestLiveSources -v ./internal/sources/` (`LIVE_SOURCES=annas,libgen`
limits the set; downloads read only the first 64 KB and test one Range resume). Z-Library has its own live test
(below). Offline: `go test ./internal/sources/...` (fixtures in each `testdata/`, captured 2026-12-04, no account data).

## Shared infrastructure

- `httpx/` — `Plain(cfg, id, timeout)`: net/http with `Config.ProxyFunc(id)` (honours `HTTPS_PROXY`,
  `BOOKHUB_SOURCE_PROXY` per source). `Browser`: bogdanfinn/tls-client (v1.16.0, the last release that builds with
  Go 1.26) with a Chrome profile picked by `ProfileFor(userAgent)` (newest profile ≤ the UA's Chrome major; the table
  in `browser.go` is the only list), Chrome header order, cookies from a `cookiestore.Jar`, no redirect following.
  `NetError` maps transport/HTTP failures to `source_error` / `rate_limited` with a Chinese message and 重试.
  `OpenRange` opens a resumable download (a server that ignores `Range` is an error, not a silent restart).
- `cookiestore/` — persisted cookie jar per source (`data/sources/<id>/cookies.json`, 0600); `Names()` for logs.
- `solver/` — challenge solver chosen by config, never as an automatic fallback: `FLARESOLVERR_URL` (FlareSolverr
  `/v1`, one persistent session per source, the source's proxy passed along so the egress IP matches) or
  `BOOKHUB_SOLVER_COMMAND` (local development; wins when both are set). The command gets the URL (`{url}` or appended)
  and prints JSON `{url,title,cookies[],headers{User-Agent,…}}` — the shape of the owner's shield-bypass export:
  `BOOKHUB_SOLVER_COMMAND="xvfb-run -a bash <shield-bypass>/scripts/bypass.sh export {url} --format json"`
  (cleared DiamWall in 7 s on the dev machine; the 1 h clearance cookie is `__Host-dw_session_v2`). The registry builds the solver
  once and passes it in `Deps.Solver`. No source needs it today (Z-Library's EAPI passes with the TLS profile); it is
  used by Anna's Archive behind DDoS-Guard (see the annas section; its manual captcha currently defeats FlareSolverr).
- `srcutil/` — HTML helpers (skip `<template>` content: Z-Library hides bot-trap `/dl/` links there), id encoding,
  sizes, persisted settings, status builders, and `Mirrors`: an ordered mirror list (config list or built-in),
  current mirror = setting `mirror`; requests use only the current mirror; the `check` action probes all mirrors,
  shows each result as a status row and switches to the first working one when the current one fails.

## Registry API (for core)

`registry.go` is the only list of sources. Besides the contract methods (`List`, `Get`, `Info`, `SetEnabled`,
`EncodePageRef`, `DecodePageRef`, `FetchPage`, `InstallScript`, `RemoveScript`) it has additive wrappers the API
handlers and tasks should use, because they check `enabled`, fill empty slices and route covers through the proxy:
`Search(ctx,id,q)`, `Detail(ctx,id,item)`, `Sections`, `Explore`, `Ebook(id)` / `Comic(id)` (fetchers for tasks),
`PageURLs(ctx,id,item,chapter)` → `[{index,url:"/api/sources/{id}/page?ref=…"}]`, `FetchCover(ctx,id,ref)`,
`Settings(id)`, `ApplySettings(ctx,id,values)`, `RunAction(ctx,id,action)`.

- Enabled flags persist in the store (`source_state`, source `_registry`, key `enabled`); default on.
- Page and cover refs are `base64url(payload).base64url(HMAC-SHA256[:16])`, keyed per source id, with the key in the
  store (`_registry/refKey`), so refs survive restarts and cannot be forged or replayed against another source.
- Sources implementing `CoverFetcher` (today: `opds`, whose covers may need credentials) get their `coverUrl`
  rewritten to `/api/sources/{id}/cover?ref=…`; others return direct https cover URLs.

## zlib — Z-Library

Code: `server/internal/sources/zlib/` (+ `httpx/browser.go`, `cookiestore/`). Port of the owner's skill scripts,
reworked onto the JSON **eapi** the official apps use (reference: the owner's `ebook-client` TS library).

- **Transport.** DiamWall rejects non-browser TLS/HTTP2 fingerprints: Go `net/http` and curl get **HTTP 517**
  "Access Denied | DiamWall". Requests go through `bogdanfinn/tls-client` with a Chrome profile matching our fixed
  Chrome 146 User-Agent (`httpx.ProfileFor`; profile and UA must agree). No browser and no solver are needed. The
  first request gets **307 to the same URL** with a `__diamwall` cookie (5 min); the client follows it once with the
  cookie. Any later 307/513/517 or DiamWall page → `source_needs_verification` (action `verify` = the `check`
  re-test), a log line, no retry loop. Proxy: `Config.ProxyURL("zlib")` (default `HTTPS_PROXY`).
- **Pacing.** Every call leaves from the server (one IP, one account), and Z-Library answers bursts with HTTP 429.
  Calls start at least 1.2 s apart. A 429 is per mirror host (Z-Library has throttled `zh.z-library.sk` for hours
  while `z-library.sk` answered the same account): that host is paused for 60 s (or its `Retry-After`), doubled
  for every further 429 from it up to 30 min (429s of calls already in flight count once), reset by its first
  success, and the call goes on to the next mirror that is not paused (the 中文热门 section is pinned to `zh.` and
  has no fallback). Only when every mirror is paused does a request fail, at once, with 「请求太频繁，请 N 秒后再试」/
  「暂时限制了访问，请 N 分钟后再试」 (`rate_limited`, action 重试), so retries do not extend the pause.
  Explore lists are cached 30 min, details 6 h, searches 10 min (`srcutil.Memo`, which also merges identical
  concurrent calls); a download drops the cached 下载记录.
- **Solver.** `zlib.Deps.Solver` is an optional hook kept for the registry signature; it is `nil`-safe and the
  eapi path never calls it. FlareSolverr is not needed for Z-Library.
- **Calls.** `POST /eapi/user/login` (form `email`,`password`) → `user.id`, `user.remix_userkey` → cookies
  `remix_userid`/`remix_userkey` on `.z-library.sk` (42 days, `data/sources/zlib/cookies.json`, 0600) and the same
  values as `remix-userid`/`remix-userkey` headers. `POST /eapi/book/search` (form `message`, `page`, `limit`=25,
  `extensions[]`, `languages[]`, `yearFrom`, `yearTo`) → `books[]` + `pagination.total_pages/total_items`.
  `GET /eapi/book/{id}/{hash}` → detail. `GET /eapi/book/{id}/{hash}/file` → `file.downloadLink` (CDN, e.g.
  `cdl.ncdn.ec`), fetched with the plain proxy-aware client, Range resume. `GET /eapi/user/profile` →
  `downloads_today`/`downloads_limit` (status row 今日下载 n/m). Application errors come back as HTTP 400
  `{"success":0,"error":"…"}` (e.g. 拒绝访问 without login, 无效哈希).
- **Ids.** Item id `{id}-{hash}`; one variant per item, id = extension (`epub`). Items carry `MD5` and the first
  ISBN of `identifier` for library matching.
- **Login.** `ZLIB_EMAIL`/`ZLIB_PASSWORD` read from `ZLIB_ENV_FILE` at login time only (dev:
  the ebook-search-download skill's `scripts/.env/zlib`); never stored in the DB or logged. Login happens
  automatically (logged) when no `remix_userkey` cookie exists; a logged-out answer drops the cookies →
  `source_needs_login`.
- **Account pool** (`zlib/pool.go`). Every account has its own daily download quota, so the source can hold
  several: `ZLIB_ENV_FILE` gives the first (main) account, `ZLIB_POOL_FILE` the rest, as JSON
  `{"accounts":[{"email":"…","password":"…"},…]}` (file outside the repo, mode 600, read at use time; an account
  already named by `ZLIB_ENV_FILE` is not added twice, and a file that cannot be read or parsed is an error, not
  a silent fallback). With no pool file the behaviour is exactly the single-account one.
  Per account: its own cookie jar (`data/sources/zlib/accounts/<sha256(email)[:12]>.json`; the main account keeps
  `cookies.json`), its own fingerprinted client, lazy login and its own profile (`downloads_today`/`downloads_limit`
  + when it was read). Logs and status carry 「账号 N」 and a masked email only, never the address or the password.
  - *Search, details, explore* use the first account that is logged in or can log in (the main one in practice);
    login failures skip to the next. 下载记录 and 为你推荐 are that account's lists.
  - *Downloads* take the first account whose known remaining quota is > 0; a quota that was never read or is older
    than 30 min is read first. `{"success":0,"error":"Daily download limit reached"}` on `/file` marks that account
    used up and the next one is tried in the same request. A used-up account is left alone until the daily reset
    (00:00 UTC) or 3 h, whichever comes first, then its profile is read again. When no account has quota:
    `source_limit` 「Z-Library 今日下载额度已用完，N 个账号都用完了，明天 08:00（北京时间）恢复」 and no call to the site.
- **Status / 账号池.** With more than one account the status details show 「账号池：N 个，可下载 M 个，今日剩余 K 次」 and one
  row per account (masked email · 今日 n/m · 已用完 / 未登录); with a single account the old 登录状态 / 今日下载 rows. The
  `login` action logs in every account of the pool, `logout` drops every session.
- **Actions.** States: `needs_setup` (no credentials), `ok` (logged in, or credentials set and not logged in yet: the first use logs in, message 「还未登录，第一次使用时自动登录」), `error` (last failure).
  Actions `check` (probes every mirror's `/eapi/info/languages` through the fingerprinted client, switches away from a
  dead current mirror), `login`, `logout`. Settings: `mirror` (`ZLIB_MIRRORS`, default `zh.z-library.sk`,
  `z-library.sk`); the account row is read-only.
- **Tests.** `go test ./internal/sources/zlib/` uses `testdata/` (live eapi answers with account fields removed,
  synthetic `login.json`/`file.json`, DiamWall 307/517 pages). Live:
  `ZLIB_ENV_FILE=… go test -tags live -run Live -v ./internal/sources/zlib/` (search + detail; add
  `ZLIB_LIVE_DOWNLOAD=1` to fetch the smallest result and test Range resume — uses one download of the quota).
  `pool_test.go` drives the pool (选择/轮换/用完/重置) against a fake eapi server, with no network and no real quota.
- **Live result 2026-12-04, dev machine via a local HTTP proxy:** login OK, search 三体 → 25 items / 167 pages, detail OK,
  file link → `cdl.ncdn.ec`, 382 KB EPUB downloaded (ZIP magic), resume from offset OK, status 今日下载 2/10.
  Not yet run from the server host (expected to work the same; no solver involved).
- **Production 2026-12-05:** 5-account pool on the server (`ZLIB_POOL_FILE=/opt/bookhub/zlib-pool.json`), all logged in.

## annas — Anna's Archive

Code: `server/internal/sources/annas/` (`annas.go` parsing + strategies, `transport.go` DDoS-Guard flow).

- Search `GET {mirror}/search?q=&ext=&lang=&sort=&page=` → result blocks parsed by the title link
  (`a.js-vim-focus` → `/md5/{md5}`), author/publisher links (icons `mdi--user-edit` / `mdi--company`) and the info line
  `English [en] · EPUB · 0.5MB · 2011 · 📕 Book (fiction) · …`. Detail `GET /md5/{md5}`. Item and variant id = MD5.
- Download strategy is a setting (`download`), never an automatic fallback: `libgen` (default without a key: resolve
  the MD5 through the LibGen source's current mirror, see below) or `fast` (default with `ANNAS_ARCHIVE_KEY`:
  `GET /dyn/api/fast_download.json?md5=&key=` → `download_url`; "no downloads left" → `source_limit`).
- Mirrors: `ANNAS_MIRRORS`, default `annas-archive.gl`, `.pk`, `.gd` (2026-12-04: `.org`/`.se`/`.in`/`.pm` do not
  resolve or connect, `.li` is a parked domain — detected and reported as a mirror failure).
- **DDoS-Guard.** Every mirror request (search, `/md5/`, `fast_download.json`) goes through `httpx.Browser` (Chrome TLS
  profile) with a `cookiestore` jar in `data/sources/annas/cookies.json` and the solver's User-Agent + client hints in
  `browser.json` (both 0600; the clearance is bound to them). A challenge is the `302` to `?check=1` with
  `server: ddos-guard`, or a page titled DDoS-Guard / under `/.well-known/ddos-guard/` (JS challenge 403, manual captcha).
  Flow on a challenge: solve once with the configured solver (session `bookhub-annas`, the source's proxy passed along),
  merge its cookies, rebuild the client with its headers, repeat the request once (info log lines "challenge, solving" /
  "cleared"). Concurrent requests share one solve. Failures, no further retries:
  - no solver → `unavailable` "需要配置 FLARESOLVERR_URL 才能通过 Anna's Archive 的 DDoS-Guard", action settings; status `needs_setup`;
  - solver error, or the browser itself ends on the DDoS-Guard page (manual captcha) → `source_needs_verification`
    "DDoS-Guard 要求人工验证，自动验证未通过" / "…验证失败", action verify; status `needs_verification`;
  - still challenged after the repeat → `source_needs_verification` "…验证后仍被拦截".
  Action `verify` solves the current mirror explicitly. The state clears on the next request that gets through.
- Mode: cookie reuse in the Go client, not FlareSolverr-fetched HTML. The live test could not compare the two (no
  solve succeeded, below); cookie reuse is what `solver.Solution` exposes, and it keeps one parser/transport path.
- Status rows: 当前镜像, mirror check results, 会员密钥 (set, N chars), 下载方式, DDoS-Guard 验证 (solver name or 未配置).
  Actions `check`, `verify`.
- **Live 2026-12-04 (server host, direct egress):** curl and the Go client get `302 → ?check=1 → 403` JS challenge.
  FlareSolverr 3.5.2 (Chrome 152, headless) "solves" in ~14 s but ends on DDoS-Guard's **manual captcha** ("could not
  verify your browser automatically") on `.gl` and `.pk` (`.gd` timed out), also through the Cox residential proxy —
  so it is browser detection, not the IP. shield-bypass (Patchright) from the dev machine also stayed on the DDoS-Guard
  page. Search/detail therefore return `source_needs_verification` today. `FLARESOLVERR_URL` is the base URL
  (`http://172.18.0.1:8191` on the server host); the solver appends `/v1`.

## libgen — Library Genesis

Code: `server/internal/sources/libgen/`. Plain client; mirrors `LIBGEN_MIRRORS`, default `libgen.li`, `.vg`, `.la`,
`.bz` (2026-12-04: `.rs`/`.is`/`.st`/`.gs` do not connect).

- Search `GET {mirror}/index.php?req=&res=25&columns[]=t,a,s,y,p,i&objects[]=f&topics[]=l,f,c&curtab=f&page=` → table
  `#tablelibgen` (title, authors, publisher, year, language, pages, size, ext, mirror links with the MD5); page count
  from the `Paginator("paginator_example_top", N, …)` script. Filter `topics` (l 非小说, f 小说, c 漫画, m 杂志).
- Detail `GET /ads.php?md5=` (Title / Author(s) / Publisher / Year / ISBN lines, cover `/fictioncovers/…`, the
  one-time `get.php?md5=&key=` link) + `GET /json.php?object=f&md5=` (filesize, extension). Item/variant id = MD5.
- Fetch (`libgen.Resolve`, also used by `annas`): fresh `ads.php` → `get.php` → **307 to `cdnN.booksdl.lc`** →
  file with `Content-Disposition` filename; the CDN supports `Range` (206). The first response is opened inside
  `Fetch`, so a refusal fails before the task writes anything; resumes reuse the CDN URL.
- Errors: unreachable mirror / HTTP status → `source_error` with action 检测镜像 (settings); a page instead of the
  file → `source_error` with the page title in the log.

## mangadex — MangaDex

Code: `server/internal/sources/mangadex/`. Public API `api.mangadex.org`, honest User-Agent (`httpx.UA`; a fake
browser UA gets a 302 to an edge challenge).

- Search `GET /manga?title=&order[relevance]=desc&limit=20&offset=&includes[]=cover_art,author,artist&contentRating[]=`
  `&hasAvailableChapters=true&availableTranslatedLanguage[]=<languages>` (only titles with readable chapters; filters
  `contentRating` default safe+suggestive, `status`). Title prefers the configured languages (alt titles).
- Detail `GET /manga/{id}` + the whole feed `GET /manga/{id}/feed` (500 per page, `translatedLanguage[]` from the
  `languages` setting, default `zh,zh-hk,en`), one chapter per number (preferred language, then earliest upload),
  external/unavailable chapters dropped, oldest first; title "第N卷 第N话 标题"; group = scanlation group.
- Pages `GET /at-home/server/{chapterId}` → `baseUrl/data|data-saver/{hash}/{file}`; page refs keep
  `chapter/mode/hash/file`, the base URL is cached 10 min per chapter and resolved again after that. Setting
  `dataSaver` uses the compressed images. Covers: `uploads.mangadex.org/covers/{id}/{file}.512.jpg` (direct).
- Explore sections 最近更新 / 最受欢迎 / 新作. Ids are UUIDs (validated).

- Explore (one page of ~100 brief `books[]` each — id, hash, title, author, cover; detail fills the rest):
  `GET /eapi/book/most-popular` answers for the site it is asked on, so 中文热门 asks `zh.<domain>` and 外文热门 the
  main domain (the session cookies cover both); 为你推荐 `/eapi/user/book/recommended` is personal, built from the
  account's downloads; 下载记录 `/eapi/user/book/downloaded?page=&limit=` is the account's history (paged).
  Repeated title + author are dropped. `/eapi/book/recently` answers an empty list, so it is not offered.

## baozi — 包子漫画

Code: `server/internal/sources/baozi/`. Chosen as the Chinese comic source (research/readers.md §5): plain HTML, no
login, no JS, no signed API (拷贝漫画's app API needs rotating HMAC headers and answered "请升级到最新的APP"; it stays a
Venera-script candidate).

- Mirrors (setting `mirror`): `www.twmanga.com` (default), `www.baozimh.com`, `cn.baozimh.com`; the latter two answer
  403 from the dev machine's exit. Search `GET /search?q=` → `div.comics-card` (one page of results). Detail `GET /comic/{slug}`
  → title, author, tags (first tag = 连载中/已完结 → 状态 row), description, cover, chapter links
  `/user/page_direct?comic_id=&section_slot=&chapter_slot=` (chapter id `{section}_{chapter}`, sorted by slot).
- Explore: the front page's sections (熱門漫畫, 推薦國漫/韓漫/日漫, 熱血漫畫, 最新上架, 最近更新), split at
  `h2.catalog-title`, cards parsed like search; section id = index; the parsed page is kept 10 min; one page each.
- Pages: `page_direct` redirects to the reader host (`www.twbzmg.com/comic/chapter/{slug}/{s}_{c}.html`); images are
  `amp-img#chapter-img-*` `data-src` on `s1.bzcdn.net`; a chapter split over `{s}_{c}_2.html`… is followed (up to 30
  parts) via its 下一页 link. Images need no Referer. Page refs are image URLs restricted to the hosts in
  `imageHosts`. Covers `static-tw.baozimh.com/cover/…` (direct).

## opds — remote OPDS 1.x catalog

Code: `server/internal/sources/opds/`. One configurable catalog (settings `url`, `search`, `title`, `username`, `password` —
password never returned). `needs_setup` until a URL is set; action `check` loads the root feed.

- Search via the `search` setting when set (a template with `{searchTerms}`, for catalogs whose advertised
  OpenSearch description is broken — Project Gutenberg's 404s; use `https://www.gutenberg.org/ebooks/search.opds/?query={searchTerms}`),
  else the root feed's `rel="search"` (OpenSearch description → the atom `Url` template, or a direct atom template); `{searchTerms}` filled, optional parameters emptied; page N follows `rel="next"`.
- Explore: navigation entries of the root feed are the sections (id = base64url of the feed URL).
- Book feeds: a catalog may list each book as a navigation entry to the book's own feed of editions (Gutenberg).
  Such an entry is an item (id = base64url(book feed URL + "\n")) in search results, and in section pages when it has
  an author or an image (category entries have neither); its detail merges the editions' acquisition links in feed
  order. Short plain-text `content` stands in for a missing author; `data:` thumbnails are not covers: such an item's cover
  ref is `bookfeed:<book feed URL>`, and the cover proxy reads that feed's image link (cached per feed) when the cover
  is shown.
- Item id = base64url(feed URL + "\n" + entry id); detail refetches that feed and finds the entry. Variants = plain /
  open-access acquisition links (buy/borrow skipped), id = link index; format from the MIME type (or extension).
  OPDS-PSE stream links (`pse:count`, `{pageNumber}`) become one chapter "全本" for online reading.
- Every link must stay on the catalog's host (credentials are sent only there); covers go through the registry's
  cover proxy for the same reason. 401 → `source_needs_login` with action 打开设置.

## sample, sample-comic — offline test data

Code: `server/internal/sources/sample/`. Serve `data/sample/books` and `data/sample/comics` from
`scripts/sample-library.sh`; an empty query lists everything; ids are base64url file/folder names (no path
traversal). The ebook `Download` leaves `Format` empty so the format registry detects it (`not-a-book.epub` is an HTML
file on purpose). Registered only when `data/sample` exists, so production servers do not list them.
