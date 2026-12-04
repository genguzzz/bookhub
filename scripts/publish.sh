#!/bin/sh
# Get the IPA of a release build and put it where your phones install from.
#   ./scripts/publish.sh 0.2.0 [--force]       POST it to your software-source publisher (api mode below)
#   ./scripts/publish.sh 0.2.0 --out <dir>     only save the IPA (+ ipa.env) to <dir>, e.g. for Sideloadly/AltStore
# Waits for the v0.2.0 CI run on GH_REPO, then takes the IPA from it:
#   - instance build (IPA_PASSPHRASE secret set): the encrypted artifact, decrypted with IPA_PASSPHRASE
#   - public build: the GitHub Release asset
# api mode (instance.env): the IPA is copied to PUBLISH_SSH_HOST and POSTed from there to PUBLISH_URL
# (multipart: ipa icon bundleId version build name minIos notes force). The publisher token is read on
# that host by PUBLISH_TOKEN_CMD and never leaves it. --force replaces a version the source already lists.
set -e
cd "$(dirname "$0")/.."
. scripts/lib/instance.sh
instance_load
VERSION="$1"
shift || true
FORCE=0
OUT=
while [ $# -gt 0 ]; do
  case "$1" in
    --force) FORCE=1 ;;
    --out) OUT="$2"; shift ;;
    *) echo "unknown option $1" >&2; exit 1 ;;
  esac
  shift
done
echo "$VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$' || { echo "usage: $0 X.Y.Z [--force] [--out dir]" >&2; exit 1; }
[ -n "$OUT" ] || instance_require PUBLISH_URL PUBLISH_SSH_HOST PUBLISH_TOKEN_CMD
REPO=$(instance_repo)

TAG_SHA=$(git rev-list -n 1 "v$VERSION")
echo "waiting for the v$VERSION build on $REPO…"
for i in $(seq 1 30); do
  # Match the tag's commit: a re-tagged version also has older (e.g. cancelled) runs on the same ref.
  RUN=$(gh run list -R "$REPO" --workflow ios.yml --branch "v$VERSION" --limit 10 --json databaseId,headSha \
    -q ".[] | select(.headSha == \"$TAG_SHA\") | .databaseId" 2>/dev/null | head -1 || true)
  [ -n "$RUN" ] && break
  sleep 10
done
[ -n "$RUN" ] || { echo "no CI run for v$VERSION on $REPO" >&2; exit 1; }
gh run watch "$RUN" -R "$REPO" --exit-status --interval 30 >/dev/null || { echo "CI run $RUN failed: gh run view $RUN -R $REPO --log-failed" >&2; exit 1; }

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
if gh run download "$RUN" -R "$REPO" --pattern 'ipa-encrypted-*' --dir "$TMP/enc" 2>/dev/null; then
  instance_require IPA_PASSPHRASE
  ENC=$(find "$TMP/enc" -name '*.tar.enc' | head -1)
  openssl enc -d -aes-256-cbc -pbkdf2 -iter 200000 -pass env:IPA_PASSPHRASE -in "$ENC" | tar xf - -C "$TMP" \
    || { echo "cannot decrypt the artifact: IPA_PASSPHRASE differs from the repo secret (rerun ./scripts/instance.sh ci and rebuild)" >&2; exit 1; }
else
  gh release download "v$VERSION" -R "$REPO" --dir "$TMP" --pattern '*.ipa' --pattern 'ipa.env'
fi
. "$TMP/ipa.env"
IPA=$(ls "$TMP"/*.ipa)
echo "IPA: $(basename "$IPA") $(du -h "$IPA" | cut -f1), $BUNDLE_ID $VERSION ($BUILD), min iOS $MIN_IOS"

if [ -n "$OUT" ]; then
  mkdir -p "$OUT"
  cp "$IPA" "$TMP/ipa.env" "$OUT/"
  echo "saved to $OUT/$(basename "$IPA")"
  exit 0
fi
NOTES=$(git for-each-ref "refs/tags/v$VERSION" --format='%(contents:subject)%0a%0a%(contents:body)' | sed '/^-----BEGIN PGP/,$d' | head -c 1000)

# Run the call on the publisher's host; its token is read there and never printed or sent back.
scp -q "$IPA" "$PUBLISH_SSH_HOST:/tmp/bookhub-publish.ipa"
scp -q app/assets/icon.png "$PUBLISH_SSH_HOST:/tmp/bookhub-publish-icon.png"
printf '%s' "$NOTES" | ssh "$PUBLISH_SSH_HOST" "T=\$($PUBLISH_TOKEN_CMD); \
  curl -sS --fail-with-body -X POST '$PUBLISH_URL' -H \"Authorization: Bearer \$T\" \
  -F ipa=@/tmp/bookhub-publish.ipa -F icon=@/tmp/bookhub-publish-icon.png -F bundleId='$BUNDLE_ID' -F version='$VERSION' -F build='$BUILD' \
  -F name='$APP_NAME' -F minIos='$MIN_IOS' -F notes='<-' -F force=$FORCE; S=\$?; rm -f /tmp/bookhub-publish.ipa /tmp/bookhub-publish-icon.png; exit \$S"
echo

if [ -n "${SOURCE_JSON_URL:-}" ]; then
  GOT=$(curl -sS "$SOURCE_JSON_URL" | node -e 'let s="";process.stdin.on("data",d=>s+=d).on("end",()=>{const j=JSON.parse(s);const a=(j.apps||[]).find(x=>x.bundleIdentifier===process.argv[1]||x.bundleId===process.argv[1]);console.log(a?a.version:"")})' "$BUNDLE_ID" 2>/dev/null || true)
  [ "$GOT" = "$VERSION" ] && echo "published $VERSION — source lists $GOT ($SOURCE_JSON_URL)" || echo "warning: source lists '${GOT:-?}', expected $VERSION (cached?)" >&2
else
  echo "published $VERSION"
fi
