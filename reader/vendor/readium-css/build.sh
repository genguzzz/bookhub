#!/usr/bin/env bash
# Regenerates the vendored Readium CSS subset (README.md) from a release tag with Readium's own PostCSS build:
#   reader/vendor/readium-css/build.sh [tag]      (default: the version in README.md)
# Only the user-settings modules the reader uses go into readium-after.css: Readium's pagination, scroll, column,
# line-length and zoom font-size modules are left out, because foliate-js paginates and the reader sizes text itself.
set -euo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
TAG="${1:-$(sed -n 's/^Version: //p' "$HERE/README.md")}"
WORK="$(mktemp -d /tmp/readium-css.XXXXXX)"
trap 'rm -rf "$WORK"' EXIT
git clone -q --depth 1 --branch "$TAG" https://github.com/readium/readium-css.git "$WORK/src"
cd "$WORK/src"
npm ci --no-audit --no-fund --ignore-scripts >/dev/null
M=modules/user-settings-submodules
{
  echo '@import "../ReadiumCSS-config.css";'
  echo '@import "modules/ReadiumCSS-namespaces.css";'
  for m in customColors textAlign bodyHyphens fontFamily lineHeight paraSpacing paraIndent letterSpacing; do
    echo "@import \"$M/ReadiumCSS-${m}_pref.css\";"
  done
} > css/src/ReadiumCSS-after-bookhub.css
build() { npx postcss "css/src/$1" -o "$HERE/$2" 2>/dev/null; }
build ReadiumCSS-before.css readium-before.css
build ReadiumCSS-default.css readium-default.css
build ReadiumCSS-default-cjk-horizontal.css readium-default-cjk.css
build ReadiumCSS-after-bookhub.css readium-after.css
cp LICENSE "$HERE/LICENSE"
echo "Readium CSS $TAG → $HERE"
