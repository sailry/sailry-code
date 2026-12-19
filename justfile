set shell := ["bash", "-euo", "pipefail", "-c"]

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

# Open the seeded Chinese Code workspace without resetting existing demo data.
demo: (desktop "demo" "zh-CN")

# Inspect captured registrations or use 'just event source' for static call sites.
[positional-arguments]
event *args:
    bash dev.sh event ${1+"$@"}

# List captured turn IDs or inspect one turn using --turn ID.
[positional-arguments]
trace *args:
    bash dev.sh trace ${1+"$@"}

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

# Run isolated performance scenarios. See tools/perf/README.md for budgets and profiles.
perf:
    bash dev.sh perf quick

# Use the larger fixtures and exercise recovery, multi-agent and memory workloads.
perf-full:
    bash dev.sh perf full

# Repeatedly switch real persisted sessions for the specified Go duration.
perf-soak duration="30m":
    bash dev.sh perf soak -duration={{ quote(duration) }}

# Explicitly accept the latest passing run of this mode as its baseline.
perf-baseline mode="quick":
    bash dev.sh perf baseline {{ quote(mode) }}

# Recheck the last report against an existing matching baseline, without rerunning tests.
perf-compare mode="quick":
    bash dev.sh perf compare {{ quote(mode) }}

# Check idle pages, long histories and child tabs in isolated processes (640 to 3072 MiB).
stress-memory mib="640":
    #!/usr/bin/env bash
    set -euo pipefail
    export SAILRY_MEMORY_STRESS={{ quote(mib) }}
    export SAILRY_CHILD_TABS=32 SAILRY_CHILD_ROUNDS=20 SAILRY_CHILD_PASSES=3
    output=$(mktemp)
    trap 'rm -f "$output"' EXIT
    # The tester otherwise keeps a per-frame inspector timeline for the entire run.
    bash dev.sh test -p 1 -count=1 -v -timeout=10m -tags="$(cat cmd/code.tags),mygo_noinspector" \
      -run '^Test(IdlePageStress|IdlePageRealTime|IdlePagesRequireSustainedExcessAndCooldown|AgentHistoryMemoryStress|ResponsesMemoryStress|ChildPanelStress|OverviewPreviewChurn|CrossArtifactReopen|DocumentImageMemoryStress|TranscriptBindingsBoundedAcrossSessions)$' \
      github.com/sailry/sailry-harness/internal/{memory,node/store,node/agent/model,desktop/conversation,desktop/live} | tee "$output"
    for name in IdlePageStress AgentHistoryMemoryStress ChildPanelStress DocumentImageMemoryStress TranscriptBindingsBoundedAcrossSessions; do
      grep -q "^--- PASS: Test$name " "$output" || { echo "Missing Test$name. Check the local Harness revision and platform." >&2; exit 1; }
    done

# Run race detector on concurrency-critical packages.
test-race:
    bash dev.sh test -race ./modules/code/tasks/service ./modules/code/tasks/node ./modules/code/ssh/service ./modules/code/ssh/service/transport ./modules/code/databases/service ./modules/code/git/service ./modules/code/terminal/service ./modules/code/terminal/node ./modules/code/worktrees/node ./internal/codecmd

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

# List connected Android devices and running iOS simulators.
mobile-devices:
    bash apps/mobile/tool/run.sh --list

# Build the workspace's pinned MyGo tool.
mobile-prepare:
    bash apps/mobile/tool/prepare.sh

# Install and run an isolated preview on one phone or simulator.
mobile device="":
    bash apps/mobile/tool/run.sh {{ quote(device) }}

# Check the native mobile UI, protocol adapters and release metadata.
mobile-test:
    bash apps/mobile/tool/test.sh
    bash dev.sh test ./internal/archcheck

# Build an Android ARM64 preview APK.
mobile-apk:
    bash apps/mobile/tool/build.sh android

# Build an iOS simulator preview.
mobile-ios:
    bash apps/mobile/tool/build.sh ios-simulator
