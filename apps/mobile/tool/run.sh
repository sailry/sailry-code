#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../../.."
adb=adb
if [[ -x "${ANDROID_HOME:-}/platform-tools/adb" ]]; then
  adb=$ANDROID_HOME/platform-tools/adb
fi

devices=()
platforms=()
add_device() {
  [[ -n "$2" ]] || return 0
  platforms+=("$1")
  devices+=("$2")
  if [[ "$list" == 1 ]]; then printf '%s  %s  %s\n' "$1" "$2" "$3"; fi
}
list=0
if [[ "${1:-}" == --list ]]; then list=1; fi
if command -v "$adb" >/dev/null; then
  while read -r serial state info; do
    if [[ "$state" == device ]]; then add_device android "$serial" "$info"; fi
  done < <("$adb" devices -l)
fi
if command -v xcrun >/dev/null; then
  while IFS=$'\t' read -r uuid name; do
    add_device ios-simulator "$uuid" "$name"
  done < <(xcrun simctl list devices booted --json | jq -r '.devices[][] | select(.isAvailable) | [.udid,.name] | @tsv')
fi
if (( ${#devices[@]} == 0 )); then
  echo 'Connect an Android phone or boot an iOS simulator.' >&2
  exit 1
fi
if [[ "$list" == 1 ]]; then exit 0; fi
for i in "${!devices[@]}"; do
  device=${devices[i]}
  if [[ "${1:-}" != "$device" && ( -n "${1:-}" || ${#devices[@]} -ne 1 ) ]]; then continue; fi
  bash apps/mobile/tool/build.sh "${platforms[i]}"
  if [[ "${platforms[i]}" == android ]]; then
    "$adb" -s "$device" install -r apps/mobile/build/Sailry-android-arm64.apk
    "$adb" -s "$device" shell am start -W -n dev.sailry.code.preview/dev.mygo.MyGoActivity
  else
    xcrun simctl install "$device" 'apps/mobile/build/ios-simulator/Sailry Code.app'
    xcrun simctl launch --terminate-running-process "$device" dev.sailry.code.preview
  fi
  exit 0
done
echo 'Choose a device ID from just mobile-devices.' >&2
exit 1
