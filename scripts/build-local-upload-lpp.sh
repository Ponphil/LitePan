#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
source scripts/lib/lpp.sh

version="1.0"
staging="$(mktemp -d)"
trap 'rm -rf "$staging"' EXIT

lpp_build_standard_plugin "$staging" local-upload
(cd web && npm run build:local-upload-ui)
lpp_copy_layout "$staging" local-upload ui/dist
lpp_package "$staging" "dist/local-upload-$version.lpp" 2026-12-23
