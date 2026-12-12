#!/usr/bin/env bash
set -euo pipefail

list_only=false
if [ "${1:-}" = "--list" ]; then
  list_only=true
  shift
fi

if [ "$#" -ne 2 ]; then
  echo "usage: $0 [--list] <shard_index> <shard_count>" >&2
  exit 2
fi

shard=$1
total=$2
if ! [[ "$shard" =~ ^[0-9]+$ && "$total" =~ ^[1-9][0-9]*$ ]] || [ "$shard" -ge "$total" ]; then
  echo "invalid shard specification: shard=$shard total=$total" >&2
  exit 2
fi

unset GOROOT
export GOTOOLCHAIN=go1.27.3 CGO_ENABLED=0 GOFLAGS=-mod=readonly

# Process substitutions discard producer exit status. Check both discovery and
# planning before a partial result can reach go test.
if [ -n "${SAILRY_TEST_PACKAGES_FILE:-}" ]; then
  packages=$(cat -- "$SAILRY_TEST_PACKAGES_FILE")
else
  packages=$(go list ./...)
fi

# Assign packages deterministically using greedy longest-processing-time (LPT)
# balancing so slow desktop/assembly packages never pile onto one runner while
# guaranteeing every discovered package runs on exactly one shard.
plan=$(python3 -c '
import sys

shard = int(sys.argv[1])
total = int(sys.argv[2])
packages = {line.strip() for line in sys.stdin if line.strip()}
if len(packages) < total:
    sys.exit(f"cannot fill {total} shards with {len(packages)} packages")

weights = {
    "internal/assembly/codedesktop": 40,
    "internal/assembly/codehost": 35,
    "modules/code/ssh/desktop": 30,
    "modules/code/files/desktop": 25,
    "modules/code/worktrees/desktop": 20,
    "modules/code/git/desktop": 15,
    "modules/code/tasks/node": 15,
    "modules/code/tasks/service": 12,
    "modules/code/databases/desktop": 12,
    "modules/code/terminal/desktop": 10,
}

def weight(pkg: str) -> int:
    for suffix, cost in weights.items():
        if pkg == suffix or pkg.endswith("/" + suffix):
            return cost
    return 1

ordered = sorted(packages, key=lambda p: (-weight(p), p))
loads = [0] * total
buckets = [[] for _ in range(total)]
for pkg in ordered:
    target = min(range(total), key=lambda i: (loads[i], len(buckets[i]), i))
    buckets[target].append(pkg)
    loads[target] += weight(pkg)

assigned = [pkg for bucket in buckets for pkg in bucket]
if len(assigned) != len(packages) or set(assigned) != packages or not all(buckets):
    sys.exit("invalid test partition")

for pkg in sorted(buckets[shard]):
    print(pkg)
' "$shard" "$total" <<<"$packages")

if [ -z "$plan" ]; then
  echo "empty test shard: $shard/$total" >&2
  exit 1
fi
if [ "$list_only" = true ]; then
  printf '%s\n' "$plan"
  exit 0
fi

selected=()
while IFS= read -r pkg; do
  selected+=("$pkg")
done <<<"$plan"
printf 'Running shard %d/%d (%d packages)\n' "$shard" "$total" "${#selected[@]}"
go test -p 2 -timeout 15m "${selected[@]}"
