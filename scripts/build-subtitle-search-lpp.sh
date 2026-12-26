#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
source scripts/lib/lpp.sh

version="1.0"
staging="$(mktemp -d)"
trap 'rm -rf "$staging"' EXIT

(cd web && npm run build:subtitle-ui)

finish_staging() {
  local staging="$1" output="$2"
  shift 2
  lpp_copy_layout "$staging" subtitle-search ui
  rm -f "$staging/ui/app.ts"
  lpp_set_executables "$staging" subtitle-search "$@"
  lpp_package "$staging" "$output" 2026-12-23
}

if [ "$#" -gt 0 ]; then
  case "$1" in
    darwin-arm64|darwin-amd64|linux-amd64|linux-arm64) ;;
    *) echo "unknown platform: $1" >&2; exit 1 ;;
  esac
  dev_platform="$1"
  lpp_build_ffmpeg_plugin "$staging" subtitle-search "$dev_platform"
  finish_staging "$staging" "dist/dev/subtitle-search-$version-$dev_platform.lpp" "$dev_platform"
else
  lpp_build_ffmpeg_plugin "$staging" subtitle-search linux-amd64
  lpp_build_ffmpeg_plugin "$staging" subtitle-search linux-arm64
  finish_staging "$staging" "dist/subtitle-search-$version.lpp" linux-amd64 linux-arm64
fi
