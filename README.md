# bookhub

English | [简体中文](README.zh-CN.md)

A self-hosted ebook and comic library, managed the way Emby manages video: libraries are folders on disk, the
server scans and watches them, reads metadata and covers, organises works (series → volume → chapter), authors and
collections, and syncs reading progress across devices. It can also find books online and import downloads from
several sources automatically. The web app and the iPhone app share one reader.

```
iPhone app (Expo) ─┐
Web (React)  ──────┼─HTTPS─► bookhub server (one Go binary, SQLite + FTS5, embeds the web app and reader)
KOReader / OPDS ───┘              ├─ library folders (local, or OpenList remote storage)
                                  ├─ online sources: Z-Library (account pool), Anna's Archive, LibGen, OPDS, MangaDex,
                                  │                  Baozi Manhua, magnets (Prowlarr search → qBittorrent → import)
                                  ├─ recommendation lists: Douban, WeChat Read, Open Library, Bangumi, AniList
                                  ├─ metadata: Douban, Open Library, Google Books, Wikidata / Wikipedia (authors)
                                  └─ AI assistant ──► agentd (shared Claude runtime, optional)
```

The user interface is in Simplified Chinese.

## Features

- **Libraries**: a folder is a library, scanned and watched live; EPUB, MOBI, AZW3, FB2, PDF, CBZ/CBR, TXT; several
  formats of one book merge into one entry; trash.
- **Works**: a series is a work containing whole books, volumes and chapters, chapters grouped by volume; related
  works (sequel, prequel, side story); author pages with a biography and timeline; genres derived from tags.
- **Reader**: the same on web and app; themes, fonts, CJK and Latin typography, page-curl and other turn modes; comics
  in single page, double page or webtoon mode; bookmarks, highlights and notes; books are read in byte ranges, so
  large files open before they finish downloading.
- **Find and download**: search several sources in parallel, pick an edition, and it is verified, enriched with
  metadata and imported; Z-Library accounts rotate by daily quota; magnet downloads fetch only the book files and
  clean up the torrent after import.
- **Recommendations**: Douban Top 250 and new books, WeChat Read charts, Open Library trending, Bangumi and AniList
  comic rankings; from any list entry, search every download source at once.
- **Sharing**: share links without sign-in (book, series, collection) with expiry, password and download options,
  revocable at any time.
- **AI assistant** (optional): recommendations from your reading history, finding a book from a vague description,
  searching the library and notes, finding and importing books online, remembering preferences; answers include
  book cards.
- **Sync and compatibility**: reading progress across devices; OPDS catalog; KOReader progress sync.
- **App**: iPhone, over-the-air updates for JS changes, offline cache, system share sheet.

## Layout

| Path | Contents |
|---|---|
| `server/` | Go server: one binary embedding the web app and reader; `server/deploy/` holds the deploy script and systemd / nginx templates |
| `web/` | React single-page web app |
| `reader/` | The reader (shared by the web iframe and the app WebView) |
| `app/` | Expo SDK 58 iPhone app |
| `shared/` | TypeScript types, API client and reader protocol shared by all three clients |
| `scripts/` | `dev.sh` (local development), `instance.sh` (instance config), `ota.sh`, `release.sh`, `publish.sh`, smoke and end-to-end tests |
| `docs/` | Design, API, reader, sources, AI, local development, deploy prompt, fork maintenance |
| `Dockerfile`, `docker/` | Server image and a Compose example ([`docs/DOCKER.md`](docs/DOCKER.md)) |
| `.github/workflows/ios.yml` | GitHub Actions build of an unsigned IPA |
| `.github/workflows/docker.yml` | GitHub Actions build of the server image (amd64, arm64), pushed to GHCR on release tags |

## Deploying

There are two ways to run the server; the web app and the reader come with it either way.

### Docker (quickest)

A ready image for amd64 and arm64 is published with every release: `ghcr.io/genguzzz/bookhub`.

```bash
mkdir bookhub && cd bookhub
curl -fsSLO https://raw.githubusercontent.com/genguzzz/bookhub/main/docker/compose.yml
curl -fsSLO https://raw.githubusercontent.com/genguzzz/bookhub/main/docker/bookhub.env
mkdir -p data library/books library/comics
# edit bookhub.env: set BOOKHUB_BASE_URL to the address people will open
docker compose up -d
```

Open `http://<host>:8090`: the first visit creates the admin account. Add libraries for `/library/books` and
`/library/comics` under 设置 → 书库 (files copied into those folders are scanned and kept in sync), and create invite
codes in the admin console (`/admin`) — registration needs one. `data/` holds the database and caches: back it up.
Updating is `docker compose pull && docker compose up -d`. Volumes, permissions, HTTPS, pinning versions and rolling
back: [`docs/DOCKER.md`](docs/DOCKER.md).

### systemd, and the iPhone app

