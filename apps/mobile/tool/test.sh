#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/prepare.sh"
source "$root/apps/mobile/tool/workspace.sh" android
go test -run '^TestMobileKeyboardInsetsRebuildLayout$' github.com/egoist/mygo/internal/mobile
if [[ "${1:-}" == --touch ]]; then
  # Mixed changes already run all untagged tests in the regular Go shards.
  go test -tags=mobileui -run '^TestMarkdownNavigationInDrawer' ./internal/mobile/document
else
  go vet -tags=mobileui ./internal/mobile/... ./apps/mobile
  go test -tags=mobileui ./internal/mobile/... ./apps/mobile
fi
