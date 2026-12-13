#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -r "$work"' EXIT
mkdir "$work/bin" "$work/server" "$work/build" "$work/old"
printf '3.12.0\n' > "$work/version"

cat > "$work/bin/gh" <<'FAKE_GH'
#!/usr/bin/env bash
set -euo pipefail
[[ "$1" == release ]] || exit 2
action=$2
shift 2
tag=$1
shift
case "$action" in
  view)
    [[ ${FAKE_MISSING:-0} == 0 ]] || exit 1
    printf '{"tagName":"%s","isDraft":%s,"isPrerelease":%s}\n' "$tag" "${FAKE_DRAFT:-false}" "${FAKE_PRERELEASE:-false}"
    ;;
  download)
    while [[ $# -gt 0 ]]; do
      case $1 in
        --dir) dir=$2; shift 2 ;;
        --pattern) shift 2 ;;
        *) exit 2 ;;
      esac
    done
    cp "$FAKE_SERVER"/x-ui-* "$dir/"
    ;;
  upload)
    printf 'upload\n' >> "$FAKE_CALLS"
    if [[ ${FAKE_FAIL_ALWAYS:-0} == 1 ]]; then
      exit 1
    fi
    if [[ ${FAKE_FAIL_ONCE:-0} == 1 && ! -e "$FAKE_MARKER" ]]; then
      cp "$1" "$FAKE_SERVER/$(basename "$1")"
      touch "$FAKE_MARKER"
      exit 1
    fi
    for path in "$@"; do
      [[ "$path" == --clobber ]] && continue
      cp "$path" "$FAKE_SERVER/$(basename "$path")"
    done
    if [[ ${FAKE_CORRUPT_ONCE:-0} == 1 && ! -e "$FAKE_MARKER" ]]; then
      printf broken > "$FAKE_SERVER/x-ui-linux-amd64.tar.gz"
      touch "$FAKE_MARKER"
    fi
    ;;
  *) exit 2 ;;
esac
FAKE_GH
chmod +x "$work/bin/gh"

make_assets() {
  local dir=$1 content=$2 stage
  stage=$(mktemp -d "$work/stage.XXXXXX")
  mkdir -p "$stage/x-ui/bin"
  printf '%s-linux' "$content" > "$stage/x-ui/x-ui"
  printf '%s-windows' "$content" > "$stage/x-ui/3x-ui.exe"
  for name in xray-linux-amd64 mtg-linux-amd64 xray-windows-amd64.exe mtg-windows-amd64.exe geoip.dat geosite.dat; do
    printf '%s-%s' "$content" "$name" > "$stage/x-ui/bin/$name"
  done
  tar -czf "$dir/x-ui-linux-amd64.tar.gz" -C "$stage" x-ui
  [[ ! -f "$dir/x-ui-windows-amd64.zip" ]] || rm "$dir/x-ui-windows-amd64.zip"
  (cd "$stage" && zip -qr "$dir/x-ui-windows-amd64.zip" x-ui)
  rm -r "$stage"
  (cd "$dir" && sha256sum x-ui-linux-amd64.tar.gz > x-ui-linux-amd64.tar.gz.sha256)
  (cd "$dir" && sha256sum x-ui-windows-amd64.zip > x-ui-windows-amd64.zip.sha256)
}
make_assets "$work/old" old
make_assets "$work/build" new

reset_fixture() {
  cp "$work/old"/x-ui-* "$work/server/"
  [[ ! -d "$work/backup" ]] || rm -r "$work/backup"
  : > "$work/calls"
  [[ ! -f "$work/marker" ]] || rm "$work/marker"
}
run_refresh() {
  env -u BASH_ENV PATH="$work/bin:$PATH" FAKE_SERVER="$work/server" \
    FAKE_CALLS="$work/calls" FAKE_MARKER="$work/marker" \
    RELEASE_VERSION_FILE="$work/version" RELEASE_ARTIFACTS_DIR="$work/build" \
    RELEASE_BACKUP_DIR="$work/backup" REFRESH_RELEASE_TAG="${TEST_TAG:-v3.12.0}" \
    bash "$root/scripts/refresh-existing-release.sh" "$@"
}
assert_same() {
  local expected=$1 name
  for name in x-ui-linux-amd64.tar.gz x-ui-linux-amd64.tar.gz.sha256 x-ui-windows-amd64.zip x-ui-windows-amd64.zip.sha256; do
    cmp "$expected/$name" "$work/server/$name"
  done
}
fail() { printf 'FAIL: %s\n' "$*" >&2; exit 1; }

