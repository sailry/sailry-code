#!/bin/sh
set -eu

mobile=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd -P)
cd "$mobile"
lock_backup=""
if [ -f pubspec_overrides.yaml ] && [ -f pubspec.lock ]; then
  lock_backup=$(mktemp "${TMPDIR:-/tmp}/sailry-mobile-pubspec-lock.XXXXXX")
  cp pubspec.lock "$lock_backup"
  trap 'if [ -n "$lock_backup" ] && [ -f "$lock_backup" ]; then cp "$lock_backup" "$mobile/pubspec.lock"; rm -f "$lock_backup"; fi' EXIT
fi
flutter pub get
dart run tool/prepare.dart
