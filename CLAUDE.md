# 书库 (bookhub) — working rules

Personal ebook + comic server managed like Emby: libraries on disk, scan/watch, metadata, covers, series,
progress sync, plus online sources → download → ingest. `server/` Go 1.25 (one binary, embeds web + reader) ·
`web/` React + Vite SPA · `reader/` shared reader bundle (web iframe + app WebView) · `app/` Expo SDK 58 iPhone app ·
`shared/` TS types, API client and reader protocol used by all three clients.

## Design rules (read before changing anything)

- **Evaluate the design first.** Prefer the simplest correct mechanism; remove what it replaces instead of keeping both.
- **Events over polling.** fsnotify for library folders, SSE (`/api/events`) for task/library/progress changes. Clients
  refetch what an event names; they never poll task progress.
- **No hidden fallback or retry layers.** A failure stops with an error code, a Chinese message, a log line and a user
  action (重试 / 重新验证 / 去登录 / 打开设置). Retries are explicit user actions.
- **Single registries.** Formats: `server/internal/formats/formats.go`. Sources: `server/internal/sources/registry.go`.
  Metadata providers: `server/internal/metadata`. Config keys: `server/internal/config/config.go`. Routes:
  `server/internal/api/router.go`. Nothing else lists them.
- **One pipeline.** Every new file enters a library through ingest (staging/inbox/upload → verify → import); downloads of
  ebooks and comic chapters share it.
- **Every fact once.** Architecture `docs/DESIGN.md`, HTTP contract `docs/API.md` (+ `shared/api-types.ts`,
  `shared/api-client.ts`), reader `docs/READER.md` (+ `shared/reader-protocol.ts`), sources `docs/SOURCES.md`.
  Update the doc in the same change.
- **Failures leave a log line** (server `logx.Logger("mod")`, app `lib/log.ts`); secrets never appear ("set, N chars").

## Language (owner rule)

- **Code comments, commit messages (subject and body), tag messages and the default `README.md` are English only.**
  The UI stays Simplified Chinese (see UI rules), so Chinese belongs in UI strings and user-facing messages only.
  In a comment, refer to a UI label by an English description (the "Find books" page), not the Chinese text.
- `README.zh-CN.md` is the Chinese translation of `README.md`; update both together.
- Enforced by `.githooks` (`scripts/english-check.py`: commit-msg rejects Chinese in the message, pre-commit rejects
  added comment lines with Chinese); `scripts/english-check.py all` checks the whole tree.

## Secrets and hosts

Nothing deployment-specific is committed: hosts, bundle ids, tokens, credentials live in env files outside the repo
(`BOOKHUB_ENV_FILE`, `ZLIB_ENV_FILE`). Z-Library credentials are read from `ZLIB_ENV_FILE` at use time, never copied,
stored in the DB or logged. Outbound HTTP always goes through `Config.ProxyFunc`/`ProxyURL` (honours HTTPS_PROXY).
Use placeholders (`books.example.com`, `com.example.bookhub`) in code and docs.

## UI rules (web, app, reader)

Simplified Chinese, plain wording (正在… / 已… / 未能…), no emoji or exclamation marks. Actions at the top of a screen,
never duplicated below. Every tap gets pressed feedback (no haptic: the owner wants haptics only for long-press menus,
bookmark/highlight added and errors); results via toast; destructive actions
via confirm; skeletons while loading; smooth transitions (fade/slide/shared element); day/night themes (system + manual).

## Ownership (parallel builders)

| Area | Owner |
|---|---|
| `server/**` except `server/internal/sources/**`; `scripts/`; `docs/DESIGN.md`, `docs/API.md`, `shared/api-types.ts`, `shared/api-client.ts` | core |
| `server/internal/sources/**`, `docs/SOURCES.md` | sources |
| `reader/**`, `web/**`, `shared/reader-protocol.ts`, `docs/READER.md` | web + reader |
| `app/**` | app |

Shared contracts (`server/internal/model/source.go`, the exported methods of `sources.Registry`, `shared/*`, `docs/API.md`,
`docs/READER.md`) change only with a note to the other owners. `server/go.mod`/`go.sum`: add deps with `go get`,
never revert another builder's requirements.

## Commands

- Server: `cd server && CGO_ENABLED=0 go build ./... && go vet ./... && go test ./...`; run with
  `go run ./cmd/bookhub` (reads `server/.env`, see `.env.example`). Keep Go caches in `/tmp` (`GOCACHE=/tmp/bookhub-gocache`) and clean them.
- Web: `cd web && npm run dev` (proxies to :8090), `npm run build` (writes `server/internal/webui/dist`).
- Reader: `cd reader && npm run dev` (stand-in host `dev.html`), `npm run build` (writes `server/internal/webui/reader`), `npm test`.
- App: `cd app && npx expo start --web` for automated testing; `npx tsc --noEmit && npx expo lint` before committing.
  Install packages with `npx expo install`. Native changes bump `RUNTIME_VERSION` in `app.config.ts`.
- Test data: `scripts/sample-library.sh` → `data/sample` (no downloads).
- Whole stack: `scripts/dev.sh up [--web] [--app]` (server :8090, web :5173, Expo web :8081, test user admin /
  bookhub-dev), then `scripts/api-smoke.py` and `scripts/e2e/{web,app}.py`. Details in `docs/DEV.md`.
- Disk is tight on the dev machine: one `node_modules` per package, no large datasets.

## Workflow

Develop and test locally. Do not deploy, push, create repos or touch DNS unless the owner asks. Commit only when the
owner asks, with an English message.
