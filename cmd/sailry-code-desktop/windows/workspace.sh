#!/usr/bin/env bash
# Source in a subshell to build against a private copy of the pinned MyGo.
# A final D3D11 Release can block the window thread during shutdown.
set -euo pipefail
mkdir -p .runtime
stage=$(mktemp -d "$PWD/.runtime/mygo-windows.XXXXXXXX")
work=
cleanup_windows_workspace() {
  if [[ -n "$work" ]]; then rm -f -- "$work" "$work.sum"; fi
  rm -rf -- "$stage"
}
trap cleanup_windows_workspace EXIT
version=$(go list -m -f '{{if and .Version (not .Replace)}}{{.Version}}{{end}}' github.com/egoist/mygo)
if [[ -n "$version" ]]; then
  # Module metadata can be present before the source has been downloaded.
  go mod download github.com/egoist/mygo
  pinned=$(go list -m -f '{{.Dir}}' github.com/egoist/mygo)
  test -n "$pinned"
  cp -R "$pinned" "$stage/mygo"
  chmod -R u+w "$stage/mygo"
  GIT_CEILING_DIRECTORIES="$stage" git -C "$stage/mygo" apply --no-index --unidiff-zero "$PWD/cmd/sailry-code-desktop/windows/mygo-device-release.patch"
  grep -Fq 'go deviceCall(dev, release)' "$stage/mygo/internal/gpu/d3d11/device/shared.go"
  base=$(go env GOWORK)
  if [[ -f "$base" ]]; then
    work=$(mktemp "$base.windows.XXXXXXXX")
    cp "$base" "$work"
    export GOWORK="$work"
  else
    (cd "$stage" && go work init "$OLDPWD")
    export GOWORK="$stage/go.work"
  fi
  go work edit -use="$stage/mygo"
fi
