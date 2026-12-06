# Running bookhub with Docker

The image holds the whole server: one binary with the web app and the reader built in. It is published for
amd64 and arm64 on every release as `ghcr.io/genguzzz/bookhub:<version>` and `:latest`
(`.github/workflows/docker.yml`; a fork publishes under its own name).

## Quick start

```bash
mkdir bookhub && cd bookhub
curl -fsSLO https://raw.githubusercontent.com/genguzzz/bookhub/main/docker/compose.yml
curl -fsSLO https://raw.githubusercontent.com/genguzzz/bookhub/main/docker/bookhub.env
mkdir -p data library/books library/comics
# edit bookhub.env: at least BOOKHUB_BASE_URL (the address people open)
docker compose up -d
```

Open `http://<host>:8090`. The first visit creates the admin account. Then, as admin:

1. 设置 → 书库: add a library for `/library/books` (电子书) and one for `/library/comics` (漫画). Files you copy into
   these folders are scanned and kept in sync.
2. 管理后台 (account menu, or `/admin`): create invite codes and send the invite links. Registration always needs
   one.

Without Compose:

```bash
docker run -d --name bookhub --restart unless-stopped -p 8090:8090 \
  -v "$PWD/data:/data" -v "$PWD/library:/library" --env-file bookhub.env \
  ghcr.io/genguzzz/bookhub:latest
```

## What goes where

| Path in the container | Contents |
|---|---|
| `/data` | database, covers, caches, uploaded logs, downloads being imported — **back this up** |
| `/library` | book and comic folders; libraries can only be created under it (`BOOKHUB_LIBRARY_ROOTS`) |

The container runs as user 1000. If your folders belong to another user, `chown -R 1000:1000 data library`, or run
the container with `--user <uid>:<gid>` / `user:` in Compose.

Settings come from environment variables (`docker/bookhub.env`; full list in [DESIGN.md](DESIGN.md) §2). The image
sets `BOOKHUB_LISTEN=0.0.0.0:8090`, `BOOKHUB_DATA_DIR=/data` and `BOOKHUB_LIBRARY_ROOTS=/library`. Secrets (source
accounts, API keys) go into files under `/data` that the env file points at (e.g. `ZLIB_ENV_FILE=/data/zlib.env`),
not into the env file itself.

## HTTPS and the app

Put a reverse proxy with HTTPS in front (Caddy, nginx, Traefik) and set `BOOKHUB_BASE_URL` to the public address;
`server/deploy/nginx-bookhub.conf` is a starting point (it proxies to `127.0.0.1:8090`). The iPhone app talks to that
address; it is built from your fork with the server address compiled in (README → Deploying).

## Updating and rolling back

```bash
docker compose pull && docker compose up -d      # latest release; database migrations run at start
```

Pin a version with `image: ghcr.io/genguzzz/bookhub:0.3.0`. Before a major update copy `data/` (stop the container
first, or copy `bookhub.db` together with `bookhub.db-wal`); to roll back, restore that copy and start the previous
version.

## Building the image yourself

```bash
docker build -t bookhub --build-arg VERSION=dev .
```

The build needs network access for npm and Go modules. It compiles the server for the target platform without
cgo, so `docker buildx build --platform linux/arm64,linux/amd64 .` works from any machine.
