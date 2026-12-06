#!/usr/bin/env bash
# Publish a JS-only over-the-air update of the iPhone app to a bookhub server (docs/DEV.md "App OTA"):
#   APP_SERVER=https://books.example.com BOOKHUB_ADMIN_TOKEN=… scripts/ota.sh "<release notes>"
# APP_SERVER may also come from ${BOOKHUB_CONFIG_DIR:-~/.config/bookhub}/instance.env (the environment wins).
# Phones running a binary with the same runtimeVersion (app/app.config.ts RUNTIME_VERSION) download it on the
# next launch and apply it after a restart. Native changes (new or upgraded native packages, plugins,
# permissions, Info.plist, Expo SDK) need a RUNTIME_VERSION bump and a new IPA instead.
# BOOKHUB_ADMIN_TOKEN is an API token of an admin user (Me → API tokens); it is never printed.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
. "$ROOT/scripts/lib/instance.sh"
instance_load
: "${APP_SERVER:?APP_SERVER is the server the IPA was built for (same value as the build)}"
: "${BOOKHUB_ADMIN_TOKEN:?BOOKHUB_ADMIN_TOKEN: an admin API token}"
MESSAGE="${1:-$(git -C "$ROOT" log -1 --format=%s 2>/dev/null || echo update)}"

cd "$ROOT/app"
# Expo ships only an x86-64 hermesc for Linux; on arm64 hosts run it through qemu-user.
HC=node_modules/hermes-compiler/hermesc/linux64-bin/hermesc
if [ "$(uname -m)" = aarch64 ] && [ -f "$HC" ] && head -c 4 "$HC" | grep -q ELF; then
  command -v qemu-x86_64-static >/dev/null || { echo "需要 qemu-x86_64-static 来运行 hermesc" >&2; exit 1; }
  mv "$HC" "$HC.x86_64"
  printf '#!/bin/sh\nexec qemu-x86_64-static "$(dirname "$0")/hermesc.x86_64" "$@"\n' > "$HC"; chmod +x "$HC"
fi
RV=$(npx expo config --json --type public 2>/dev/null | node -e 'let s="";process.stdin.on("data",d=>s+=d).on("end",()=>console.log(JSON.parse(s).runtimeVersion))')
COMMIT=$(git rev-parse --short HEAD 2>/dev/null || echo none)$( [ -z "$(git status --porcelain -- . 2>/dev/null)" ] || echo "-dirty")
# the reader page ships inside the bundle (app/assets/reader, docs/READER.md §2): always the current reader build
./scripts/sync-reader.sh --build
echo "正在导出 iOS bundle（runtime $RV，$COMMIT）…"
OUT=$(mktemp -d /tmp/bookhub-ota.XXXXXX)
trap 'rm -rf "$OUT"' EXIT
npx expo export --platform ios --output-dir "$OUT/dist" >/dev/null
npx expo config --json --type public >"$OUT/dist/expoConfig.json" 2>/dev/null
tar czf "$OUT/bundle.tgz" -C "$OUT/dist" .
curl -sS --fail-with-body -X POST "${APP_SERVER%/}/api/admin/updates" \
  -H "Authorization: Bearer $BOOKHUB_ADMIN_TOKEN" \
  -F "bundle=@$OUT/bundle.tgz" -F "runtimeVersion=$RV" -F "commit=$COMMIT" -F "message=$MESSAGE"
echo
echo "已发布。手机下次启动时下载，重启后生效。"
