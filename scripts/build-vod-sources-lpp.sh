#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
source scripts/lib/lpp.sh

staging="$(mktemp -d)"
trap 'rm -rf "$staging"' EXIT

lpp_build_standard_plugin "$staging" vod-sources
web/node_modules/.bin/vite build plugins/vod-sources/ui --base ./
lpp_copy_layout "$staging" vod-sources ui/dist
lpp_package "$staging" 2026-12-24
