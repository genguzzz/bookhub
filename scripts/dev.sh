#!/usr/bin/env bash
# Starts the local bookhub stack for development and end-to-end testing (docs/DEV.md).
#
#   scripts/dev.sh up [--web] [--app] [--no-build]   build reader → web → server, start the server, seed it
#   scripts/dev.sh down                              stop everything this script started
#   scripts/dev.sh status                            what is running, on which port
#   scripts/dev.sh reset                             stop, delete the dev database/covers/cache/staging, rebuild data/sample
#
# Ports: server 8090 (serves API + built web + reader), web dev server 5173 (--web), Expo web 8081 (--app);
# override with BOOKHUB_DEV_PORT, BOOKHUB_DEV_WEB_PORT, BOOKHUB_DEV_APP_PORT (and BOOKHUB_DATA_DIR) to run several stacks.
# Data: data/ (gitignored): bookhub.db, covers, cache, inbox, and data/sample from scripts/sample-library.sh.
# Seed (first run only): admin user + the two sample libraries. Credentials: BOOKHUB_DEV_USER / BOOKHUB_DEV_PASSWORD
# (default admin / bookhub-dev — a local test account, never used anywhere else).
# BOOKHUB_DEV_OPENLIST_ROOT=/scratch/folder (needs OPENLIST_* in the env file): also seed the OpenList libraries
# The cloud-drive Books and Comics libraries → their folders under <root>, created first so downloads default to them. Use a scratch folder.
# Server env: BOOKHUB_ENV_FILE (default server/.env if present, else none). Z-Library needs ZLIB_ENV_FILE there.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DATA="${BOOKHUB_DATA_DIR:-$ROOT/data}"
RUN="$DATA/dev-run"                      # pid files + logs
BIN="$RUN/bookhub"
PORT="${BOOKHUB_DEV_PORT:-8090}"
WEB_PORT="${BOOKHUB_DEV_WEB_PORT:-5173}"
APP_PORT="${BOOKHUB_DEV_APP_PORT:-8081}"
USER_NAME="${BOOKHUB_DEV_USER:-admin}"
USER_PASS="${BOOKHUB_DEV_PASSWORD:-bookhub-dev}"
GO="${GO:-/usr/local/go/bin/go}"
export GOCACHE="${GOCACHE:-/tmp/bookhub-gocache}" CGO_ENABLED=0
API="http://127.0.0.1:$PORT"
CURL=(curl -sS --noproxy '*' --fail-with-body)

log() { printf '[dev] %s\n' "$*"; }
die() { printf '[dev] 错误：%s\n' "$*" >&2; exit 1; }

running() { [[ -f "$RUN/$1.pid" ]] && kill -0 "$(cat "$RUN/$1.pid")" 2>/dev/null; }

start() { # name, logfile, command...
  local name=$1; shift
  if running "$name"; then log "$name 已在运行 (pid $(cat "$RUN/$name.pid"))"; return; fi
  setsid "$@" >"$RUN/$name.log" 2>&1 &
  echo $! >"$RUN/$name.pid"
  log "已启动 $name (pid $!)，日志 $RUN/$name.log"
}

stop() {
  local name=$1
  if running "$name"; then
    kill -- -"$(cat "$RUN/$name.pid")" 2>/dev/null || kill "$(cat "$RUN/$name.pid")"
    log "已停止 $name"
  fi
  rm -f "$RUN/$name.pid"
}

wait_http() { # url, seconds
  local i
  for ((i = 0; i < $2 * 5; i++)); do
    curl -s --noproxy '*' -o /dev/null "$1" && return 0
    sleep 0.2
  done
  return 1
}

build() {
  log "正在构建 reader"; (cd "$ROOT/reader" && npm run --silent build >/dev/null)
  log "正在构建 web";    (cd "$ROOT/web" && npm run --silent build >/dev/null)
  log "正在构建 server"; (cd "$ROOT/server" && "$GO" build -o "$BIN" ./cmd/bookhub)
}

