#!/usr/bin/env bash
# Deploy the bookhub server to your host over ssh (settings in $BOOKHUB_CONFIG_DIR/instance.env, see instance.env.example).
#   server/deploy/deploy.sh --init        first time: directories, .env from server/.env.example, systemd unit,
#                                         nginx site (when NGINX_SITE_PATH is set); then edit the .env and deploy
#   server/deploy/deploy.sh               build reader + web + server for the host, upload, swap, restart, health check
#   server/deploy/deploy.sh --skip-build  upload the last build again
#   server/deploy/deploy.sh --dry-run     show how the unit / site on the host differ from the templates
#   server/deploy/deploy.sh --rollback    back to the previous binary
# Needs: ssh access as root (or a user that can write DEPLOY_DIR and run systemctl), Go 1.25+, Node 22+ with
# `npm ci` done in reader/ and web/. The host needs nothing but systemd (and nginx if you let this script manage it).
set -euo pipefail
cd "$(dirname "$0")/../.."
. scripts/lib/instance.sh
instance_load
instance_require DEPLOY_HOST
DIR="${DEPLOY_DIR:-/opt/bookhub}"
ARCH="${DEPLOY_ARCH:-amd64}"
SITE_PATH="${NGINX_SITE_PATH:-}"
pick() { [ -f "$BOOKHUB_CONFIG_DIR/deploy/$1" ] && echo "$BOOKHUB_CONFIG_DIR/deploy/$1" || echo "server/deploy/$1"; }
UNIT=$(pick bookhub.service)
SITE=$(pick nginx-bookhub.conf)
remote() { ssh -o BatchMode=yes "$DEPLOY_HOST" "$@"; }
unit_text() { sed "s#/opt/bookhub#$DIR#g" "$UNIT"; }
health() {
  remote "L=\$(grep -E '^BOOKHUB_LISTEN=' $DIR/.env | cut -d= -f2-); L=\${L:-127.0.0.1:8090}
    for i in \$(seq 1 30); do curl -sf -m 3 http://\$L/api/health >/dev/null && { echo \"  healthy on \$L\"; exit 0; }; sleep 1; done
    echo '  not healthy: journalctl -u bookhub -n 50' >&2; exit 1"
}

case "${1:-}" in
  --dry-run)
    remote "cat /etc/systemd/system/bookhub.service 2>/dev/null" | diff -u - <(unit_text) --label "host bookhub.service" --label "$UNIT" && echo "same: unit"
    if [ -n "$SITE_PATH" ]; then
      remote "cat $SITE_PATH 2>/dev/null" | diff -u - "$SITE" --label "host $SITE_PATH" --label "$SITE" && echo "same: site"
    fi
    exit 0 ;;
  --init)
    scp -q server/.env.example "$DEPLOY_HOST:/tmp/bookhub.env.example"
    remote "set -e; mkdir -p $DIR/bin $DIR/data
      if [ ! -f $DIR/.env ]; then umask 077
        sed -e 's#^BOOKHUB_DATA_DIR=.*#BOOKHUB_DATA_DIR=$DIR/data#' /tmp/bookhub.env.example > $DIR/.env
        echo '  wrote $DIR/.env from the template: set BOOKHUB_BASE_URL (your https address) and the sources you use'
      else echo '  $DIR/.env exists, left as it is'; fi"
    unit_text | remote "cat > /etc/systemd/system/bookhub.service && systemctl daemon-reload && systemctl enable bookhub >/dev/null 2>&1; echo '  unit installed'"
    if [ -n "$SITE_PATH" ]; then
      scp -q "$SITE" "$DEPLOY_HOST:$SITE_PATH" && remote "nginx -t && systemctl reload nginx" && echo "  site installed: $SITE_PATH"
    fi
    echo "next: edit $DEPLOY_HOST:$DIR/.env, then run server/deploy/deploy.sh"
    exit 0 ;;
  --rollback)
    remote "set -e; cd $DIR/bin; test -f bookhub.prev; mv bookhub bookhub.bad; mv bookhub.prev bookhub; systemctl restart bookhub"
    health && echo "rolled back"; exit 0 ;;
  --skip-build|"") ;;
  *) sed -n '2,10p' "$0"; exit 1 ;;
esac

BIN=/tmp/bookhub-linux-$ARCH
if [ "${1:-}" != --skip-build ]; then
  echo "▸ building reader, web and server (linux/$ARCH)"
  (cd reader && npm run --silent build >/dev/null)
  (cd web && npm run --silent build >/dev/null)
  (cd server && CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH" go build -trimpath -ldflags "-s -w" -o "$BIN" ./cmd/bookhub)
fi
[ -f "$BIN" ] || { echo "no build at $BIN" >&2; exit 1; }
echo "▸ uploading $(du -h "$BIN" | cut -f1) → $DEPLOY_HOST:$DIR/bin"
scp -q "$BIN" "$DEPLOY_HOST:$DIR/bin/bookhub.new"
echo "▸ swapping and restarting (previous binary kept as bookhub.prev)"
remote "set -e; cd $DIR/bin; [ -f bookhub ] && cp bookhub bookhub.prev; mv bookhub.new bookhub; systemctl restart bookhub"
health
echo "✓ deployed $(git describe --always --dirty)"
