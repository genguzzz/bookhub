# 书库 (bookhub)

A personal ebook and comic server, managed the way Emby manages video: libraries are folders on disk, the server
scans and watches them, reads metadata and covers, groups books into series, authors and collections, syncs reading
progress across devices, and can search online sources, download a pick and import it into a library.

- **Server** (`server/`): Go, one binary, SQLite with FTS5 search, serves the web UI and the reader.
- **Web** (`web/`): React SPA.
- **Reader** (`reader/`): one reader for web and app — EPUB, MOBI, AZW3, FB2, CBZ, PDF; themes, fonts, 仿真翻页 and other
  page-turn modes, comics in single / double / webtoon mode.
- **App** (`app/`): iPhone app (Expo).
- Also: OPDS catalogue and KOReader progress sync.

Docs: [design](docs/DESIGN.md) · [API](docs/API.md) · [reader](docs/READER.md) · [sources](docs/SOURCES.md) · [local dev](docs/DEV.md) ·
research notes in [docs/research](docs/research/).

## Quick start (development)

```sh
scripts/dev.sh up --web --app   # sample library, build, server :8090, web :5173, Expo web :8081
```

Log in as `admin` / `bookhub-dev` (local test account). Everything else is in [docs/DEV.md](docs/DEV.md).
