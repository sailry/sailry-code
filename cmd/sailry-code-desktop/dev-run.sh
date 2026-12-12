#!/usr/bin/env bash
# go run -exec may pass a cached binary. Keep all staged files private to
# this launch and leave the Go build cache untouched.
set -euo pipefail

native=${SAILRY_DEV_NATIVE:?}
harness=${SAILRY_HARNESS_DIR:?}
lock=$harness/native/onnxruntime.lock.json
executable=$1
case "${native##*-}" in
  arm64) arch=aarch64 ;;
  amd64) arch=x86_64 ;;
esac
case "$(uname -s)" in
  Darwin) target=$arch-apple-darwin; capture=libsailry-capture.dylib ;;
  Linux) target=$arch-unknown-linux-gnu; capture=libsailry-capture.so ;;
  MINGW* | MSYS*) target=$arch-pc-windows-msvc; capture=sailry-capture.dll; executable=$(cygpath -u "$1") ;;
esac
directory=$(mktemp -d "${TMPDIR:-/tmp}/sailry-code-run.XXXXXXXX")
trap 'rm -rf "$directory"' EXIT

# Windows jq emits CRLF even when called from Git Bash.
read_lock() {
  jq -er --arg target "$target" "$1" "$lock" | tr -d '\r'
}
files=()
while read -r lib; do
  files+=("$lib")
done < <(read_lock '.targets[$target].files[].name')

# A clean development checkout needs only the speech archive. Reuse the
# Harness download cache without fetching unrelated desktop runtimes.
stage_onnx() {
  local archive url cache digest name member
  archive=$(read_lock '.targets[$target].archive') || return 1
  cache=$harness/.runtime/native/dl/$archive
  if ! test -f "$cache"; then
    url=$(read_lock '.source + .targets[$target].archive') || return 1
    curl -fsSL --proto '=https' --connect-timeout 10 --max-time 90 -o "$directory/$archive" "$url" || return 1
    cache=$directory/$archive
  fi
  if command -v sha256sum >/dev/null; then
    digest=$(sha256sum < "$cache") || return 1
  else
    digest=$(shasum -a 256 < "$cache") || return 1
  fi
  test "${digest%% *}" = "$(read_lock '.targets[$target].sha256')" || return 1
  while read -r name member; do
    tar -xOjf "$cache" "$member" > "$directory/$name" || return 1
    mv "$directory/$name" "$native/$name" || return 1
  done < <(read_lock '.targets[$target].files[] | [.name,.member] | @tsv')
}

# A missing compiler or an offline first launch must not block the rest of Code.
mkdir -p "$native"
for lib in "${files[@]}"; do
  if ! test -f "$native/$lib"; then
    stage_onnx || echo 'Could not prepare the speech runtime' >&2
    break
  fi
done
if ! test -f "$native/$capture"; then
  sh "$harness/native/capture/build.sh" || echo 'Could not prepare microphone capture' >&2
fi

for lib in "${files[@]}" "$capture"; do
  if test -f "$native/$lib"; then
    cp "$native/$lib" "$directory/$lib"
  fi
done
desktop=$directory/$(basename "$executable")
ln "$executable" "$desktop" 2>/dev/null || cp "$executable" "$desktop"
shift
"$desktop" "$@"
