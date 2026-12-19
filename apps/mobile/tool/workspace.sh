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
# untouched. The 0.11 and 1.0 touch engines have different event handlers.
pinned=$(go list -m -f '{{if and .Version (not .Replace)}}{{.Version}} {{.Dir}}{{end}}' github.com/egoist/mygo)
if [[ -n "$pinned" ]]; then
  read -r mygo_version mygo_dir <<< "$pinned"
  case "$mygo_version" in
    v0.11.*) touch="$mobile/tool/mygo-v0.11" ;;
    v1.0.0-beta.14) touch="$mobile/tool/mygo" ;;
    *) echo "Review mobile patches for MyGo $mygo_version" >&2; exit 1 ;;
  esac
  cp -R "$mygo_dir" "$stage/mygo"
  chmod -R u+w "$stage/mygo"
  patches=(
    "$touch-markdown-touch.patch"
    "$touch-readonly-selection.patch"
    "$mobile/tool/mygo-mobile-insets.patch"
    "$mobile/tool/mygo-pdf-reader.patch"
  )
  if [[ "$mygo_version" == v1.* ]]; then
    patches+=("$touch-horizontal-pan.patch")
  fi
  if [[ "$1" == android ]]; then
    patches+=("$touch-android-fling.patch")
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
