#!/usr/bin/env bash
set -euo pipefail

# Use one workspace and the module's pinned MyGo for the client and packager.
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd -P)
cd "$root"
unset GOROOT
export GOTOOLCHAIN=go1.27.3 CGO_ENABLED=0 GOFLAGS=-mod=readonly
if [[ -z "${GOWORK:-}" ]]; then
  if [[ -f "$root/go.work" ]]; then
    export GOWORK="$root/go.work"
  else
    bash dev.sh
    export GOWORK="$root/.runtime/go.work"
  fi
fi
mkdir -p "$root/.runtime"
if ! go list -deps ./apps/mobile >/dev/null; then
  echo 'Check that the selected Harness workspace provides sdk/mobile.' >&2
  exit 1
fi
go build -o "$root/.runtime/mygo" github.com/egoist/mygo/cmd/mygo
