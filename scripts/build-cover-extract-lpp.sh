#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
source scripts/lib/lpp.sh

version="1.0"
staging="$(mktemp -d)"
trap 'rm -rf "$staging"' EXIT

(cd web && npm run build:cover-extract-ui)

finish_staging() {
  local staging="$1" output="$2"
  shift 2
  lpp_copy_layout "$staging" cover-extract ui/dist
  lpp_set_executables "$staging" cover-extract "$@"
  lpp_package "$staging" "$output" 2026-12-23
}

if [ "$#" -gt 0 ]; then
  # 仅用于当前开发机本地验证，不随正式版发布；正式发布包始终不包含 macOS。
  case "$1" in
    darwin-arm64|darwin-amd64|linux-amd64|linux-arm64) ;;
    *) echo "unknown platform: $1" >&2; exit 1 ;;
  esac
  dev_platform="$1"
  lpp_build_ffmpeg_plugin "$staging" cover-extract "$dev_platform"
  finish_staging "$staging" "dist/dev/cover-extract-$version-$dev_platform.lpp" "$dev_platform"
else
  lpp_build_ffmpeg_plugin "$staging" cover-extract linux-amd64
  lpp_build_ffmpeg_plugin "$staging" cover-extract linux-arm64
  finish_staging "$staging" "dist/cover-extract-$version.lpp" linux-amd64 linux-arm64
fi
