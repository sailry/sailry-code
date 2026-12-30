#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/prepare.sh"
source "$root/apps/mobile/tool/workspace.sh" android
go test -run '^Test(Network|MobileNetworkHandover)$' github.com/egoist/mygo
go test -run '^Test(MobileFrameInsets|MobileLiteralInput|MobileReadOnlySelection|TouchPansSelectableText|FlingAndroidIntoEnd|FlingIntoPullRefreshTop|FlingDiagonalIntoPullRefreshTop|TouchLongPress|WidgetInputPrivacyAndReadonly|TouchDraggableAxisInScroll|TouchSlidersRespectDragAxis|TouchLocksAxis)$' github.com/egoist/mygo/ui
go test -run '^Test(MobileMarkdownTouch|MobileMarkdownHold|FingerPansOverView|ViewLinks)$' github.com/egoist/mygo/ui/markdown
if [[ "${1:-}" == --touch ]]; then
  # Mixed changes already run all untagged tests in the regular Go shards.
  go test -tags=mobileui -run '^Test(MarkdownNavigationInDrawer|MessageLongPress|DelayedPressInHorizontalStrip|HorizontalStrip|SwipeBackRespectsHorizontalContent|.*Keyboard|.*SafeInset)' ./internal/mobile/document ./internal/mobile ./internal/mobile/term ./internal/mobile/viewport ./internal/mobile/resources
else
  go vet -tags=mobileui ./internal/mobile/... ./apps/mobile
  go test -tags=mobileui ./internal/mobile/... ./apps/mobile
fi
