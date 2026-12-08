# Reader bundle

`reader/` builds one reader that both clients host, so reading behaves the same on the web and in the app.
Message and settings types: `shared/reader-protocol.ts` (single source; this document explains them).
Research: [research/readers.md](research/readers.md).

## 1. What the bundle contains

- **Text engine** (`reader/src/text/`) — foliate-js, vendored from `readest/foliate-js@74f36c98` into
  `reader/vendor/foliate-js/` (MIT, keep `LICENSE`, `VENDOR.md` lists commit, date and local patches; vendored
  files are only changed through patches listed there). Opens EPUB, MOBI, AZW3, FB2/FBZ, fixed-layout EPUB and
  (server-converted) TXT. The paginator runs with `no-swipe` and without its own animation; turns are ours (§5).
  The first page is laid out before anything else: the TOC is resolved and the second view used by animated
  turns (the ghost, §5) is created once the page is on screen.
- **Comic engine** — our own (`reader/src/comic/`): page images from `GET /api/files/{id}/pages/{n}` or the
  online-source page list (`book.pages`); a host without a page list may pass a CBZ as `book.url`, which is
  unzipped in the browser. Modes single / double / webtoon; LTR / RTL; fit 整页/宽度/高度/原始; pinch, ctrl+wheel
  and double-tap zoom; preload. Pages are `<img>` elements; turns paint decoded bitmaps on the overlay canvas.
- **PDF engine** — PDF.js (`pdfjs-dist`) renders pages to bitmaps at screen width and feeds them to the comic
  engine's page pipeline (same modes, same curl; the PDF outline becomes the TOC, hrefs `#page=N`). Loaded lazily
  from `dist/pdf/` (with `cmaps/` and `standard_fonts/`) the first time a PDF opens. No text selection in PDFs.
- **Turn engine** (`reader/src/turn/`) — `controller.ts` (pointer tracking on the top document and every book
  iframe, direction lock, velocity, long-press left to text selection, taps), `motion.ts` (finger → turn state,
  commit/cancel decision, settle and tap animations), `curlGeometry.ts` (clean-room fold: the dragged corner is
  mirrored across the perpendicular bisector of corner→finger, the paper stays attached at the hinge; pure
  functions, unit tests), `layerTurn.ts` (text: live DOM layers), `curlDom.ts` (text curl: flap and shadows as
  gradient layers), `paint.ts` + `canvasTurn.ts` (bitmaps: everything on one canvas).
- **Reader UI** — the reader draws its own chrome: top bar (back, title, bookmark, more), bottom bar (chapter
  −/+, progress slider with chapter preview, 目录, 设置, 搜索, 笔记), sheets for TOC / bookmarks / highlights,
  settings panel, search panel, selection menu (高亮颜色 / 下划线 / 笔记 / 复制 / 搜索), toasts. Hosts draw nothing
  over the reader; they provide persistence, haptics and brightness. The bars draw over the page and never resize
  it; the app keeps the safe area it sends at the largest seen per orientation, so the status bar coming and going
  with the menu does not re-lay out the book. Settings sheets are grouped cards (`ui/dom.ts` `section` / `line` /
  `seg`; theme tokens `group`/`card`/`ctl`); the tap-zone map sits centred in its card with 恢复默认 in the heading.
  Wide windows show sheets as side panels: 目录 on the left, the others on the right. With a mouse (hover + fine
  pointer, ≥ 760 px) a 22 px hot zone on each edge opens 目录 (left) or 主题与设置 (right) as a panel that closes
  when the mouse goes back to the page (typing in it keeps it open).

Output: `reader/dist/reader.html` — one self-contained file (JS and CSS inlined, about 420 kB) for text and
comic engines, plus `reader/dist/pdf/` (PDF.js + worker from `pdfjs-dist/legacy/build`, the polyfilled build older iOS Safari needs; loaded the first time a PDF opens). `npm run build` in `reader/` also copies `dist/` to
`server/internal/webui/reader/`, which the server serves at `/reader/` (`/reader/reader.html`).

