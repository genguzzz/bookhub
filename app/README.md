# bookhub iPhone app

Expo SDK 58 / React Native 0.88 / expo-router, same patterns as the mediahub app (mediahub-oss). Talks to the server only
through `shared/api-client.ts` (docs/API.md) and hosts the reader bundle through `shared/reader-protocol.ts`
(docs/READER.md). This file covers how the app is organised; the contracts live in those docs.

## Run and test

```bash
npm install                      # once; one node_modules for the app
npx tsc --noEmit && npx expo lint
npx expo start --web             # Expo web for automated testing (on a dev box with a low inotify limit: CI=1 …);
                                 # or ../scripts/dev.sh up --app for server + app together
```

- **Dev proxy.** In Expo web, Metro proxies `/api` and `/reader` to `BOOKHUB_DEV_PROXY` (default
  `http://127.0.0.1:8090`, `metro.config.js`), so the app, the API (cookie + Bearer) and the reader iframe share one
  origin. 账号与服务器 defaults to the page's own origin on web, `APP_SERVER` on device.
- **Reader bundle.** `scripts/sync-reader.sh [--build]` copies `../reader/dist` into `assets/reader` (gitignored);
  `scripts/ota.sh` and CI run it. Without it the app builds but cannot open books on a phone.
- **Server.** Expo web runs against the real Go server; `scripts/dev.sh up --app` starts both (docs/DEV.md).
  The app has no mock of the API.
- iOS: `RUNTIME_VERSION` in `app.config.ts` (bump with any native change). The JS bundle builds with
  `npx expo export --platform ios --no-bytecode` on Linux arm64 (hermesc is x86-only there).

## Structure

| Path | What |
|---|---|
| `src/app/(tabs)` | 首页 (继续阅读, 最近添加, 系列更新, one row per library) · 书库 (library cards, 书单) · 发现 (per-source parallel search, source list) · 任务 (进行中 / 最近 / 待入库, upload) · 我的 (account card with the quota, 设置: 账号与服务器 / 存储与缓存, appearance, 下载到本机, notes, KOReader sync, admin: 回收站, 书库管理, 管理后台 (web /admin in the in-app browser), password, version, logs). Signed out, the first four show `SignedOut` (去设置登录) |
| `src/app/account`, `storage` | 账号与服务器 (address + check, sign in by name or email / register with an invite code / first admin, current user, connection, sign out) · 存储与缓存 (cache sizes, 清除缓存) |
| `src/app/book/[id]`, `series/[id]`, `library/[id]`, `collection/[id]`, `person/[id]`, `search` | library screens; book page = zoom-transition target, 阅读 / 下载到本机 / 更多 at the top (从书库移除 for everyone; edit, match, refresh and trash for admins) |
| `src/app/source/[sourceId]`, `item/[sourceId]/[itemId]` | a source (status + actions, search with its filters, explore, settings) and a source item (variants or chapters; download with live task) |
| `src/app/read/[bookId]`, `read/online` | reader routes (library book; online chapter of a comic source) |
| `src/app/libraries`, `offline`, `annotations`, `trash` | admin library management (folder picker), 下载到本机 (pinned books), all notes, trash |
| `src/components/reader/` | `ReaderHost` (protocol host), `ReaderFrame` (WKWebView) / `ReaderFrame.web` (iframe) |
| `src/components/ui.tsx` | primitives: `Press`, `PillButton`, `Segmented`, `Sheet`, `toast`/`toastError` (rendered above sheets), `confirm`, `Skeleton`, `FadeIn`, `ErrorBox` (shows the server's `action`) |
| `src/components/BookMenu.tsx` | the 更多 sheet (long press on any book card) |
| `src/lib/query.ts` | shared query cache (disk-mirrored for cold starts offline); `invalidate(prefix)` refetches what is on screen |
| `src/lib/events.ts` | the one SSE connection → task store (`lib/tasks.ts`) and cache invalidation; nothing polls |
| `src/lib/library.ts` | the personal library: 加入书库 for items already on the server (remembered per source item so every list updates at once) and 从书库移除 |
| `src/lib/bookCache.ts` | book files on the phone (documents/bookhub: books by file id + etag, cached comic pages, pending progress, one index) |
| `src/lib/readerBundle.ts` | installs the bundled reader (assets/reader) into documents/bookhub/reader/<version>/ once per bundle |

## Decisions

- **Reader chrome is the bundle's.** Per docs/READER.md the reader draws its bars, TOC, settings, search and notes,
  so reading behaves the same on web and iPhone and nothing is duplicated. The host adds: cover + spinner until
  `loaded` (a download bar while a book is fetched the first time), an error screen with 重试 / 返回 (also when `ready` does not arrive within 20 s), status bar
  and home indicator hiding (`menu`), screen brightness (`expo-brightness`, restored on exit), keep-awake, haptics,
  external links in the system browser, Android back → `close`.
- **Settings.** `open.settings` = global (`DEFAULT_READER_SETTINGS` when the server has none) merged with the
  book's override; `settingsChanged.changed` merges into one of them and is saved.
- **Progress.** `relocate` is saved 2 s after the last page turn and on close; `accepted:false` and other devices'
  `progress.updated` are passed to the reader as `progressRemote`. A failed save tells the reader (toast) once.
- **No login gate.** The app opens on the tabs. Server, account and sign-out live in 我的 → 账号与服务器; signed-out
  tabs show 去设置登录 (and the books already on the phone). The token stays in the keychain (`lib/settings.ts`).
- **Reading from the phone** (native). The reader page is bundled with the JS and installed under the same root as
  the cached books, so the WebView loads `file://…/reader.html` with read access to that root and never fetches
  the page from the server. Opening a book: a cached copy opens at once from cached settings, progress and notes;
  after `loaded` the host asks the server (`Prepared.sync`: newer progress → `progressRemote`, notes, settings, file
  etag → background re-download). Without a copy: book data, `GET /api/files/{id}/link`, download with a progress
  bar (cloud-storage links are signed and need no auth header; server links get the Bearer token), then open.
  CBR/CB7/image-folder comics and online chapters stay page by page from the server, with the first pages fetched
  before opening and the rest prefetched into the page cache. Books opened once stay cached (2 GB, oldest opened
  evicted first); 下载到本机 pins a book. Progress the server does not accept is kept and sent on the next `hello`.
  Copies made by 0.1.1 (documents/offline) are moved in as pinned books on first start. Not verified on a device.
- **Theme.** Day/night follows the system or 我的 → 外观; the tree remounts on a change (navigation state is kept),
  except while the reader is open, which follows through `appearance`.
- **Transitions.** Book/series cards are `Link.AppleZoom` sources and detail covers `Link.AppleZoomTarget`
  (iOS 18 zoom transition); pushes slide, the reader fades in as a full-screen modal; lists fade in after skeletons.