The server is one Go binary that needs only systemd (and a reverse proxy). The iPhone app's bundle id and server
address are **compiled into the IPA**, so to use the app:

1. **Fork this repository** (keep it public: GitHub's macOS runners are free for public repositories) and clone your fork.
2. Put your own values in the instance directory `~/.config/bookhub/`, outside the repository, and push them to your
   fork's GitHub Secrets.
3. Build the IPA with your fork's GitHub Actions, then sign and install it yourself or add it to your own app source.
4. Later, pull updates from upstream, deploy the server, and push OTA updates or new IPAs.

Every machine, network and set of existing services is different, so the deployment guide is **a prompt for an AI
agent**: [`docs/DEPLOY_PROMPT.md`](docs/DEPLOY_PROMPT.md). Start Claude Code (or another agent that can run
commands on your machine) in the root of your fork and paste the prompt: it inspects your environment, proposes a
plan and waits for your confirmation, then deploys the server, configures sources (optionally Prowlarr +
qBittorrent, FlareSolverr, agentd), and builds and distributes the app.

The shortest path for just the server and web app:

```bash
./scripts/instance.sh init              # instance directory, pre-commit leak check, upstream remote
# set DEPLOY_HOST (ssh target) etc. in ~/.config/bookhub/instance.env
./server/deploy/deploy.sh --init        # create directories on the server, generate .env, install systemd (optionally nginx)
# edit .env on the server: BOOKHUB_BASE_URL, library paths, the sources you want
./server/deploy/deploy.sh               # build and deploy; run it for every update (--dry-run shows the diff, --rollback reverts)
```

Open the web app, create the admin account on the first visit, and add folders under 设置 → 书库 (Settings → Libraries).

| Document | Contents |
|---|---|
| [`docs/DOCKER.md`](docs/DOCKER.md) | Running the server image: volumes, settings, HTTPS, updates and rollback |
| [`docs/DEPLOY_PROMPT.md`](docs/DEPLOY_PROMPT.md) | Prompt template for the first deployment (adjust it to your environment) |
| [`docs/UPSTREAM.md`](docs/UPSTREAM.md) | Fork maintenance: what goes in config, updating from upstream, releasing your own builds |
| [`docs/DEV.md`](docs/DEV.md) | Local development: the whole stack in one command, test data, end-to-end tests |
| [`docs/DESIGN.md`](docs/DESIGN.md) · [`docs/API.md`](docs/API.md) · [`docs/READER.md`](docs/READER.md) · [`docs/SOURCES.md`](docs/SOURCES.md) · [`docs/AI.md`](docs/AI.md) | Architecture and settings, HTTP API, reader, sources, AI assistant |

## Instance config, releases and updates

The repository contains only placeholders (`books.example.com`, `com.example.bookhub`, …); **you don't need to and
shouldn't change them**. Each deployment's own values live outside the repository:

| Location | Contents |
|---|---|
| `~/.config/bookhub/instance.env` | Bundle id, server address, the fork that builds, deploy host, app source publishing (template `instance.env.example`) |
| `~/.config/bookhub/secrets.env` | IPA encryption passphrase, admin API token (for OTA), chmod 600 |
| `~/.config/bookhub/private-patterns.txt` | Your domains, hostnames, IPs, …; checked automatically in files, commit messages and commit identity before each commit |
| `~/.config/bookhub/deploy/` | Optional: overrides for the systemd unit and nginx site in `server/deploy/` |
| `.env` on the server | Server config and source accounts / tokens (template `server/.env.example`, documented in `docs/DESIGN.md` §2) |

```bash
./scripts/instance.sh check       # show what is set and what is missing
./scripts/instance.sh ci          # write your fork's GitHub Secrets / Variables
./server/deploy/deploy.sh         # deploy the server
./scripts/ota.sh "notes"          # over-the-air update for JS-only changes
./scripts/release.sh 0.2.0 "notes"  # tag → your fork's Actions build the IPA
./scripts/publish.sh 0.2.0 --out ~/Downloads   # decrypt and download the IPA, or publish it to your app source
```

## Contributing

Code comments, commit messages and this README are in English (the UI itself is Simplified Chinese). The git hooks
enabled by `./scripts/instance.sh init` reject commit messages and new comment lines that contain Chinese.

## Notes

- The repository contains none of the author's domains, addresses or credentials; accounts and tokens belong only in
  the instance directory and the server's `.env`. Never commit them.
- Whether online sources (Z-Library, Anna's Archive, LibGen, magnets, …) are available and lawful to use depends on
  where you live and on each site's terms; decide for yourself and comply. This project provides no content.
- Magnet downloads seed from the machine running qBittorrent; on a hosted server, check your provider's terms.
- The AI assistant needs your own [agentd](https://github.com/genguzzz/agentd) deployment and Claude credentials;
  you decide where model requests go out.
- A personal project, provided as is, with no guarantee it fits other environments.

## License

MIT, see [LICENSE](LICENSE).
