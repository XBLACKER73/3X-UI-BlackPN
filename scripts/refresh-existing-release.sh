#!/usr/bin/env bash
set -euo pipefail

# Called only by an explicit workflow_dispatch; never creates or moves a tag.
tag=${REFRESH_RELEASE_TAG:-}
artifacts=${RELEASE_ARTIFACTS_DIR:-release-artifacts}
backup=${RELEASE_BACKUP_DIR:-release-backup}
version_file=${RELEASE_VERSION_FILE:-internal/config/version}
files=(x-ui-linux-amd64.tar.gz x-ui-linux-amd64.tar.gz.sha256 x-ui-windows-amd64.zip x-ui-windows-amd64.zip.sha256)

die() { printf 'release refresh: %s\n' "$*" >&2; exit 1; }
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || die 'an existing stable version tag is required'
[[ "$tag" == "v$(tr -d '[:space:]' < "$version_file")" ]] || die 'tag does not match the built panel version'

check_release() {
  local info
  info=$(gh release view "$tag" --json tagName,isDraft,isPrerelease)
  jq -e --arg tag "$tag" '.tagName == $tag and .isDraft == false and .isPrerelease == false' <<< "$info" > /dev/null || die 'target must be an existing published stable release'
}

check_files() {
  local dir=$1 archive expected actual linux_entries windows_entries name
  for archive in x-ui-linux-amd64.tar.gz x-ui-windows-amd64.zip; do
    [[ -f "$dir/$archive" && -f "$dir/$archive.sha256" ]] || die "missing $archive or its checksum"
    [[ $(wc -l < "$dir/$archive.sha256") -eq 1 ]] || die "invalid checksum file for $archive"
    IFS= read -r expected < "$dir/$archive.sha256"
    actual=$(sha256sum "$dir/$archive")
    actual=${actual%% *}
    [[ "$expected" == "$actual  $archive" ]] || die "checksum mismatch for $archive"
  done
  linux_entries=$(tar -tzf "$dir/x-ui-linux-amd64.tar.gz") || die 'invalid Linux archive'
  unzip -tq "$dir/x-ui-windows-amd64.zip" > /dev/null || die 'invalid Windows archive'
  windows_entries=$(unzip -Z1 "$dir/x-ui-windows-amd64.zip") || die 'cannot list Windows archive'
  for name in x-ui/x-ui x-ui/bin/xray-linux-amd64 x-ui/bin/mtg-linux-amd64 x-ui/bin/geoip.dat x-ui/bin/geosite.dat; do
    grep -Fxq "$name" <<< "$linux_entries" || die "Linux archive is missing $name"
  done
  for name in x-ui/3x-ui.exe x-ui/bin/xray-windows-amd64.exe x-ui/bin/mtg-windows-amd64.exe x-ui/bin/geoip.dat x-ui/bin/geosite.dat; do
    grep -Fxq "$name" <<< "$windows_entries" || die "Windows archive is missing $name"
  done
}

download() {
  gh release download "$tag" --dir "$1" \
    --pattern 'x-ui-linux-amd64.tar.gz*' --pattern 'x-ui-windows-amd64.zip*'
}

upload() {
  local dir=$1 name
  local paths=()
  for name in "${files[@]}"; do paths+=("$dir/$name"); done
  gh release upload "$tag" "${paths[@]}" --clobber
}

case ${1:-} in
  prepare)
    check_release
    check_files "$artifacts"
    mkdir "$backup"
    download "$backup"
    check_files "$backup"
    ;;
  publish)
    check_release
    check_files "$artifacts"
    check_files "$backup"
    tmp=$(mktemp -d)
    changed=0
    cleanup() {
      local result=$?
      trap - EXIT
      if (( result != 0 && changed )); then
        printf 'release refresh failed; attempting to restore the saved assets\n' >&2
        upload "$backup" || printf 'automatic restore failed; use the release-backup workflow artifact\n' >&2
      fi
      rm -r "$tmp"
      exit "$result"
    }
    trap cleanup EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM
    mkdir "$tmp/current" "$tmp/published"
    download "$tmp/current"
    check_files "$tmp/current"
    for name in "${files[@]}"; do
      cmp "$backup/$name" "$tmp/current/$name" || die 'release assets changed after the backup'
    done
    changed=1
    upload "$artifacts"
    download "$tmp/published"
    check_files "$tmp/published"
    for name in "${files[@]}"; do
      cmp "$artifacts/$name" "$tmp/published/$name" || die 'published assets differ from the builds'
    done
    changed=0
    printf 'refreshed %s with verified build assets\n' "$tag"
    ;;
  *) die 'usage: refresh-existing-release.sh prepare|publish' ;;
esac