## 2. Hosting

| | web | app |
|---|---|---|
| container | `<iframe src="/reader/reader.html">` same origin, full screen route `/read/:bookId` (`web/src/pages/Reader.tsx`; online chapters `/read-online/:sourceId/:itemId/:chapterId`) | `react-native-webview` loading a local copy of `reader.html` shipped with the app JS (`file://…/reader/reader.html`, with `pdf/` next to it for PDFs), never the server's page |
| host → reader | `iframe.contentWindow.postMessage(msg, origin)` | `webview.postMessage(JSON.stringify(msg))` |
| reader → host | `window.parent.postMessage(msg, origin)` | `window.ReactNativeWebView.postMessage(JSON.stringify(msg))` |
| book file (`book.url`) | `/api/files/{id}/content`, cookie (same origin), read in ranges | `file://` path of the app's cached copy, else `/api/files/{id}/content` read in ranges while the file downloads to the phone in the background (`Prepared.afterOpen`); direct cloud links download first |
| file requests | cookie (same origin) | `Authorization: <open.auth.header>` when the host gives `open.auth` (server URLs); none for `file:`, `blob:` and direct links |
| WebView file access | — | `allowFileAccess`, `allowFileAccessFromFileURLs`, `allowingReadAccessToURL` = a directory that holds both the reader copy and the book cache (props of the existing `react-native-webview`, no native change) |
| brightness | reader dims itself (overlay on the book only) | host sets screen brightness (`expo-brightness`) |
| haptics | ignored | `expo-haptics` per `haptic.style` |
| keep awake | Screen Wake Lock API inside the reader | `expo-keep-awake` while the reader route is open |

The reader detects the channel (`window.ReactNativeWebView` present → app) and listens for `message` on both
`window` and `document`. Every message is a JSON object `{ v: 1, type, … }`; requests that expect an answer
carry `id`, answers carry `replyTo`. Unknown types are logged and ignored.

Book bytes (`book.url`, a CBZ, a PDF, cached comic pages): `file:` URLs are read with `XMLHttpRequest` (WKWebView
allows it for a `file:` page with file access; `fetch()` does not take `file:` and reports status 0), PDF.js gets the
bytes as `data`; `blob:` and `data:` use `fetch`. **http(s) book files are read in byte ranges** (`src/remote.ts`):
one `Range` request for the first 256 KB gives the size; a file up to 3 MB is then fetched whole, a larger one stays
remote as a `RemoteFile` (`name`, `type`, `size`, `slice().arrayBuffer()` — all that zip.js and foliate's
EPUB/MOBI/CBZ readers call), so opening a 50 MB EPUB reads its central directory and the chapter on screen, not the
whole file. Missing 256 KB chunks of one read are fetched in one request and kept; `timing.rangeRequests/rangeBytes`
log what an open cost. PDF.js streams http(s) itself with range requests. The app's `file:` page reads the server
cross-origin, which the API allows for bearer requests (API.md "CORS"). Cookies go only to the reader's own origin, so a
direct link on another origin (OpenList `/d/…`, which redirects to the storage CDN) needs no CORS credentials.

Security: the server serves the page with a CSP that only allows `'self'` scripts (EPUB scripts never run), `blob:`
and `data:` for book resources, and the API origin for `connect-src`. Font deobfuscation needs Web Crypto,
so the reader must run in a secure context (https, a `file:` page in WKWebView, or localhost in development).

## 3. Messages

Host → reader:

