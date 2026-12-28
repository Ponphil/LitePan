#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
source scripts/lib/lpp.sh
staging="$(mktemp -d)"
trap 'rm -rf "$staging"' EXIT
lpp_build_standard_plugin "$staging" live-sources
web/node_modules/.bin/tsc --ignoreConfig --strict --skipLibCheck --target ES2022 --module esnext \
  --lib ES2022,DOM --noEmit plugins/live-sources/ui/app.ts
web/node_modules/.bin/vite build plugins/live-sources/ui --base ./
lpp_copy_layout "$staging" live-sources ui/dist
lpp_package "$staging" dist/live-sources-1.0.lpp 2026-12-26
