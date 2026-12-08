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

all_packages=()
if [ -n "${SAILRY_TEST_PACKAGES_FILE:-}" ]; then
  while IFS= read -r pkg; do
    [ -n "$pkg" ] && all_packages+=("$pkg")
  done < <(LC_ALL=C sort -u "$SAILRY_TEST_PACKAGES_FILE")
else
  unset GOROOT
  export GOTOOLCHAIN=go1.27.3 CGO_ENABLED=0
  while IFS= read -r pkg; do
    [ -n "$pkg" ] && all_packages+=("$pkg")
  done < <(go list ./... | LC_ALL=C sort -u)
fi

if [ "${#all_packages[@]}" -eq 0 ]; then
  echo "no packages discovered for sharding" >&2
  exit 1
fi

# Assign packages deterministically using greedy longest-processing-time (LPT)
# balancing so slow desktop/assembly packages never pile onto one runner while
# guaranteeing every discovered package runs on exactly one shard.
selected=()
while IFS= read -r pkg; do
  [ -n "$pkg" ] && selected+=("$pkg")
done < <(
  printf '%s\n' "${all_packages[@]}" | python3 -c '
import sys

shard = int(sys.argv[1])
total = int(sys.argv[2])
packages = [line.strip() for line in sys.stdin if line.strip()]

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

for pkg in sorted(buckets[shard]):
    print(pkg)
' "$shard" "$total"
)

if [ "$list_only" = true ]; then
  if [ "${#selected[@]}" -gt 0 ]; then
    printf '%s\n' "${selected[@]}"
  fi
  exit 0
fi

if [ "${#selected[@]}" -eq 0 ]; then
  exit 0
fi

unset GOROOT
export GOTOOLCHAIN=go1.27.3 CGO_ENABLED=0
printf 'Running shard %d/%d (%d packages)\n' "$shard" "$total" "${#selected[@]}"
go test -p 2 -timeout 15m "${selected[@]}"