| type | fields | effect |
|---|---|---|
| `open` | `book: { bookId, fileId, title, format, engine, url, pages?: PageList, direction }`, `auth?: { header: string }`, `locator?: Locator`, `settings: ReaderSettings`, `annotations: Annotation[]`, `serverProgress?: Progress`, `device: { platform: "web" \| "ios", safeArea: {top,bottom,left,right}, systemDark: boolean }` | load and show the book at `locator`; if `serverProgress` is newer than `locator` the reader asks before jumping |
| `settings` | `settings: ReaderSettings` | apply (theme, font, layout, turn mode) without losing position |
| `goto` | `target: Locator \| { href: string } \| { fraction: number }` | navigate |
| `turn` | `dir: "next" \| "prev"` | turn a page (volume keys, keyboard on web) |
| `search` | `query: string` | start an in-book search (results stream back) |
| `annotations` | `annotations: Annotation[]` | replace the annotation set (after a sync) |
| `annotationSaved` | `replyTo, annotation: Annotation` | answer to `annotationCreate` / `annotationUpdate` |
| `progressRemote` | `progress: Progress` | another device moved on (from SSE); the reader shows the 跳转 prompt |
| `appearance` | `systemDark: boolean, safeArea` | system theme / insets changed (web: the frame is `100lvh` from the top, edge to edge; `safeArea` is `env(safe-area-inset-*)` plus, at the bottom, the part under Safari's toolbar, re-sent on resize) |
| `toast` | `title, body?, error?` | show a toast inside the reader (host results such as 保存失败) |
| `close` | — | flush and emit `closed` |

`open.override` (optional) is the book's stored override; when it has keys besides `comic` the settings panel
shows 「仅对本书生效」 switched on.

Reader → host:

| type | fields | host does |
|---|---|---|
| `ready` | `version: string` | send `open` |
| `loaded` | `toc: TocItem[], meta: { title, authors, language }, pageCount?: number, timing?: { firstPageMs, fetchMs?, parseMs?, layoutMs?, bytes? }` | log `timing` (sent once the first page is painted; `firstPageMs` = `open` received → first page; the others for text books: bytes, container, first section) |
| `relocate` | `locator: Locator, percentage: number, chapter: string \| null, page: { current, total } \| null` | save progress (`PUT /api/books/{id}/progress`, debounced 2 s, and on `closed`). Sent only once the position has moved away from where the book opened (opening is not reading: an unread book stays 未读). `percentage` is where the page on screen starts (1 on the last page) |
| `settingsChanged` | `settings: ReaderSettings, scope: "global" \| "book", changed: Partial<ReaderSettings>` | merge `changed` into the global settings (`PUT /api/me/reader-settings`) or into the book's override (`PUT /api/books/{id}/reader-settings`) |
| `annotationCreate` | `id, annotation: Omit<Annotation,"id"…>` | `POST /api/books/{id}/annotations`, answer `annotationSaved` |
| `annotationUpdate` | `id, annotationId, patch` | `PATCH /api/annotations/{id}`, answer `annotationSaved` |
| `annotationDelete` | `annotationId` | `DELETE /api/annotations/{id}` |
| `finished` | — | sent when the reader turns onto the last page, or turns forward on it (a book that fits on its first screen); never on open. Host: save progress now with `finished: true` (`PUT /api/books/{id}/progress`, this device, last `relocate`), so the host's own `progress.updated` is not taken for another device |
| `cover` | `dataUrl: string` (PNG, PDF page 1) | `PUT /api/books/{id}/cover?source=client` once |
| `haptic` | `style: "light" \| "medium" \| "selection" \| "success" \| "warning"` | app: haptics |
| `brightness` | `value: number \| null` (0..1, null = system) | app: set / restore screen brightness |
| `keepAwake` | `on: boolean` | app: keep-awake |
| `menu` | `visible: boolean` | app: show/hide status bar and home indicator |
| `theme` | `bg: string, dark: boolean` | the current page colour, on open and on every theme change; web: paints the page behind the frame and `theme-color` (Safari's status bar and toolbar tint) in it while reading |
| `link` | `url: string` | open external link (system browser) |
| `openBook` | `bookId: number` | open that book (「继续阅读下一本」 on the comic end page, from `open.book.next`) |
| `error` | `code, message` | log; the reader already shows the error with an action |
| `turnFallback` | `from: TurnMode, to: TurnMode, reason` | no longer sent (text turns need no View Transitions any more); kept in the types until the hosts drop their handler |
| `closed` | — | navigate back |

`TocItem = { label: string, href: string, level: number, children?: TocItem[] }`;
`PageList = { count: number, url: (template) "/api/files/12/pages/{index}" | pages: { index, url }[] }`.

## 4. Settings model

```ts
ReaderSettings = {
  theme: "day" | "sepia" | "night" | "black",     // 白天 / 护眼 / 夜间 / 纯黑
  followSystem: boolean,                          // true: dayTheme in light mode, nightTheme in dark mode
  dayTheme: "day" | "sepia", nightTheme: "night" | "black",
  fontFamily: "system" | "serif" | "sans" | "kai" | "fangsong",   // 系统 / 宋体 / 黑体 / 楷体 / 仿宋 (system fonts only; a family the device lacks is dimmed and the panel says so); Latin books: 系统 / Charter / Helvetica / Palatino / Baskerville (themes.ts LATIN_STACKS)
  fontSize: number,        // px, 12–40, default 19
  lineHeight: number,      // 1.2–2.6, default 1.8
  paragraphSpacing: number,// em, 0–2, default 0.6
  letterSpacing: number,   // em, 0–0.2, default 0.02; CJK text only (hidden for Latin books)
  marginX: number,         // px, 0–64, default 20
  marginY: number,         // px, 0–80, default 20; from the page insets (below), the footer gets its own 22 px band
  layout?: 3,              // settings without it are migrated once: margins from the full safe area (24/32) → as here; publisherStyles → true
  textAlign: "justify" | "start",
  textIndent: boolean,     // 首行缩进: CJK 2em; Latin 1.5em, none right after a heading
  publisherStyles: boolean,// 保留原书样式, default true: the book's own typography; fontFamily…textIndent apply only when false
  turnMode: "curl" | "slide" | "cover" | "none" | "scroll",       // 仿真 / 滑动 / 覆盖 / 无动画 / 上下滚动
  tapZones: TapAction[],   // 9 zones, row-major 3×3; default [prev,menu,next, prev,menu,next, prev,menu,next]
  brightness: number | null, // 0..1, null = follow system
  keepAwake: boolean,
  footer: { page: boolean, progress: boolean, clock: boolean, chapter: boolean },
  comic: {
    mode: "single" | "double" | "webtoon",
    direction: "ltr" | "rtl",
    fit: "screen" | "width" | "height" | "original",
    coverAlone: boolean,   // double page: first page on its own
    turnMode: "curl" | "slide" | "none",
    preload: number,       // pages ahead, default 3 (1 behind)
    webtoonGap: number     // px between pages in webtoon mode
  }
}
TapAction = "prev" | "next" | "menu" | "none"
```

Global settings live at `/api/me/reader-settings`; per-book overrides (`Partial<ReaderSettings>`) at
`/api/books/{id}/reader-settings`. The reader's settings panel has 「仅对本书生效」; the host merges
`{...global, ...override}` before `open` (shallow: `comic` and `footer` are replaced as a whole). For comics the
reader saves mode/direction changes to the book's override automatically, because comics differ.
`settingsChanged.changed` carries only the changed top-level keys, so a global change never copies a book's
override into the global settings.

**Page insets.** The page content starts at `--inset-top` = safe top − 14 px and ends at `--inset-bottom` = safe
bottom − 16 px (`ui/style.css`): while reading the status bar is hidden, so only the camera cutout needs room at the
top, and the home indicator is a thin line the footer sits beside. Margins are added to these.

**Typography** (`text/bookStyles.ts`) is Readium CSS (`reader/vendor/readium-css`, v2.0.5, generated by its
`build.sh`; the README lists the modules) around the book's own CSS, through foliate-js `setStyles([before, after])`:
`readium-before` ahead of the book (per-language base fonts, widows/orphans, break and media safeguards: fallbacks the
book overrides), Readium's default stylesheet for sections with no styles of their own (TXT conversions, old MOBI;
`-cjk` for CJK sections: 2em indent), and behind the book Readium's user-setting modules plus a short bookhub layer
(text size on the root and body, zeroed body side margins — margins are the paginator's — and footnote asides
hidden). Readium's model: a user setting is an inline `--USER__*` variable on the section's `<html>`, and an unset
variable leaves the book alone. With 保留原书样式 on (default) none is set, so the book keeps its fonts, spacing,
indent and alignment; turning it off, or touching font, line height, paragraph spacing, letter spacing, alignment
or indent (which turns it off, like Apple Books), sets them per section script:
- each document is classified CJK or Latin from its own text (`docScript`; EPUB `lang` is often wrong), marked
  `data-bh-script`, and given `lang` when it has none; the hyphenation language comes from the text too
  (`looksEnglish`: a Calibre English book tagged `nl` was hyphenated with the Dutch dictionary);
- CJK: CJK-first font stack, the user's letter spacing, 2em indent; Latin: Latin-first stack (a CJK face would set
  ’ “ ” full-width), no letter spacing (it breaks kerning and ligatures), 1.5em indent with none after a heading,
  rule or centred block, a tighter line height (1 + (lh − 1) × 0.65, ≥ 1.2: 1.8 → 1.52) and `hyphens: auto` when
  justified, so justify does not open wide gaps on a phone-width column.
