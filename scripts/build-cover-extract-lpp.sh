#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
source scripts/lib/lpp.sh

staging="$(mktemp -d)"
trap 'rm -rf "$staging"' EXIT

(cd web && npm run build:cover-extract-ui)

if [ "$#" -gt 0 ]; then
  # 仅用于当前开发机本地验证，不随正式版发布；正式发布包始终不包含 macOS。
  case "$1" in
    darwin-arm64|darwin-amd64|linux-amd64|linux-arm64) ;;
    *) echo "unknown platform: $1" >&2; exit 1 ;;
  esac
  platforms=("$1")
else
  platforms=(linux-amd64 linux-arm64)
fi

for platform in "${platforms[@]}"; do
  lpp_build_ffmpeg_plugin "$staging" cover-extract "$platform"
done
lpp_copy_layout "$staging" cover-extract ui/dist
lpp_set_executables "$staging" cover-extract "${platforms[@]}"
lpp_package "$staging" 2026-12-23 "${1:-}"
