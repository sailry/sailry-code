#!/usr/bin/env bash
# Source after prepare.sh. Package and test the same pinned touch behavior.
set -euo pipefail
mobile=$root/apps/mobile
# Isolate Gradle intermediates, configuration and signing paths for each build.
# Only the finished package leaves this directory. Never rewrite mygo.json.
stage=$(mktemp -d "$root/.runtime/mygo-mobile.XXXXXXXX")
mobile_work=
cleanup_mobile_build() {
  if [[ -n "$mobile_work" ]]; then rm -f -- "$mobile_work" "$mobile_work.sum"; fi
  rm -rf -- "$stage"
}
trap cleanup_mobile_build EXIT

# Work in a private copy. Local MyGo checkouts and the module cache stay
# untouched. Re-test both gestures when upgrading the pinned version.
pinned=$(go list -m -f '{{if and .Version (not .Replace)}}{{.Dir}}{{end}}' github.com/egoist/mygo)
if [[ -n "$pinned" ]]; then
  cp -R "$pinned" "$stage/mygo"
  chmod -R u+w "$stage/mygo"
  patches=("$mobile/tool/mygo-markdown-touch.patch" "$mobile/tool/mygo-readonly-selection.patch" "$mobile/tool/mygo-mobile-insets.patch" "$mobile/tool/mygo-pdf-reader.patch")
  if [[ "$1" == android ]]; then
    patches+=("$mobile/tool/mygo-android-fling.patch")
  fi
  git apply --unidiff-zero --directory="${stage#"$root"/}/mygo" "${patches[@]}"
  if [[ -f "$GOWORK" ]]; then
    # Keep the base directory of relative use and replace directives.
    mobile_work=$(mktemp "$GOWORK.mobile.XXXXXXXX")
    cp "$GOWORK" "$mobile_work"
    export GOWORK="$mobile_work"
  else
    (cd "$stage" && go work init "$root")
    export GOWORK="$stage/go.work"
  fi
  go work edit -use="$stage/mygo"
fi
