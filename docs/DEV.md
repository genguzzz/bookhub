# Local development

How to run the whole stack on a dev machine and check it end to end. Architecture is in `DESIGN.md`, the HTTP
contract in `API.md`.

## Requirements

- Go ≥ 1.26 at `/usr/local/go/bin/go`, or set `GO=`. An older `go` earlier on PATH rejects `go.mod`.
- Node with one `node_modules` each in `reader/`, `web/` and `app/` (`npm install` once per package).
- Python 3 for the scripts. The browser checks also need Python Playwright with Chromium.
- Outbound HTTP for online sources and metadata goes through `HTTPS_PROXY`. Local calls must bypass it: use
  `curl --noproxy '*'`, and keep `NO_PROXY=127.0.0.1,localhost`.

## Start everything

```bash
scripts/dev.sh up              # build reader → web → server, start the server, seed it
scripts/dev.sh up --web --app  # plus the web dev server and Expo web
scripts/dev.sh up --no-build   # reuse the last build
scripts/dev.sh status
scripts/dev.sh down
scripts/dev.sh reset           # stop, delete the dev db/covers/cache/staging, rebuild data/sample
```

| What | Port | Notes |
|---|---|---|
| Go server | 8090 | API, OPDS, the built web UI at `/` and the reader at `/reader/reader.html`, all from one binary |
| Web dev server (`--web`) | 5173 | Vite with HMR; `/api`, `/reader` and `/opds` are proxied to 8090 |
| Expo web (`--app`) | 8081 | Metro; `/api` and `/reader` are proxied to 8090 (`app/metro.config.js`), so all three share one origin |
| Reader dev host | 5174 | `cd reader && npm run dev`, open `/dev.html`; needs no server |

`BOOKHUB_DEV_PORT` changes the server port.

**Local test user:** `admin` / `bookhub-dev`, created by `dev.sh` on the first start. Override it with
`BOOKHUB_DEV_USER` and `BOOKHUB_DEV_PASSWORD`. This account is only for the local dev database.

**What `dev.sh` does:**
- Builds `reader/` into `server/internal/webui/reader`, then `web/` into `server/internal/webui/dist`, then the
  server binary into `data/dev-run/bookhub`. The web and reader are embedded in that binary, so rebuild after
  front-end changes.
- Creates `data/sample` with `scripts/sample-library.sh` if it is missing.
- Starts the server with `BOOKHUB_DATA_DIR=data`. It reads the env file `BOOKHUB_ENV_FILE`, or `server/.env` if
  that file exists, otherwise none.
- On the first start, creates the admin user and two libraries: 小说 (`data/sample/library-books`, ebook) and 漫画
  (`data/sample/library-comics`, comic).
- Writes logs and pid files to `data/dev-run/` (`server.log`, `web.log`, `app.log`).

Expo web is started with `CI=1`. Without it, Metro's file watcher dies with ENOSPC on machines with a low inotify
limit. So it does not reload on file changes: restart with `dev.sh down && dev.sh up --no-build --app`.

**Online sources:**
- The `sample` and `sample-comic` sources work offline over `data/sample`.
- Z-Library needs `ZLIB_ENV_FILE=<file outside the repo holding ZLIB_EMAIL/ZLIB_PASSWORD>` in `server/.env`
  (gitignored).
- Other keys are listed in `server/.env.example` and `DESIGN.md` §2.

## Checks

```bash
# server
cd server && GOCACHE=/tmp/bookhub-gocache CGO_ENABLED=0 go build ./... && go vet ./... && go test ./...
# reader / web / app
cd reader && npm test && npm run build
cd web && npm run build
cd app && npx tsc --noEmit && npx expo lint
# against the running stack (scripts/dev.sh up)
scripts/api-smoke.py                    # every API.md route the clients use + search → download → ingest → read → progress
scripts/api-smoke.py --online libgen    # also a live search + download from a real source (zlib uses a daily download)
scripts/e2e/web.py [http://127.0.0.1:5173]   # browser: login → source download → book → reader → progress saved
scripts/e2e/app.py                      # Expo web (dev.sh up --app): signed-out → 账号与服务器 → login, download, book → reader, progress, comic, tabs, search
```

- `api-smoke.py` changes the dev database. It creates and deletes collections, annotations and a token, uploads a
  TXT that is imported, and downloads from the sample sources. Run `dev.sh reset` to start clean.
- The browser scripts save screenshots to `$BOOKHUB_SHOTS` (default `/tmp/bookhub-shots`).

## App OTA

The server is the app's Expo Updates endpoint (protocol v1, `server/internal/updates`): `GET /updates/manifest`
answers the app's launch check (204 when nothing newer exists for its `runtimeVersion`), and
`GET /updates/assets/…` serves the stored bundles (immutable). Updates live in `data/updates/<runtime>/<id>/`.
Publish JS-only changes with `APP_SERVER=… BOOKHUB_ADMIN_TOKEN=… scripts/ota.sh "说明"` (an admin API token;
uploads to `POST /api/admin/updates`, list with `GET /api/admin/updates?runtimeVersion=1`). Native changes bump
`RUNTIME_VERSION` in `app/app.config.ts` and need a new IPA. nginx in front must pass `/updates/` to the server.
The reader page ships inside every app bundle: `ota.sh` (and the iOS CI build) first runs
`app/scripts/sync-reader.sh --build`, which builds `reader/` and copies `reader/dist` into `app/assets/reader`
(gitignored, `.bin` assets). Run it by hand before `npx expo export` or a local native build.

## Gotchas

- **Task times are Unix milliseconds** (`task` table). A database created before that change shows 1970 dates; run
  `dev.sh reset`. The schema is still edited in place (`0001_init.sql`), because nothing has been deployed.
- **Go build cache:** keep it in `/tmp/bookhub-gocache` and delete it when you are done. Disk on the dev machine is
  tight.
- **Restarts:** every server restart adds one scan task per library to the task list.
