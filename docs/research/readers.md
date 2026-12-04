# Research: reader UX, page curl, comic sources, source plugins

Date: 2026-12-04. Inputs: foliate-js upstream, Readest's foliate-js fork, Readest page-curl docs/code, Legado
`SimulationPageDelegate` (from a fork; see below), Venera runtime and source scripts, endpoint probes from the dev machine
through the proxy. Claims marked *(unverified)* come from memory of the projects, not from a check made here.

## 1. Licenses and what we may reuse

| Project | License | Use in 书库 |
|---|---|---|
| foliate-js (johnfactotum/foliate-js) | MIT | Vendor (see §2). Vendored zip.js is BSD-3, fflate MIT, PDF.js Apache-2.0 |
| readest/foliate-js (Readest's fork) | MIT (LICENSE unchanged) | **Vendor this one**: same API plus much more (§2) |
| Readest app | AGPL-3.0 | Ideas only. Do not copy code (`pageCurl.ts`, `capturedTurn.ts` …) |
| StPageFlip / `page-flip` (Nodlik) | MIT, last commit 2024-01 | Usable for two-page book spreads (§3) |
| turn.js | non-OSI (NOASSERTION; v4+ commercial) | Do not use |
| Legado / 阅读 | GPL-3.0 (upstream repo emptied, see below) | Re-implement the curl math from its description. Do not copy code |
| KOReader, Koodo Reader | AGPL-3.0 | Ideas only. KOReader's sync protocol is worth supporting (§6) |
| Mihon | Apache-2.0 | Ideas only. Extensions are Android APKs and cannot run in Go |
| Kotatsu, Venera | GPL-3.0 | Venera's **script API** can be reimplemented (§5). Do not bundle `init.js` |
| venera-configs (source scripts) | no license file | Install at runtime from the user's own URL. Do not commit them to the repo |

Legal note: `gedoor/legado` main now contains only a notice that the project was removed after an infringement
case brought by 阅文 (2026). The code survives in forks (e.g. `Luoyacheng/legado-E`). Implication for 书库: keep
online sources as **user-installed plugins**, ship none that target piracy sites, and keep everything private
(no public instance).

## 2. foliate-js: API and how to vendor it

### Recommendation: vendor readest/foliate-js at a pinned commit

- Upstream `johnfactotum/foliate-js` HEAD `78914aef` (2026-05-01): ~7.1k lines; paginator 1.1k lines.
- Readest fork `readest/foliate-js` HEAD `74f36c98` (2026-12-04): paginator 5.6k lines. It adds continuous scroll across
  sections (`no-continuous-scroll` opts out), per-side margins, `turn-style` = `slide`/`curl` page turns built on the
  View Transitions API, including finger scrubbing; it also adds section chunking (`section-chunks.js`) and
  fixed-layout `flow`, `scroll-direction`, `spread`, `scale-factor` and `lock-pan-x` (webtoon-style scrolling for
  CBZ/PDF). It is still MIT.
- Upstream README: "no release yet … include as a git submodule". Both forks change their APIs without notice.

How: copy the tree into `reader/vendor/foliate-js/` (no submodule; the owner commits plain files). Keep
`LICENSE` and add `reader/vendor/foliate-js/VENDOR.md` with: source URL, commit hash, date, and the list of local
patches. Do not edit vendored files in place except through patches listed there. The reader package
(`reader/`) bundles it with Vite/rollup into one self-contained ESM bundle and PDF.js worker for web and the iOS WebView.
PDF.js (`vendor/pdfjs`) is large: load it lazily, only for PDFs.

### API surface we will use (from `view.js`, `paginator.js`, `fixed-layout.js`)

- `<foliate-view>`: `open(fileOrBlobOrUrlOrBookObject)`, `init({ lastLocation, showTextStart })`, `close()`,
  `goTo(href|index|cfi)`, `goToFraction(f)`, `prev()/next()/goLeft()/goRight()`, `select(target)`,
  `getCFI(index, range)`, `resolveCFI`, `getSectionFractions()`, `getTOCItemOf`, `addAnnotation(a, remove)`,
  `deleteAnnotation`, `showAnnotation`, `search(opts)` (async generator) / `clearSearch()`,
  `initTTS(granularity, highlight)` → `view.tts` (returns SSML; we speak it), `history` (back/forward).
- Events on the view: `relocate` (`{ cfi, fraction, location:{current,total}, tocItem, pageItem, section, time, range }`),
  `load` (`{ doc, index }`: hook selection, tap zones and styles into each section iframe), `link`,
  `external-link` (cancelable), `draw-annotation` (`{ draw, annotation, doc, range }`; use `Overlayer.highlight`,
  `underline`, `squiggly`…), `show-annotation` (tap on a highlight), `create-overlay`.
- Renderer (`view.renderer`): reflowable `foliate-paginator`. Its attributes include `flow` (`paginated`|`scrolled`),
  `gap`, `margin*`, `max-inline-size`, `max-block-size`, `max-column-count`, `animated`; the fork also has `turn-style`.
  Fixed layout uses `foliate-fxl` with `zoom`, `spread` and the fork's `flow`. Use `renderer.setStyles(css)` to apply
  themes, fonts, size, line height and margins. `::part(filter)` applies filters to the book only (dimming without
  touching highlights).
- Book interface (implement it to add formats): `sections[{load, unload, createDocument, size, linear, cfi, id}]`,
  `dir`, `toc`, `pageList`, `metadata`, `rendition.layout`, `resolveHref`, `resolveCFI`, `isExternal`,
  `splitTOCHref`, `getTOCFragment`. CBZ goes through `comic-book.js` and is fixed layout. Extra formats (TXT, CBR/CB7)
  can be served by the server converted to EPUB/CBZ, or implemented as a book object.
- Security: EPUB scripts are not supported. Serve the reader page with a CSP that blocks scripts except `'self'`
  (`blob:` iframes share origin). The same applies inside the iOS WebView.
- Font deobfuscation uses Web Crypto SHA-1. That needs a secure context: https on the server host, `localhost` in dev; the
  WebView must load from https or from a file/bundle origin that counts as secure.
- Progress: store the CFI + fraction from `relocate`. Sync is last-writer-wins with a device and timestamp; show
  "已在另一台设备读到 x%，是否跳转" instead of jumping silently.

## 3. Realistic page curl (仿真翻页) that follows the finger

### What the big readers do

- **Legado** draws on a native canvas with three bitmaps (current, next, previous). From the touch point T and the
  nearest corner C (`calcCornerXY`) it computes: the midpoint M of TC; two Bezier control points on the page edges
  where the perpendicular bisector of TC meets them (`control1 = (Mx - (Cy-My)^2/(Cx-Mx), Cy)`,
  `control2 = (Cx, My - (Cx-Mx)^2/(Cy-My))`); starts `start1/start2` half a segment further out; `end1/end2` as
  intersections of T–control lines with the start1–start2 line; vertices at the curve quarter points. It clamps T so
  start1 stays inside the page width. Draw order:
  1. current page clipped *outside* the curl path;
  2. next page clipped to the region between the two Bezier curves, with a linear-gradient shadow along the fold;
  3. a shadow cast by the lifted flap;
  4. the flap back: the current bitmap reflected across the fold line (matrix from the fold angle), washed out with a
     color matrix and a gradient. Middle-height drags force `touchY` to the bottom edge, so the page turns flat
     instead of diagonally. On release, a scroller animates T to beyond the opposite edge (commit) or back to the
     corner (cancel).
- **Readest** (AGPL; approach only): on mobile it captures page bitmaps natively (Android PixelCopy, iOS
  `WKWebView.takeSnapshot`) and renders a **64-strip mesh** in WebGL/Metal (rotation pi/65 per hinge, bend band 0.7
  times the page width, perspective). It keeps at most 3 resident pages and invalidates the cache on theme or reflow
  changes and on annotation redraw. Capture costs about 45–85 ms per page on a Xiaomi 13. On web/desktop it uses
  **View Transitions**: the browser rasterises the outgoing page as `::view-transition-old`, which animates over the
  live incoming page. Finger-tracking works by pausing the pseudo animations and setting `currentTime` from drag
  distance. Their curl here is only a moving radial-gradient mask, because a flat snapshot cannot bend.
- **StPageFlip** (MIT): book-style flip with soft and hard pages, corner grab, and shadows. It has a canvas mode
  (images) and an HTML mode (DOM pages using clip-path plus transforms). Portrait mode shows one page. Good for comic
  spreads and covers. Its fold is flat (no bend).

### Recommended design for 书库 (`reader/src/turn/`)

One `TurnController` (pointer tracking, direction lock, velocity, commit/cancel, haptic tick at commit threshold,
tap zones) drives one of the registered `TurnRenderer`s: `none`, `cover` (覆盖), `slide` (滑动), `curl` (仿真),
plus `scroll` (上下滚动, no turn renderer: renderer `flow=scrolled`). Renderer interface:
`begin({from, forward, grab}) → move(point) → release(velocity) → Promise<'commit'|'cancel'>`.

The curl geometry is a clean-room TypeScript module (`curlGeometry.ts`, pure functions, unit-tested): Legado-style
Bezier fold plus clamps. It outputs the fold polygon, the flap transform (reflection matrix) and gradient stops.
Polygons approximate the Beziers with about 12 segments each, so both Canvas2D and CSS `clip-path: polygon()` can
use them.

Page pixels come from one of two places:

1. **Comics, PDF, fixed-layout (bitmaps already exist)**: Canvas2D curl. The current, next and previous page are
   decoded `ImageBitmap`s from the preload queue (PDF.js renders to canvas anyway). The flap back is the current page
   mirrored and washed out, as in Legado. Cost: one full-screen canvas redraw per pointermove, which is fine on
   iPhone. Double-page spreads use the same renderer hinged at the spine, or StPageFlip for a "book" look.
2. **Reflowable EPUB/MOBI/FB2 (text in an iframe; JS cannot read its pixels)**: use the **View Transitions** path
   that the vendored fork already wires (`turn-style`, scrub). We replace its radial mask with our fold polygon: on
   each move, set `clip-path` on `::view-transition-old(foliate-turn)` with
   `document.documentElement.animate({clipPath:[p,p]}, {pseudoElement, duration:1, fill:'forwards'})`. We draw the
   flap (paper colour plus shading) and both shadows in a `<canvas>` overlay that has its own `view-transition-name`,
   so it stays live above the snapshot. The incoming page is the real, live paginator. The text is pixel-exact, and
   there is no capture step or cache invalidation.
   Limits: the flap back shows plain paper and shading, not mirrored text. View Transitions need Safari/WKWebView
   18+ and Chrome 111+.
   - If mirrored text on the flap is required, spike option B: snapshot the section iframe into an
     SVG `<foreignObject>` (inline fonts and images as data URLs), `drawImage` it into the same Canvas2D curl.
     Canvas stays display-only (WebKit may taint it; no readback needed, no WebGL). Accept only if capture is under
     80 ms per page on an iPhone and fonts and highlights match. Decide by a 1-day spike. It is a design choice,
     not a runtime fallback.
   - Native capture (`react-native-view-shot` or `takeSnapshot` + base64 over the bridge) is not recommended: it
     needs a native module, and moving images over the RN↔WebView bridge costs more than the turn itself.
3. If a turn style cannot run (no View Transitions, say on an old WebView), the reader logs it, shows the toast
   "此设备不支持仿真翻页，已切换为覆盖翻页", and saves the changed setting. Nothing silent.

Other turn modes: `slide` and `cover` use the same View Transitions scrub (old snapshot translates; for cover the new
page stays still). `none` calls `next()` directly. `scroll` uses fork `flow=scrolled` (continuous across sections).
Comic webtoon uses `foliate-fxl` `flow=scrolled`, or our own virtualised image list (§4).

## 4. Reader UX to copy (what users expect)

- **Legado/阅读**: page animations 覆盖 / 滑动 / 仿真 / 滚动 / 无; a configurable 9-zone tap grid (each zone set to
  previous/next/menu/none); volume keys turn pages; the menu shows a top bar (title, source, more) and a bottom bar
  (chapter -/+, progress slider, 目录, 朗读, 界面, 设置); a brightness slider in the menu with "跟随系统"; per-theme
  backgrounds (white, 护眼 green/yellow, night, pure black), with the choice remembered for day and night separately.
- **Readest/foliate**: progress slider with the chapter name preview while dragging; footer shows page x/y in
  chapter, time left in chapter; long-press selection → 高亮(colours)/下划线/笔记/复制/搜索/词典;
  annotations list grouped by chapter; search results list with context, tapping one jumps there and highlights it.
- **KOReader**: per-book settings override global ones; reading statistics; the kosync progress protocol (§6).
- **Mihon/Tachiyomi** (comics): viewers Paged LTR / Paged RTL / Paged vertical / Webtoon / Continuous vertical
  (webtoon with gaps); tap layouts (L-shape, Kindle, edge, left-right; invertible); scale modes (fit screen, fit
  width, fit height, original, smart fit); crop borders; split or rotate wide double pages; preload N pages; a
  chapter transition page ("下一章：…，已下载/未下载"); long-press a page to save or share it; per-series reading
  mode remembered. *(from memory, unverified)*
- **Venera/Kotatsu**: gallery LTR/RTL/TTB and continuous LTR/RTL/TTB modes; double page in landscape with "first page
  alone" toggle; double-tap zoom; auto page turn with interval; per-comic mode memory. *(from memory, unverified)*

Mapping onto the 书库 requirements:

- Comic reader modes: single (paged, LTR/RTL), double (spread, cover alone), webtoon (virtualised vertical list).
- Pinch zoom and double-tap zoom.
- Preload: next 3 and previous 1 pages, plus the first pages of the next chapter.
- Curl through the Canvas2D renderer.
- Brightness: in the app, `expo-brightness` through a bridge message. On web, a dim overlay on `::part(filter)`
  (browsers cannot set screen brightness).

## 5. Comic sources

Probed from the dev machine via the proxy on 2026-12-04:

| Source | Access | Probe result | Recommendation |
|---|---|---|---|
| MangaDex | Public JSON API `api.mangadex.org` (search, feed, `at-home/server/{chapterId}` for image base URL) | 200 with honest UA (`bookhub/x.y`); **302 to an edge challenge with a fake browser UA** `Mozilla/5.0` | Native Go source. Send an honest User-Agent. Respect rate limits (~5 req/s, at-home reports) |
| 拷贝漫画 copymanga | App API `/api/v3/...` on rotating hosts; `api.copy-manga.com/api/v3/system/network2?platform=3` returns current API hosts (today `t66y.com`). Needs app headers: version, device, pseudoid, region, `x-auth-timestamp`/`x-auth-signature` (HMAC), umstring | network2 200; plain call to search returns code 210 "请升级到最新的APP" | Moving target. Run it through the Venera script (community-maintained), not native Go |
| 包子漫画 baozimh | Simple HTML + `amp_comic_list` JSON; images `static-tw.baozimh.com` | `www.baozimh.com` **403** from this exit (nginx); mirror `www.twmanga.com` 200 | Venera script; mirror host configurable; recheck from the server host |
| 漫画柜 manhuagui | HTML; chapter image list is packed JS (LZString + p,a,c,k,e,d) that needs JS eval; images on `*.hamreus.com` need `Referer: https://www.manhuagui.com/` | 200 | Venera script (needs JS anyway) |
| Komga | REST `/api/v1/series`, `/series/{id}/books`, `/books/{id}/pages/{n}`, thumbnails; OPDS v1.2/v2; Basic auth or API key | not probed (self-hosted) | Native Go "remote library" source |
| Kavita | REST `/api/Account/login` (JWT), `/api/Series/v2`, `/api/Reader/image`; OPDS at `/api/opds/{apiKey}` | not probed | Native Go source, or the generic OPDS one |
| OPDS (Calibre-web, Komga, Kavita, Gutenberg, Standard Ebooks…) | Atom/OPDS 1.2 and OPDS 2 JSON; OpenSearch | — | One generic Go OPDS source covers ebooks and comics. 书库 should also **serve** OPDS so KOReader and others can browse it |

### Running Venera's JS sources in Go with goja: feasible

- The Venera script format: one file holding `class X extends ComicSource { name, key, version, url, init(), account
  {login, logout}, explore[], category, categoryComics.load, search.load, favorites, comic.loadInfo, loadEp,
  getImageLoadingConfig, onImageLoad (descramble), settings{} }`. The host instantiates it with `new X()`.
- All host calls funnel through **one function**, `sendMessage({method, ...})`, defined by the host:
  `http` (async; `fetch` and `Network.get/post/...` are built on it), `html` (DOM parse plus querySelector, text,
  attrs, children, siblings, …), `convert` (utf8/gbk/base64, md5/sha1/sha256/sha512, hmac, aes-ecb/cbc/cfb/ofb,
  rsa), `cookie` (set/get/delete per URL), `load_data/save_data/delete_data`, `load_setting`, `isLogged`, `random`,
  `uuid`, `delay` (setTimeout), `log`, `compute`, `image` (crop/copyRange/fillImageAt, used to descramble pages),
  `UI` (dialogs, loading, message, launchUrl), clipboard, `getLocale`, `getPlatform`. That is ~25 methods. Go has
  them all: net/http + cookiejar, `golang.org/x/net/html` + `github.com/andybalholm/cascadia` (CSS selectors),
  `x/text` GBK, crypto/*, `image/draw`.
- **Checked here**: goja (`github.com/dop251/goja`) compiles Venera's `init.js` and `copy_manga.js`, `baozi.js`,
  `manhuagui.js`, `manga_dex.js`, `_template_.js` with no syntax errors. They use classes, class fields, static
  fields, async/await, spread, getters, and template literals. **Catch:** goja HEAD (2026-12) requires Go 1.26. Pin
  `dc0ad5d0dc92` (2026-10-01, `go 1.25.0`) or move the server to Go 1.26. Running the scripts was not done here: the
  sandbox blocked executing downloaded third-party JS. The first implementation task should run them in a test.
- Our own `init.js`: write a **clean-room** shim from the documented API (`doc/comic_source.md`) instead of bundling
  Venera's GPL `init.js`, so the 书库 repo stays under our licence.
- Sandbox and runtime rules:
  - One `goja.Runtime` per installed source, owned by one goroutine (goja is not thread-safe). Calls are serialised
    through a channel. Promises are resolved by a small event loop: Go goroutines do the I/O, and results go back to
    the VM goroutine.
  - Every call has a context deadline and uses `vm.Interrupt()` on timeout. goja has no memory limit, so cap response
    body size (e.g. 20 MB) and the HTML node count, and restart the VM if a call leaves it stuck.
  - No filesystem and no process access. `http` goes through the shared Go client (honours `HTTPS_PROXY`,
    FlareSolverr opt-in per source), with an optional allowlist of hosts declared per source.
  - `UI` dialogs return an error ("该书源需要在设置中填写…"). Login fields come from the source's `settings` and
    `account`, entered in our settings sheet.
  - Every failure is surfaced as a log line plus a toast with an action (重试 / 打开书源设置). No automatic
    retry layers.
- Install flow: the user pastes a script URL or an index URL (venera-configs `index.json` format: name, fileName,
  version). The server stores the scripts in `data/sources/`; a version bump shows "可更新".

## 6. Source plugin interface (ebook + comic, one registry)

`server/internal/source/registry.go` is the only list of sources. Each entry is a factory. Native Go sources
register themselves there. Installed Venera scripts become instances of one `venera` adapter.

```go
type Kind string // "ebook" | "comic"

type Info struct {
    ID, Name, Version string
    Kind              Kind
    Hosts             []string     // declared network hosts (allowlist + docs)
    Caps              Capabilities // Search, Explore, Login, Favorites, Download …
    Settings          []Setting    // rendered as a form in web/app
}

type Source interface {
    Info() Info
    Search(ctx context.Context, q Query) (Page[Item], error)          // keyword, filters, page
    Detail(ctx context.Context, itemID string) (*Detail, error)       // metadata + Variants (ebook) or Chapters (comic)
}

// Ebook sources (zlib, annas, libgen, opds) — a Variant is one file (format, size, lang).
type EbookFetcher interface {
    Fetch(ctx context.Context, itemID, variantID string) (*Download, error) // URL+headers or io.ReadCloser, filename, mime
}

// Comic sources (mangadex, komga, kavita, opds-pse, venera:*).
type ComicFetcher interface {
    Pages(ctx context.Context, itemID, chapterID string) ([]PageRef, error)
    FetchPage(ctx context.Context, p PageRef) (io.ReadCloser, string, error) // applies headers, descramble
}

// Optional capabilities via interface assertion: Explorer (categories/rankings), Authenticator (Login/Logout/Status).
```

Download → ingest pipeline (same for both kinds):

1. A task is created; progress goes out over SSE.
2. The fetcher streams the file into `data/cache/tmp`.
3. Ebooks: the format registry checks the file by magic bytes and moves it into the library folder.
   Comics: each chapter is packed as `CBZ` with `ComicInfo.xml` (series, number, title, writer, source URL, source ID)
   into `<library>/<series>/`.
4. The fsnotify watcher picks the file up, and the scanner indexes it into SQLite/FTS5.

Every item keeps its `source_id` + `item_id`, so 书库 can later check for new chapters (a low-frequency scanner,
shown in the 概览 page, not polling in clients).

Z-Library: reuse the logic in the owner's `ebook-search-download` skill scripts as a native Go source. Credentials are
loaded from the path set in config; their values are never logged.

Progress-sync extras worth adding later:

- A **kosync-compatible** endpoint, so KOReader e-ink devices sync with 书库: `POST /users/create`,
  `GET /users/auth` and `PUT/GET /syncs/progress[/:document]`, with the `x-auth-user`/`x-auth-key` headers and the
  document ID as the partial MD5 of the file. *(protocol from memory; verify against koreader-sync-server)*
- **OPDS** catalogue output.

## 7. iOS app implications

- mediahub-oss/app has none of `react-native-webview`, `expo-brightness`, `expo-keep-awake` or `expo-speech`. The
  owner's rule is to pre-ship native modules, so put them all in the **first IPA**. Everything after that (reader
  bundle, UI) ships OTA.
- The reader bundle runs inside the WebView, loaded from the app bundle or the server over https (a secure context
  for Web Crypto). App ↔ reader messages use one typed bridge (`postMessage` JSON): open, settings, relocate,
  haptic, brightness, toast, menu toggle. Haptics fire on the RN side from bridge events (turn commit, bookmark,
  selection).
- View Transitions in WKWebView need iOS 18+. Set the app's minimum iOS to 18.

## 8. Concrete next steps

1. Vendor `readest/foliate-js@74f36c98` into `reader/vendor/foliate-js` with VENDOR.md; build the reader bundle.
2. Write `curlGeometry.ts` (clean-room Legado math) with unit tests. Build the Canvas2D curl for comics first, since
   it has no capture problem.
3. Wire the reflowable curl onto the fork's View Transitions scrub, with our polygon clip and a flap canvas. Test it
   in Expo web (Chrome) and on an iPhone WebView.
4. Spike `foreignObject` capture only if the owner wants mirrored text on the flap.
5. Server: build the source registry, then the MangaDex, OPDS and Komga native sources and the zlib source, then
   the Venera adapter (goja pinned to `dc0ad5d0dc92` or Go 1.26), with a test that loads `manga_dex.js` and runs
   `search.load`.
