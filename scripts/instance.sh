#!/bin/sh
# Instance config helpers (config lives in ${BOOKHUB_CONFIG_DIR:-~/.config/bookhub}, never in the repo).
#   ./scripts/instance.sh ci              push APP_BUNDLE_ID, APP_SERVER, IPA_PASSPHRASE, MASK_TERMS (secrets) and
#                                         BUILD_NUMBER_BASE, IOS_RUNNER (variables) to GH_REPO; generates
#                                         IPA_PASSPHRASE into instance.env when it is missing
#   ./scripts/instance.sh scan            grep staged files (all tracked files if nothing is staged) for the
#                                         regexes in private-patterns.txt; exit 1 on a hit
#   ./scripts/instance.sh scan --text -   same for text on stdin (--text <file> for a file)
set -e
cd "$(dirname "$0")/.."
. scripts/lib/instance.sh

case "${1:-}" in
  ci)
    ENV_FILE="$BOOKHUB_CONFIG_DIR/instance.env"
    [ -f "$ENV_FILE" ] || { echo "no $ENV_FILE — copy instance.env.example there and edit it" >&2; exit 1; }
    if ! grep -q '^IPA_PASSPHRASE=.' "$ENV_FILE" && [ -z "${IPA_PASSPHRASE:-}" ]; then
      chmod 600 "$ENV_FILE"
      sed -i.bak '/^IPA_PASSPHRASE=/d' "$ENV_FILE" && rm -f "$ENV_FILE.bak"
      printf 'IPA_PASSPHRASE=%s\n' "$(openssl rand -hex 32)" >> "$ENV_FILE"
      echo "generated IPA_PASSPHRASE in $ENV_FILE"
    fi
    instance_load
    instance_require APP_BUNDLE_ID APP_SERVER IPA_PASSPHRASE
    REPO=$(instance_repo)
    for v in APP_BUNDLE_ID APP_SERVER IPA_PASSPHRASE MASK_TERMS; do
      eval "val=\${$v:-}"
      [ -n "$val" ] || continue
      printf '%s' "$val" | gh secret set "$v" -R "$REPO" >/dev/null
      echo "secret $v → $REPO"
    done
    gh variable set BUILD_NUMBER_BASE -R "$REPO" --body "${BUILD_NUMBER_BASE:-0}" >/dev/null
    echo "variable BUILD_NUMBER_BASE=${BUILD_NUMBER_BASE:-0} → $REPO"
    if [ -n "${IOS_RUNNER:-}" ]; then
      gh variable set IOS_RUNNER -R "$REPO" --body "$IOS_RUNNER" >/dev/null
      echo "variable IOS_RUNNER=$IOS_RUNNER → $REPO"
    fi
    ;;
  scan)
    PATTERNS="$BOOKHUB_CONFIG_DIR/private-patterns.txt"
    [ -f "$PATTERNS" ] || { echo "scan: no $PATTERNS, nothing to check" >&2; exit 0; }
    # Drop comments and blank lines.
    PAT=$(mktemp); trap 'rm -f "$PAT"' EXIT
    grep -v -e '^#' -e '^[[:space:]]*$' "$PATTERNS" > "$PAT" || true
    [ -s "$PAT" ] || exit 0
    if [ "${2:-}" = --text ]; then
      SRC="${3:--}"
      # grep -P takes one pattern: join the lines as alternatives.
      if grep -n -i -P "$(sed 's/.*/(?:&)/' "$PAT" | paste -sd'|' -)" "$SRC"; then echo "scan: private terms found in the text above" >&2; exit 1; fi
      exit 0
    fi
    FILES=$(git diff --cached --name-only --diff-filter=ACMR)
    if [ -n "$FILES" ]; then
      HITS=$(echo "$FILES" | grep -v 'package-lock\.json$' | tr '\n' '\0' | xargs -0 -r git grep --cached -n -I -i -P -f "$PAT" -- || true)
    else
      HITS=$(git grep --cached -n -I -i -P -f "$PAT" -- . ':!*package-lock.json' || true)
    fi
    if [ -n "$HITS" ]; then echo "$HITS"; echo "scan: private terms found (patterns: $PATTERNS)" >&2; exit 1; fi
    echo "scan: clean"
    ;;
  *) sed -n '2,8p' "$0" >&2; exit 1 ;;
esac
