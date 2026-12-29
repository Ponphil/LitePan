#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
source scripts/lib/lpp.sh

staging="$(mktemp -d)"
trap 'rm -rf "$staging"' EXIT

lpp_build_standard_plugin "$staging" notify-push
(cd web && npm run build:notify-push-ui)
lpp_copy_layout "$staging" notify-push ui/dist
lpp_package "$staging" 2026-12-28
