#!/usr/bin/env bash
# Usage: bash tools/mygo1/check.sh ../sailry-go [command ...]
# Select the beta by version, not replace: platform builds patch the pinned module.
set -euo pipefail
unset GOROOT
export GOTOOLCHAIN=go1.27.3 CGO_ENABLED=0 GOFLAGS=-mod=readonly
harness=$(cd "${1:?Pass the local Harness source directory}" && pwd -P)
shift
root=$(cd "$(dirname "$0")/../.." && pwd -P)
cd "$root"
h=github.com/sailry/sailry-harness
if ! grep -qxF "module $h" "$harness/go.mod"; then
  echo "Not a Harness source directory: $harness" >&2
  exit 1
fi
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
(cd "$tmp" && GOWORK=off go work init "$root" "$harness" "$root/tools/mygo1")
export GOWORK="$tmp/go.work"
version=$(go list -m -f '{{if not .Replace}}{{.Version}}{{end}}' github.com/egoist/mygo)
if ! grep -qxF "require github.com/egoist/mygo $version" tools/mygo1/go.mod; then
  echo 'Expected the exact MyGo beta without replacement' >&2
  exit 1
fi
go mod download github.com/egoist/mygo
export GOFLAGS="$GOFLAGS -tags=mygo1"
if (( $# )); then
  "$@"
else
  packages=(
    ./internal/desktop/connectionselection ./modules/code/terminal/service ./internal/mobile/i18n
    "$h"/internal/desktop/{style,icons,theme,i18n,uitest,reader,exporter,mathview,rows,markdown,kit/crychic,kit/crychic/mermaid,floating,toast}
    "$h"/internal/desktop/{kit,onboarding,viewapi} "$h/sdk/desktop/controls"
    "$h/internal/hostui" ./cmd/sailry-code-host
    "$h"/sdk/desktop/{theme,shell} "$h/examples/minimal" "$h/cmd/harness"
  )
  go vet "${packages[@]}"
  go test -count=1 "${packages[@]}"
  go build -o /dev/null ./cmd/sailry-code-host
  mobile_packages=(./internal/mobile/... ./apps/mobile)
  # An explicit -tags overrides GOFLAGS, so keep both the engine and app tags.
  go vet -tags=mygo1,mobileui "${mobile_packages[@]}"
  go build -tags=mygo1,mobileui -o /dev/null ./apps/mobile
  mkdir -p "$root/.runtime"
  for platform in android ios; do
    # The platform script installs an EXIT trap. Isolate it from our workspace.
    (
      source apps/mobile/tool/workspace.sh "$platform"
      test "$(go list -m -f '{{.Dir}}' github.com/egoist/mygo)" = "$stage/mygo"
      go test -count=1 -tags=mygo1,mobileui "${mobile_packages[@]}"
      go test -count=1 -tags=mygo1,mobileui -run '^TestTouch' github.com/egoist/mygo/ui
    )
  done
fi
