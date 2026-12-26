#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
source scripts/lib/lpp.sh
staging="$(mktemp -d)"
trap 'rm -rf "$staging"' EXIT
lpp_build_standard_plugin "$staging" live-sources
lpp_copy_layout "$staging" live-sources ui
web/node_modules/.bin/tsc --ignoreConfig --strict --skipLibCheck --target ES2022 --module esnext \
  --lib ES2022,DOM --outDir "$staging/ui" plugins/live-sources/ui/app.ts
rm "$staging/ui/app.ts"
lpp_package "$staging" dist/live-sources-1.0.lpp 2026-12-26
