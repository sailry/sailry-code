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
if [[ -z "$version" ]]; then
  echo 'Windows builds require pinned MyGo; remove any MyGo workspace use or replace directive.' >&2
  exit 1
elif [[ "$version" != v1.0.0-beta.14 ]]; then
  echo "Review Windows patches for MyGo $version" >&2
  exit 1
else
  # Module metadata can be present before the source has been downloaded.
  go mod download github.com/egoist/mygo
  pinned=$(go list -m -f '{{.Dir}}' github.com/egoist/mygo)
  test -n "$pinned"
  cp -R "$pinned" "$stage/mygo"
  chmod -R u+w "$stage/mygo"
  GIT_CEILING_DIRECTORIES="$stage" git -C "$stage/mygo" apply --no-index "$PWD/cmd/sailry-code-desktop/windows/mygo-device-release.patch"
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
