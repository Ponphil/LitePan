#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
source scripts/lib/lpp.sh

staging="$(mktemp -d)"
trap 'rm -rf "$staging"' EXIT

(cd web && npm run build:subtitle-ui)

if [ "$#" -gt 0 ]; then
  case "$1" in
    darwin-arm64|darwin-amd64|linux-amd64|linux-arm64) ;;
    *) echo "unknown platform: $1" >&2; exit 1 ;;
  esac
  platforms=("$1")
else
  platforms=(linux-amd64 linux-arm64)
fi

for platform in "${platforms[@]}"; do
  lpp_build_ffmpeg_plugin "$staging" subtitle-search "$platform"
done
lpp_copy_layout "$staging" subtitle-search
mkdir -p "$staging/ui/dist"
cp plugins/subtitle-search/ui/{index.html,style.css,plugin.css} "$staging/ui/"
cp plugins/subtitle-search/ui/dist/app.js "$staging/ui/dist/"
lpp_set_executables "$staging" subtitle-search "${platforms[@]}"
lpp_package "$staging" 2026-12-23 "${1:-}"
