#!/bin/sh
# Instance config helpers (config lives in ${BOOKHUB_CONFIG_DIR:-~/.config/bookhub}, never in the repo).
#   ./scripts/instance.sh init            create the config dir, instance.env from the template, private-patterns.txt;
#                                         enable the leak-check git hooks; add the upstream remote (no tags)
#   ./scripts/instance.sh check           what is set (secrets shown as "set") and what is missing
#   ./scripts/instance.sh ci              push APP_BUNDLE_ID, APP_SERVER, IPA_PASSPHRASE, MASK_TERMS (secrets) and
#                                         BUILD_NUMBER_BASE, IOS_RUNNER (variables) to GH_REPO; generates
#                                         IPA_PASSPHRASE into instance.env when it is missing
#   ./scripts/instance.sh scan            grep staged files (all tracked files if nothing is staged) for the
#                                         regexes in private-patterns.txt; exit 1 on a hit
#   ./scripts/instance.sh scan --text -   same for text on stdin (--text <file> for a file)
set -e
cd "$(dirname "$0")/.."
. scripts/lib/instance.sh

UPSTREAM_URL=https://github.com/genguzzz/bookhub.git
case "${1:-check}" in
  init)
    mkdir -p "$BOOKHUB_CONFIG_DIR" && chmod 700 "$BOOKHUB_CONFIG_DIR"
    [ -f "$BOOKHUB_CONFIG_DIR/instance.env" ] || { cp instance.env.example "$BOOKHUB_CONFIG_DIR/instance.env"; chmod 600 "$BOOKHUB_CONFIG_DIR/instance.env"; echo "created $BOOKHUB_CONFIG_DIR/instance.env — fill it in"; }
    [ -f "$BOOKHUB_CONFIG_DIR/secrets.env" ] || { (umask 077; cp secrets.env.example "$BOOKHUB_CONFIG_DIR/secrets.env"); echo "created $BOOKHUB_CONFIG_DIR/secrets.env (chmod 600)"; }
    [ -f "$BOOKHUB_CONFIG_DIR/private-patterns.txt" ] || printf '%s\n' "# One regex per line, checked (case-insensitive) before every commit: your domains, hostnames, IPs, names, paths." \
      "# The bundle id and hosts in instance.env are checked automatically." > "$BOOKHUB_CONFIG_DIR/private-patterns.txt"
    git config core.hooksPath .githooks
    echo "git hooks enabled (.githooks: leak check of staged files, commit message and identity)"
    if ! git remote get-url upstream >/dev/null 2>&1 && [ "$(git remote get-url origin 2>/dev/null | sed 's#\.git$##')" != "${UPSTREAM_URL%.git}" ]; then
      git remote add upstream "$UPSTREAM_URL" && git config remote.upstream.tagOpt --no-tags && echo "added remote upstream (no tags)"
    fi
    ;;
  check)
    instance_load
    for v in APP_BUNDLE_ID APP_SERVER GH_REPO DEPLOY_HOST DEPLOY_DIR DEPLOY_ARCH NGINX_SITE_PATH PUBLISH_SSH_HOST SOURCE_JSON_URL; do
      eval "val=\${$v:-}"; printf '%-18s %s\n' "$v" "${val:-—}"
    done
    for v in IPA_PASSPHRASE BOOKHUB_ADMIN_TOKEN; do
      eval "val=\${$v:-}"; printf '%-18s %s\n' "$v" "$([ -n "$val" ] && echo "set (${#val} chars)" || echo —)"
    done
    [ "$(git config core.hooksPath)" = .githooks ] || echo "warning: leak-check hooks off — run: ./scripts/instance.sh init" >&2
    ;;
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
    # Drop comments and blank lines; add this instance's own values (bundle id, hosts) unless they are placeholders.
    PAT=$(mktemp); trap 'rm -f "$PAT"' EXIT
    [ -f "$PATTERNS" ] && { grep -v -e '^#' -e '^[[:space:]]*$' "$PATTERNS" > "$PAT" || true; }
    instance_load
    for v in "${APP_BUNDLE_ID:-}" "$(echo "${APP_SERVER:-}" | sed -E 's#^[a-z]+://##; s#[:/].*##')" "$(echo "${SOURCE_JSON_URL:-}" | sed -E 's#^[a-z]+://##; s#[:/].*##')"; do
      case "$v" in ''|*example*) continue ;; esac
      printf '%s\n' "$v" | sed 's/[.[\*^$()+?{|]/\\&/g' >> "$PAT"
    done
    [ -s "$PAT" ] || exit 0
    [ "${2:-}" = --staged ] && shift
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
