#!/usr/bin/env bash
# go run -exec may pass a cached binary. Keep all staged files private to
# this launch and leave the Go build cache untouched.
set -euo pipefail

native=${SAILRY_DEV_NATIVE:?}
harness=${SAILRY_HARNESS_DIR:?}
executable=$1
case "$(uname -s)" in
  Darwin) capture=libsailry-capture.dylib ;;
  Linux) capture=libsailry-capture.so ;;
  MINGW* | MSYS*) capture=sailry-capture.dll; executable=$(cygpath -u "$1") ;;
esac
directory=$(mktemp -d "${TMPDIR:-/tmp}/sailry-code-run.XXXXXXXX")
trap 'rm -rf "$directory"' EXIT

# Only microphone capture is bundled with an ordinary development run.
# A missing compiler or an offline first launch must not block the rest of Code.
if ! test -f "$native/$capture"; then
  sh "$harness/native/capture/build.sh" || echo 'Could not prepare microphone capture' >&2
fi
if test -f "$native/$capture"; then
  cp "$native/$capture" "$directory/$capture"
fi
desktop=$directory/$(basename "$executable")
ln "$executable" "$desktop" 2>/dev/null || cp "$executable" "$desktop"
shift
"$desktop" "$@"
