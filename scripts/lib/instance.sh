# Sourced by the scripts: loads this deployment's instance config (never part of the repo).
#   ${BOOKHUB_CONFIG_DIR:-~/.config/bookhub}/instance.env         ids, hosts, CI and publish settings
#   ${BOOKHUB_CONFIG_DIR:-~/.config/bookhub}/secrets.env          IPA passphrase, admin API token (chmod 600)
#   ${BOOKHUB_CONFIG_DIR:-~/.config/bookhub}/private-patterns.txt  regexes `instance.sh scan` refuses
# Variables already set in the environment win over the file.
BOOKHUB_CONFIG_DIR="${BOOKHUB_CONFIG_DIR:-$HOME/.config/bookhub}"
export BOOKHUB_CONFIG_DIR

instance_load() {
  for f in "$BOOKHUB_CONFIG_DIR/instance.env" "$BOOKHUB_CONFIG_DIR/secrets.env"; do
    instance_load_file "$f" || return 1
  done
}

instance_load_file() {
  f="$1"
  [ -f "$f" ] || return 0
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in ''|'#'*) continue ;; esac
    key="${line%%=*}"
    case "$key" in *[!A-Za-z0-9_]*|'') continue ;; esac
    eval "cur=\${$key+set}"
    [ "$cur" = set ] && continue
    eval "$line" 2>/dev/null || { echo "instance: cannot parse $f: $key" >&2; return 1; }
    export "$key"
  done < "$f"
}

# instance_require VAR... — exit with a hint when a setting is missing.
instance_require() {
  for v in "$@"; do
    eval "val=\${$v:-}"
    [ -n "$val" ] || { echo "missing $v — set it in $BOOKHUB_CONFIG_DIR/instance.env (see instance.env.example)" >&2; exit 1; }
  done
}

# GitHub repo the instance builds on: GH_REPO, else origin.
instance_repo() {
  [ -n "${GH_REPO:-}" ] && { echo "$GH_REPO"; return; }
  git remote get-url origin | sed -E 's#.*github.com[:/]##; s#\.git$##'
}
