#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
source scripts/lib/lpp.sh

version="1.0"
staging="$(mktemp -d)"
trap 'rm -rf "$staging"' EXIT

lpp_build_standard_plugin "$staging" local-cleanup
(cd web && npm run build:cleanup-ui)
lpp_copy_layout "$staging" local-cleanup ui/dist
lpp_package "$staging" "dist/local-cleanup-$version.lpp" 2026-12-23
