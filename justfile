set shell := ["bash", "-euo", "pipefail", "-c"]

# Prefer the project-local Flutter SDK when installed.
flutter_bin := justfile_directory() / ".runtime/flutter/bin"
path_separator := if os_family() == "windows" { ";" } else { ":" }
export PATH := flutter_bin + path_separator + env("PATH")

# List the independent Code development commands.
default:
    @just --list

# Prepare the exact Harness SDK pin without plugin/theme repositories or manifest changes.
bootstrap:
    bash dev.sh

# Run Code's default without --data-dir; dev uses ~/.sailry-code-dev, demo uses an isolated synthetic workspace, other names use .runtime/profiles/<name>.
[positional-arguments]
desktop *args:
    bash dev.sh desktop ${1+"$@"}

# Prepare the required local Turso library, or use SAILRY_TURSO_LIB.
native:
    bash dev.sh native

# Rebuild Turso after changing its native source, ABI, pins or target.
native-build:
    bash dev.sh native-build

# Build the Code module with the selected workspace and read-only manifests.
[positional-arguments]
build *args:
    if [ $# -eq 0 ]; then set -- ./...; fi; bash dev.sh build "$@"

# Run the Code module's Go tests; auto-resolves local Turso runtime when built.
[positional-arguments]
test *args:
    if [ $# -eq 0 ]; then set -- ./...; fi; bash dev.sh test "$@"

# Run race detector on concurrency-critical packages.
test-race:
    unset GOROOT && export GOTOOLCHAIN=go1.27.3 CGO_ENABLED=1 GOFLAGS=-mod=readonly && bash dev.sh test -race ./modules/code/tasks/service ./modules/code/tasks/node ./modules/code/ssh/service ./modules/code/ssh/service/transport ./modules/code/databases/service ./modules/code/git/service ./modules/code/terminal/service ./modules/code/terminal/node ./modules/code/worktrees/node ./internal/codecmd

# Vet the Code module with the selected workspace and read-only manifests.
[positional-arguments]
vet *args:
    if [ $# -eq 0 ]; then set -- ./...; fi; bash dev.sh vet "$@"

# Run closed script fixtures in parallel without compiling Go or native code.
test-scripts:
    #!/usr/bin/env bash
    set -euo pipefail
    pids=()
    for f in .github/scripts/test_*.py; do
      python3 -B -m unittest discover -s .github/scripts -p "$(basename "$f")" &
      pids+=($!)
    done
    status=0
    for pid in "${pids[@]}"; do
      wait "$pid" || status=1
    done
    exit "$status"

# List phones and running simulators recognized by Flutter.
mobile-devices:
    flutter devices

# Prepare pinned Flutter dependencies and the Harness mobile bridge link.
mobile-prepare:
    sh apps/mobile/tool/prepare.sh

# Run the mobile app; optionally pass a device ID from `just mobile-devices`.
[working-directory('apps/mobile')]
mobile device="": mobile-prepare
    flutter run --no-pub --target lib/main.dart {{ if device == "" { "" } else { "-d " + quote(device) } }}

# Analyze and test the Flutter mobile app.
[working-directory('apps/mobile')]
mobile-test: mobile-prepare
    flutter analyze
    flutter test --concurrency=$(nproc 2>/dev/null || sysctl -n hw.ncpu 2>/dev/null || echo 4)

# Build the Android arm64 debug APK.
[working-directory('apps/mobile')]
mobile-apk: mobile-prepare
    flutter build apk --debug --no-pub --target lib/main.dart --target-platform android-arm64

# Build the iOS Simulator debug application.
[working-directory('apps/mobile')]
mobile-ios: mobile-prepare
    flutter build ios --simulator --debug --no-pub --target lib/main.dart
