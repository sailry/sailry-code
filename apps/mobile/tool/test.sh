#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/prepare.sh"
source "$root/apps/mobile/tool/workspace.sh" android
go test -run '^TestMobileKeyboardInsetsRebuildLayout$' github.com/egoist/mygo/internal/mobile
go test -run '^Test(MobileReadOnlySelection|TouchPansSelectableText|FlingAndroidIntoEnd|TouchLongPress|WidgetInputPrivacyAndReadonly)$' github.com/egoist/mygo/ui
go test -run '^Test(MobileMarkdownTouch|MobileMarkdownHold|FingerPansOverView|ViewLinks)$' github.com/egoist/mygo/ui/markdown
if [[ "${1:-}" == --touch ]]; then
  # Mixed changes already run all untagged tests in the regular Go shards.
  go test -tags=mobileui -run '^Test(MarkdownNavigationInDrawer|MessageLongPress|DelayedPressInHorizontalStrip|SwipeBackRespectsHorizontalContent)' ./internal/mobile/document ./internal/mobile
else
  go vet -tags=mobileui ./internal/mobile/... ./apps/mobile
  go test -tags=mobileui ./internal/mobile/... ./apps/mobile
fi
