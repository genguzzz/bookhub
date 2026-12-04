#!/usr/bin/env bash
# Copy the built reader bundle (reader/dist: reader.html + the lazily loaded pdf/ files) into app/assets/reader,
# where src/lib/readerBundle.ts picks every file up with require.context and installs it next to the book cache
# on the phone (docs/READER.md §2). Each file gets a `.bin` suffix so Metro treats it as an opaque asset
# (`.mjs` would otherwise be bundled as code; files without an extension could not be required at all).
# Run by scripts/ota.sh before `expo export`, and by CI before the IPA build. --build builds the reader first.
set -euo pipefail
APP="$(cd "$(dirname "$0")/.." && pwd)"
READER="$APP/../reader"
if [ "${1:-}" = "--build" ] || [ ! -f "$READER/dist/reader.html" ]; then
  echo "正在构建阅读器…"
  (cd "$READER" && { [ -d node_modules ] || npm ci --no-audit --no-fund; } && npm run build >/dev/null)
fi
[ -f "$READER/dist/reader.html" ] || { echo "reader/dist/reader.html 不存在：先在 reader/ 里 npm run build" >&2; exit 1; }
OUT="$APP/assets/reader"
rm -rf "$OUT"
mkdir -p "$OUT"
touch "$OUT/.gitkeep" # keeps the folder in git, so require.context resolves before the first sync
n=0
while IFS= read -r -d '' f; do
  rel="${f#"$READER/dist/"}"
  case "$rel" in csp-hashes.txt|*.map) continue ;; esac # server-side CSP input and source maps stay out of the app
  mkdir -p "$OUT/$(dirname "$rel")"
  cp "$f" "$OUT/$rel.bin"
  n=$((n + 1))
done < <(find "$READER/dist" -type f -print0)
echo "已同步阅读器：$n 个文件，$(du -sh "$OUT" | cut -f1)"
