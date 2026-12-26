#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
source scripts/lib/lpp.sh

version="1.0"
staging="$(mktemp -d)"
trap 'rm -rf "$staging"' EXIT

lpp_build_standard_plugin "$staging" vod-sources
lpp_copy_layout "$staging" vod-sources ui
lpp_package "$staging" "dist/vod-sources-$version.lpp" 2026-12-24
