# 书库 iPhone app

Expo SDK 58 / React Native 0.88 / expo-router, same patterns as the 影库 app (mediahub-oss). Talks to the server only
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
  origin. The login screen defaults to the page's own origin on web, `APP_SERVER` on device.
- **Server.** Expo web runs against the real Go server; `scripts/dev.sh up --app` starts both (docs/DEV.md).
  The app has no mock of the API.
- iOS: `RUNTIME_VERSION` in `app.config.ts` (bump with any native change). The JS bundle builds with
  `npx expo export --platform ios --no-bytecode` on Linux arm64 (hermesc is x86-only there).

## Structure

| Path | What |
|---|---|
| `src/app/(tabs)` | 首页 (继续阅读, 最近添加, 系列更新, one row per library) · 书库 (library cards, 书单) · 发现 (per-source parallel search, source list) · 任务 (进行中 / 最近 / 待入库, upload) · 我的 (appearance, offline, notes, KOReader sync, password, version, logs, logout) |
| `src/app/book/[id]`, `series/[id]`, `library/[id]`, `collection/[id]`, `person/[id]`, `search` | library screens; book page = zoom-transition target, 阅读 / 下载到本机 / 更多 at the top, metadata edit + match (admin) |
| `src/app/source/[sourceId]`, `item/[sourceId]/[itemId]` | a source (status + actions, search with its filters, explore, settings) and a source item (variants or chapters; download with live task) |
| `src/app/read/[bookId]`, `read/online` | reader routes (library book; online chapter of a comic source) |
| `src/app/libraries`, `offline`, `annotations`, `trash` | admin library management (folder picker), offline copies, all notes, trash |
| `src/components/reader/` | `ReaderHost` (protocol host), `ReaderFrame` (WKWebView) / `ReaderFrame.web` (iframe) |
| `src/components/ui.tsx` | primitives: `Press`, `PillButton`, `Segmented`, `Sheet`, `toast`/`toastError` (rendered above sheets), `confirm`, `Skeleton`, `FadeIn`, `ErrorBox` (shows the server's `action`) |
| `src/components/BookMenu.tsx` | the 更多 sheet (long press on any book card) |
| `src/lib/query.ts` | shared query cache (disk-mirrored for cold starts offline); `invalidate(prefix)` refetches what is on screen |
| `src/lib/events.ts` | the one SSE connection → task store (`lib/tasks.ts`) and cache invalidation; nothing polls |
| `src/lib/offline.ts` | offline copies under documents/offline + the cached reader page; progress made offline is sent on the next `hello` |

## Decisions

- **Reader chrome is the bundle's.** Per docs/READER.md the reader draws its bars, TOC, settings, search and notes,
  so reading behaves the same on web and iPhone and nothing is duplicated. The host adds: cover + spinner until
  `loaded`, an error screen with 重试 / 打开本机副本 / 返回 (also when `ready` does not arrive within 20 s), status bar
  and home indicator hiding (`menu`), screen brightness (`expo-brightness`, restored on exit), keep-awake, haptics,
  external links in the system browser, Android back → `close`.
- **Settings.** `open.settings` = global (`DEFAULT_READER_SETTINGS` when the server has none) merged with the
  book's override; `settingsChanged.changed` merges into one of them and is saved.
- **Progress.** `relocate` is saved 2 s after the last page turn and on close; `accepted:false` and other devices'
  `progress.updated` are passed to the reader as `progressRemote`. A failed save tells the reader (toast) once.
- **Offline reading** (native only): the original file plus a copy of `reader.html` loaded from `file://` with
  read access to the offline folder. EPUB/MOBI/AZW3/FB2 and CBZ (through foliate's comic-book support) work offline;
  PDF needs the lazily loaded PDF.js files and stays online-only. Not verified on a device yet.
- **Theme.** Day/night follows the system or 我的 → 外观; the tree remounts on a change (navigation state is kept),
  except while the reader is open, which follows through `appearance`.
- **Transitions.** Book/series cards are `Link.AppleZoom` sources and detail covers `Link.AppleZoomTarget`
  (iOS 18 zoom transition); pushes slide, the reader fades in as a full-screen modal; lists fade in after skeletons.
