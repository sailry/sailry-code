#!/usr/bin/env bash
# Keep the module cache and the developer's workspace untouched. Use the
# same Metal implementation for desktop development and macOS packaging.
set -euo pipefail
module=github.com/egoist/mygo
version=$(go list -m -f '{{if not .Replace}}{{.Version}}{{end}}' "$module")
if [[ "$version" != v1.0.0-beta.15 ]]; then
  # Respect explicit local overrides and future upstream implementations.
  exec "$@"
fi

patch=$PWD/cmd/sailry-code-desktop/macos/mygo-metal.patch
key=$(shasum -a 256 < "$patch" | cut -d' ' -f1)
name=mygo-metal-$version-$key
mkdir -p .runtime
stage=$(mktemp -d "$PWD/.runtime/metal.XXXXXXXX")
work=
cleanup_metal_workspace() {
  if [[ -n "$work" ]]; then rm -f -- "$work" "$work.sum"; fi
  rm -rf -- "$stage"
}
trap cleanup_metal_workspace EXIT

# A stable directory keeps Go's build cache warm across desktop launches.
if [[ ! -d ".runtime/$name" ]]; then
  go mod download "$module"
  pinned=$(go list -m -f '{{.Dir}}' "$module")
  test -n "$pinned"
  cp -R "$pinned" "$stage/$name"
  chmod -R u+w "$stage/$name"
  GIT_CEILING_DIRECTORIES="$stage" git -C "$stage/$name" apply --no-index "$patch"
  mv -n "$stage/$name" .runtime/
fi
base=$(go env GOWORK)
if [[ -f "$base" ]]; then
  # Relative use and replace paths must still resolve against the same base.
  work=$(mktemp "$base.metal.XXXXXXXX")
  cp "$base" "$work"
else
  (cd "$stage" && go work init "$OLDPWD")
  work=$stage/go.work
fi
export GOWORK=$work
go work edit -replace="$module@$version=$PWD/.runtime/$name"
"$@"