# shellcheck source=../lib/release-build-mode.sh
source "$root/scripts/lib/release-build-mode.sh"
GITHUB_REF=refs/heads/main REFRESH_RELEASE_TAG='' is_development_build || fail 'ordinary branch build must use a dev version'
GITHUB_REF=refs/tags/v3.12.0 REFRESH_RELEASE_TAG='' is_development_build && fail 'tagged build used a dev version'
GITHUB_REF=refs/heads/test REFRESH_RELEASE_TAG=v3.12.0 is_development_build && fail 'release refresh used a dev version'

reset_fixture
run_refresh prepare
run_refresh publish
assert_same "$work/build"
[[ $(wc -l < "$work/calls") -eq 1 ]] || fail 'successful publish did not upload once'

reset_fixture
TEST_TAG=v3.12.1 run_refresh prepare && fail 'mismatched version was accepted'
[[ ! -s "$work/calls" ]] || fail 'mismatched version wrote assets'

reset_fixture
FAKE_DRAFT=true run_refresh prepare && fail 'draft release was accepted'
[[ ! -s "$work/calls" ]] || fail 'draft release wrote assets'

reset_fixture
FAKE_PRERELEASE=true run_refresh prepare && fail 'pre-release was accepted'
[[ ! -s "$work/calls" ]] || fail 'pre-release wrote assets'

reset_fixture
FAKE_MISSING=1 run_refresh prepare && fail 'missing release was accepted'
[[ ! -s "$work/calls" ]] || fail 'missing release wrote assets'

reset_fixture
printf corrupt >> "$work/build/x-ui-linux-amd64.tar.gz"
run_refresh prepare && fail 'corrupt build was accepted'
[[ ! -s "$work/calls" ]] || fail 'corrupt build wrote assets'
make_assets "$work/build" new

reset_fixture
printf 'not an archive' > "$work/build/x-ui-linux-amd64.tar.gz"
(cd "$work/build" && sha256sum x-ui-linux-amd64.tar.gz > x-ui-linux-amd64.tar.gz.sha256)
run_refresh prepare && fail 'invalid archive with a valid checksum was accepted'
[[ ! -s "$work/calls" ]] || fail 'invalid archive triggered an upload'
make_assets "$work/build" new

reset_fixture
mkdir "$work/empty"
tar -czf "$work/build/x-ui-linux-amd64.tar.gz" -C "$work/empty" .
(cd "$work/build" && sha256sum x-ui-linux-amd64.tar.gz > x-ui-linux-amd64.tar.gz.sha256)
run_refresh prepare && fail 'archive without the panel binary was accepted'
[[ ! -s "$work/calls" ]] || fail 'incomplete archive triggered an upload'
rm -r "$work/empty"
make_assets "$work/build" new

reset_fixture
printf corrupt >> "$work/server/x-ui-windows-amd64.zip"
run_refresh prepare && fail 'corrupt original release was accepted'
[[ ! -s "$work/calls" ]] || fail 'corrupt original release triggered an upload'

reset_fixture
run_refresh prepare
make_assets "$work/server" changed
run_refresh publish && fail 'a concurrently changed release was overwritten'
[[ ! -s "$work/calls" ]] || fail 'concurrent change triggered an upload'

reset_fixture
run_refresh prepare
FAKE_FAIL_ONCE=1 run_refresh publish && fail 'failed upload was reported as successful'
assert_same "$work/old"
[[ $(wc -l < "$work/calls") -eq 2 ]] || fail 'failed upload did not restore the backup'

reset_fixture
run_refresh prepare
if FAKE_FAIL_ALWAYS=1 run_refresh publish > "$work/failed-restore.log" 2>&1; then
  fail 'failed replacement and restore were reported as successful'
fi
grep -Fq 'automatic restore failed; use the release-backup workflow artifact' "$work/failed-restore.log" || fail 'failed restore did not identify the backup'
for name in x-ui-linux-amd64.tar.gz x-ui-linux-amd64.tar.gz.sha256 x-ui-windows-amd64.zip x-ui-windows-amd64.zip.sha256; do
  cmp "$work/old/$name" "$work/backup/$name"
done

reset_fixture
run_refresh prepare
FAKE_CORRUPT_ONCE=1 run_refresh publish && fail 'corrupt published asset was accepted'
assert_same "$work/old"
[[ $(wc -l < "$work/calls") -eq 2 ]] || fail 'bad published asset did not restore the backup'

printf 'PASS: explicit tag, preflight, unchanged release, replacement and recovery\n'
