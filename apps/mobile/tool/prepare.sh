#!/bin/sh
set -eu

mobile=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd -P)
cd "$mobile"
stamp=".dart_tool/sailry_prepare.stamp"
fresh=0
if [ -f "$stamp" ] && [ -e .dart_tool/harness ] && [ -f .dart_tool/package_config.json ]; then
  fresh=1
  for dep in pubspec.yaml pubspec.lock pubspec_overrides.yaml tool/prepare.dart; do
    if [ -f "$dep" ] && [ "$dep" -nt "$stamp" ]; then
      fresh=0
      break
    fi
  done
fi
if [ "$fresh" -eq 1 ]; then
  exit 0
fi
lock_backup=""
if [ -f pubspec_overrides.yaml ] && [ -f pubspec.lock ]; then
  lock_backup=$(mktemp "${TMPDIR:-/tmp}/sailry-mobile-pubspec-lock.XXXXXX")
  cp pubspec.lock "$lock_backup"
  trap 'if [ -n "$lock_backup" ] && [ -f "$lock_backup" ]; then cp "$lock_backup" "$mobile/pubspec.lock"; rm -f "$lock_backup"; fi' EXIT
fi
flutter pub get
dart run tool/prepare.dart
touch "$stamp"