seed() {
  local state token
  state=$("${CURL[@]}" "$API/api/auth/state")
  if [[ $state == *'"setupRequired":true'* ]]; then
    token=$("${CURL[@]}" -H 'content-type: application/json' \
      -d "{\"username\":\"$USER_NAME\",\"password\":\"$USER_PASS\"}" "$API/api/auth/setup" |
      python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])')
    log "已创建管理员 $USER_NAME"
    local libs=()
    if [[ -n ${BOOKHUB_DEV_OPENLIST_ROOT:-} ]]; then
      libs+=("网盘书籍|ebook|openlist|${BOOKHUB_DEV_OPENLIST_ROOT%/}/书籍" "网盘漫画|comic|openlist|${BOOKHUB_DEV_OPENLIST_ROOT%/}/漫画")
    fi
    libs+=("小说|ebook|local|$DATA/sample/library-books" "漫画|comic|local|$DATA/sample/library-comics")
    for lib in "${libs[@]}"; do
      IFS='|' read -r name kind storage path <<<"$lib"
      "${CURL[@]}" -o /dev/null -H "authorization: Bearer $token" -H 'content-type: application/json' \
        -d "{\"name\":\"$name\",\"kind\":\"$kind\",\"storage\":\"$storage\",\"rootPath\":\"$path\"}" "$API/api/libraries"
      log "已添加书库 $name → $storage:$path"
    done
  fi
}

up() {
  local web=0 app=0 nobuild=0
  for a in "$@"; do
    case $a in --web) web=1 ;; --app) app=1 ;; --no-build) nobuild=1 ;; *) die "未知参数 $a" ;; esac
  done
  mkdir -p "$RUN"
  [[ -d "$DATA/sample/library-books" ]] || "$ROOT/scripts/sample-library.sh" "$DATA"
  if ((nobuild == 0)) || [[ ! -x $BIN ]]; then build; fi
  local envfile="${BOOKHUB_ENV_FILE:-}"
  [[ -z $envfile && -f "$ROOT/server/.env" ]] && envfile="$ROOT/server/.env"
  start server env BOOKHUB_ENV_FILE="${envfile:-/dev/null}" BOOKHUB_DATA_DIR="$DATA" \
    BOOKHUB_LISTEN="127.0.0.1:$PORT" BOOKHUB_BASE_URL="$API" "$BIN"
  wait_http "$API/api/health" 20 || die "服务器未能启动，见 $RUN/server.log"
  seed
  if ((web)); then
    start web env BOOKHUB_DEV_SERVER="$API" npm --prefix "$ROOT/web" run dev -- --host 127.0.0.1 --port "$WEB_PORT" --strictPort
    wait_http "http://127.0.0.1:$WEB_PORT/" 30 || die "web 开发服务器未能启动，见 $RUN/web.log"
  fi
  if ((app)); then
    # CI=1: no Metro file watcher (the inotify limit on small dev boxes kills it with ENOSPC).
    start app env CI=1 BOOKHUB_DEV_PROXY="$API" bash -c "cd '$ROOT/app' && exec npx expo start --web --port $APP_PORT"
    wait_http "http://127.0.0.1:$APP_PORT/" 90 || die "Expo web 未能启动，见 $RUN/app.log"
  fi
  status
}

status() {
  local n
  for n in server web app; do
    if running "$n"; then
      case $n in server) p=$PORT ;; web) p=$WEB_PORT ;; app) p=$APP_PORT ;; esac
      log "$n 运行中 pid $(cat "$RUN/$n.pid") → http://127.0.0.1:$p"
    fi
  done
  log "登录：$USER_NAME / $USER_PASS（仅本地测试账号）"
}

case "${1:-}" in
  up) shift; up "$@" ;;
  down) for n in app web server; do stop "$n"; done ;;
  status) status ;;
  reset)
    for n in app web server; do stop "$n"; done
    rm -rf "$DATA"/bookhub.db* "$DATA"/covers "$DATA"/cache "$DATA"/inbox "$DATA"/staging "$DATA"/sources
    "$ROOT/scripts/sample-library.sh" "$DATA"
    log "已重置开发数据" ;;
  *) sed -n '2,12p' "$0"; exit 1 ;;
esac
