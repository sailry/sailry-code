#!/usr/bin/env bash
set -euo pipefail

# Manual distribution builds and tag builds must target the same app identities.
# Print only validated values, never raw metadata from the workspace.
jq -ers --arg version "${1:-}" --arg build "${2:-}" '
  select(length == 1) | .[0] |
  select(.identifier == "com.sailry.sailryMobile" and .android.identifier == "com.sailry.sailry_mobile") |
  select(.version | strings | test("\\A[0-9]+\\.[0-9]+\\.[0-9]+(-[0-9A-Za-z.-]+)?\\z")) |
  select(.android.versionCode | numbers | . > 0 and . == floor and . <= 2100000000) |
  select(.ios.buildNumber | strings | test("\\A[1-9][0-9]*\\z")) |
  select(.ios.buildNumber == (.android.versionCode | tostring)) |
  select(($version == "" or .version == $version) and ($build == "" or .ios.buildNumber == $build)) |
  [.version, .ios.buildNumber] | @tsv
' apps/mobile/mygo.json || { echo 'Invalid Code Mobile identifiers, version or build numbers' >&2; exit 1; }
