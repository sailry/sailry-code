#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)
cd "$root"
source cmd/package-env.sh
source cmd/sailry-code-desktop/windows/workspace.sh
bash "$SAILRY_HARNESS_DIR/cmd/sailry-desktop/windows/package.sh" "$@"