Latin text is hyphenated by default in both modes (books mostly justify, and justified text on a phone-width column
without hyphenation opens wide gaps between words; Kindle, Apple Books and KOReader do the same): a rule ahead of
the book's CSS at zero specificity, so a book that sets `hyphens` itself wins; the reader's own typography sets it
through `--USER__bodyHyphens` (only when justified).
In both modes paragraphs inside list items, cells and captions are never indented (a global paragraph indent, the
book's or ours, opened a gap after list numbers), blocks the book centres or right-aligns keep their alignment
(`markStructure` marks them `data-bh-align`), and a figure stays on one page with its caption. These corrections sit
in a CSS cascade layer, whose `!important` rules beat Readium's unlayered ones. Blockquotes used as paragraphs
(`data-bh-para`: Calibre MOBI conversions write every paragraph as a blockquote with a left margin only) lose their
side margins in both modes, so the text block stays centred, and get the paragraph layout when the reader sets one. A footnote back-link
that is a bare ↩/↪ gets U+FE0E, or iOS draws it as a colour emoji. Marks are set on the paginator's `load`, before
layout, in the page view AND the ghost: a ghost laid out with other rules breaks pages differently and a turn shows
another page.

**Applying settings.** Sheet controls update themselves in place (`ui/dom.ts`: switches slide, steppers count,
the chosen button lights up) and the sheet is rebuilt only when rows appear or disappear. The reader applies the
chrome and theme colours at once and everything that needs layout 160 ms after the last change. Theme colours
reach the book as custom properties on each section's root (`paintDoc`: `--bh-fg`, `--bh-link`, `--bh-sel`,
`color-scheme`, which feed Readium's `--RS__` defaults; dark themes also set Readium's `--USER__` colours, which
recolour all text and clear backgrounds, while light themes keep the book's own colours), set at load in both views; sections are transparent and the page colour is the reader's `.page`
(`--page-bg`), so a theme switch never lays the book out again.

Themes (colours defined once in `reader/src/themes.ts`): 白天 `#FFFFFF/#1F1F1F`, 护眼 `#F4ECD8/#3B3127`,
夜间 `#1C1C1E/#C8C8C8`, 纯黑 `#000000/#A8A8A8`; links and highlights adapt per theme.

## 5. Page-turn modes

| Mode | Text books (foliate paginator) | Comics / PDF (bitmaps) |
|---|---|---|
| 仿真 `curl` | Live layers (below). The turning layer is clipped with `clip-path: polygon(…)` to the part of the page that still lies flat; the page underneath shows where it is lifted. The flap (back of the paper: paper colour, darker at the fold, a soft highlight, darker toward the free edge), a crease line and the shadow on the page underneath are gradient layers (`curlDom.ts`) whose gradients are drawn once per turn and only rotated / stretched / clipped per frame. No text is rasterized. | Canvas2D curl with the real mirrored back of the page (washed out), current and target screens composed from the decoded bitmaps at `devicePixelRatio`. The curl hinges on the edges of the turning spread when it fits the screen. |
| 滑动 `slide` | Live layers, both move with the finger (`translate3d`, whole device pixels) | canvas |
| 覆盖 `cover` | Live layers, the old page slides off over the new one with an edge shadow (backward: the new one slides in over) | — (comics offer 仿真 / 滑动 / 无) |
| 无动画 `none` | `next()` on release (same commit rule as the other modes); taps turn at once | same |
| 上下滚动 `scroll` | paginator `flow=scrolled`, continuous across chapters | webtoon list (comic mode) |

All drag modes follow the finger. On release (turn/motion.ts `commitTurn`, after StPageFlip and Legado) a finger
last moving back (> 0.12 px/ms) cancels, a flick (> 0.45 px/ms) turns, otherwise the turn needs a third of the width; the settle takes at most 240 ms (curl 340 ms), shorter after a fling, and a touch that
starts while a turn still animates finishes it at once, so quick successive swipes each turn one page. No haptic on
turns. A setting changed in the sheet updates the sheet at once and reaches the book after the next paint; the text
engine re-lays out a book only when a layout input changed (switching between 仿真/滑动/覆盖 does not). A drag starts anywhere on the page after 10 px of
horizontal travel that is more sideways than vertical (≤ 45°); anything else stays a tap, long press or vertical move.
The curl folds the point of the turning edge at the grab height onto the finger (the fold is the perpendicular
bisector of the two), vertical travel counted 0.6×, capped at 0.6× the turn's travel and phased in over the first half of the width
(a fold spans the page, so jitter on a short travel would swing its far end), so the fold tilts with the finger until
it lets go; a finger back past its start leaves the page flat. Paged text sets `touch-action: none` on the whole stage,
and a drag the browser cancels ends like a release without a flick and a grab near a corner lifts the corner; finger moves are drawn once per frame. Touch drags start anywhere; mouse drags
turn only when they start in the outer 16 % of the page and off the text (a drag that starts on text selects it); a
long press never turns. The reader chrome (bars, brightness dim) stays above the turning page during a turn.
Text books lay each section out from a new spread (a chapter never shares a spread with the previous chapter's
tail; the book's own spine page-spread properties win), and the page counter counts a chapter's own pages.
Tap zones, keys (←/→, PageUp/PageDown, space, ↑/↓) and the mouse wheel turn pages with the same animation.
**Live layers (text).** The text lives in iframes, so its pixels cannot be copied, and snapshots (the View
Transitions API used before) are blurry and janky in WKWebView. Instead a second foliate view, the *ghost*
(`.page.ghost`, same box, same book object, same layout settings, `no-preload`, no input, hidden), is kept on the
page on screen: after every relocation it is moved there (by CFI, corrected by the paginator's page key). A turn
shows the ghost above the page, changes the real page underneath (`next()`/`prev()`), then animates: forward the
ghost (old page) is the moving or clipped layer; backward the real page (previous page) is, raised above the ghost
once it is placed off-screen / fully folded. The ghost carries a copy of the footer and bookmark ribbon so they turn
with the old page. Cancel = animate back, cover with the ghost, `prev()`/`next()` underneath, end. When a turn ends
every `transform`, `clip-path`, `will-change` (curl: `transform, clip-path`, so the page's raster is kept and only the clip
changes per frame) and `z-index` is removed and the ghost is hidden, so the page at rest
is plain DOM and its text is rendered at full resolution. All motion is `requestAnimationFrame`-driven. Text is
never scaled; the viewport is `width=device-width, initial-scale=1`; the paginator gap is chosen to come out at
whole pixels. The ghost is created after the first page is on screen and only in curl / slide / cover; a turn that
starts before it is ready waits for it. If it cannot be created (logged), turns happen without animation.

## 6. Comic mode

- Opens when `book.engine` is `comic` (or `pdf`, which uses the same viewer with PDF.js page rendering).
- **single** — one page per screen, paged LTR or RTL (RTL swaps tap zones and swipe direction). Comics use the
  漫画 → 方向 setting (seeded from the book's reading direction); PDFs turn in the book's own direction.
- **PDF** — PDF.js from `./pdf/` with `cmaps/`, `standard_fonts/` and `wasm/` (JBIG2, JPEG 2000 and ICC decoders:
  scanned books need them; the reader CSP allows `'wasm-unsafe-eval'` for them).
- **double** — two pages side by side in landscape or on wide screens, `coverAlone` keeps page 1 single; wide
  pages (width > height) are shown alone.
- **webtoon** — virtualised vertical list, only ±N pages mounted, `webtoonGap` between pages, zoom keeps the
  scroll position.
- Zoom: pinch and double-tap (2×, setting `doubleTapZoom`), pan while zoomed; page turns are disabled while zoomed.
- **Chrome** (`src/ui/comic.ts`, modelled on Mihon/Tachiyomi and Kavita; the root gets `comic-ui`): its own bottom
  panel — page slider with the page numbers (running right-to-left for RTL paged comics), 阅读模式 / 页面 (thumbnail
  grid, `Engine.thumbnail`) / 适应 (cycles `fit`) / 下一话 (`open.book.next`) / 设置; no bookmark, footer or
  ribbon; a page-number pill (`pageNumber`) while the menu is hidden. The settings sheet has three tabs: 模式 (cards:
  从左到右, 从右到左·日漫, 双页, 条漫 — mode and direction, saved for the book; 双页 direction and 封面单独; 翻页动画),
  显示 (页面适应 or 条漫页间距, `background` 跟随深浅色/黑/白 (comics and PDFs are images: black or white only; auto follows the theme's darkness, and the page around them and the colour reported to the host use it too), 显示页码, 亮度), 操作 (点击区域, 反转左右, 双击放大, 预加载,
  常亮).
- **Comic taps** replace the 3×3 `tapZones` of text books: `tapLayout` l (L-shape: left column and top centre back,
  right column and bottom centre forward), lr (left / right thirds), kindle (left column back, the rest forward), off;
  the centre always opens the menu (a zoomed page's taps arrive as the centre); `tapInvert` swaps back and forward;
  RTL mirrors the columns first.
- Preload: `preload` pages ahead and two behind are fetched and decoded; decoded pages far from the position
  are released (webtoon keeps the boxes' heights). At the end the reader shows an end page with the next book in
  the series from `open.book.next` (「继续阅读下一本」 → `openBook`), if any.
- Progress locator: `{ type: "page", page, pages, fraction }`.
- Online reading (before download): the host passes `book.pages.pages` with source page URLs; progress is not
  saved for books that are not in a library.

## 7. Development

`cd reader && npm run dev` serves a test page (`dev.html`) that acts as a host without any server: it opens the
sample files of `scripts/sample-library.sh` (served at `/sample`, PDF.js at `/pdf`) or a local file, answers
annotation requests in memory and keeps settings and progress in `localStorage`. `?book=<n>` opens a sample
directly, `?bare=1` hides the toolbar, `window.devHost.log` holds every message for automated checks.
Unit tests (`npm test`, vitest) cover `curlGeometry`, the turn motion, theme selection and the protocol guards.
Performance: `python3 reader/scripts/perf.py [--dist reader/dist]` loads the built page the way the app does
(Playwright Chromium, 390×844 at 3×, touch) and prints time to first page (book over http and from `file://`),
rAF frame intervals of tap and drag turns per mode under 4× CPU throttling, and a pixel diff between the page at
rest after a turn and the same page opened directly (0 = no leftover transforms or blur).
Manual checks after changes: open an EPUB / PDF / CBZ / RTL CBZ, drag and tap every turn mode with mouse and
touch, highlight + note + bookmark, search, change theme and font, webtoon scroll and zoom.
