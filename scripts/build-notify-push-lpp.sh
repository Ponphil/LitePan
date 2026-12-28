#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
source scripts/lib/lpp.sh

version="1.0"
staging="$(mktemp -d)"
trap 'rm -rf "$staging"' EXIT

lpp_build_standard_plugin "$staging" notify-push
(cd web && npm run build:notify-push-ui)
lpp_copy_layout "$staging" notify-push ui/dist
lpp_package "$staging" "dist/notify-push-$version.lpp" 2026-12-28
