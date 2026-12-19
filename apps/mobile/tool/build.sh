#!/usr/bin/env bash
set -euo pipefail
umask 077

case "${1:-}/${2:-}/$#" in
  android//1 | android/--distribution/2 | ios-simulator//1 | ios/--distribution/2) ;;
  *) echo 'Usage: build.sh android [--distribution] | ios-simulator | ios --distribution' >&2; exit 2 ;;
esac
platform=$1
distribution=${2:-}
if [[ -n "$distribution" ]]; then
  if [[ "$platform" == android ]]; then
    : "${ANDROID_KEYSTORE_PATH:?}" "${ANDROID_KEY_ALIAS:?}" "${ANDROID_STORE_PASSWORD:?}" "${ANDROID_KEY_PASSWORD:?}"
    [[ "$ANDROID_KEYSTORE_PATH" = /* && -s "$ANDROID_KEYSTORE_PATH" ]] ||
      { echo 'Expected an absolute path to a distribution keystore' >&2; exit 1; }
  else
    : "${APPLE_TEAM_ID:?}" "${IOS_PROFILE_UUID:?}"
    [[ "$APPLE_TEAM_ID" =~ ^[A-Z0-9]{10}$ && "$IOS_PROFILE_UUID" =~ ^[A-Fa-f0-9-]{36}$ ]] ||
      { echo 'Invalid Apple team or profile identifier' >&2; exit 1; }
  fi
fi

source "$(dirname "$0")/prepare.sh"
source "$root/apps/mobile/tool/workspace.sh" "$platform"
# The packager embeds the native hosts. Build it after applying their patches.
go build -o "$stage/mygo-cli" github.com/egoist/mygo/cmd/mygo
out=$mobile/build
metadata=$(bash .github/scripts/mobile-version.sh)
version=${metadata%%$'\t'*}
mkdir -p "$out"
cp "$mobile"/{main.go,icon.png} "$stage/"
export MYGO_LDFLAGS=
unset MYGO_ANDROID_KEYSTORE_PASSWORD MYGO_ANDROID_KEY_PASSWORD
if [[ -z "$distribution" ]]; then
  # Existing Android previews used MyGo's automatic versionCode 500.
  # Keep their installer sequence independent from the signed release.
  jq -e '.identifier = "dev.sailry.code.preview" | .android.identifier = .identifier |
    .android.versionCode += 500 | select(.android.versionCode <= 2100000000) |
    del(.android.keystore, .android.keyAlias, .ios.provisioningProfile, .ios.team)' "$mobile/mygo.json" > "$stage/mygo.json"
else
  export MYGO_LDFLAGS='-X github.com/sailry/sailry-code/internal/mobile/identity.channel=distribution'
  if [[ "$platform" = android ]]; then
    jq '.android.permissions += ["REQUEST_INSTALL_PACKAGES"] |
      .android.keystore = env.ANDROID_KEYSTORE_PATH | .android.keyAlias = env.ANDROID_KEY_ALIAS' "$mobile/mygo.json" > "$stage/mygo.json"
    export MYGO_ANDROID_KEYSTORE_PASSWORD="$ANDROID_STORE_PASSWORD"
    export MYGO_ANDROID_KEY_PASSWORD="$ANDROID_KEY_PASSWORD"
    unset ANDROID_STORE_PASSWORD ANDROID_KEY_PASSWORD
  else
    jq '.ios.team = env.APPLE_TEAM_ID | .ios.provisioningProfile = env.IOS_PROFILE_UUID |
      .version |= split("-")[0]' "$mobile/mygo.json" > "$stage/mygo.json"
    version=${version%%-*}
  fi
fi

if [[ "$platform" != android ]]; then
  # iOS reads permission prompts from the bundle before the Go UI starts.
  # Extract only those keys from the same catalogs used by both clients.
  for catalog in "$root"/internal/mobile/i18n/locales/*.json; do
    tag=$(basename "$catalog" .json)
    if [[ "$tag" = zh-CN ]]; then tag=zh-Hans; fi
    dir="$stage/resources/$tag.lproj"
    mkdir -p "$dir"
    jq -e 'with_entries(select(.key | test("^NS[A-Za-z]+UsageDescription$"))) |
      select(length > 0)' "$catalog" > "$stage/prompts-$tag.json"
    plutil -convert binary1 -o "$dir/InfoPlist.strings" "$stage/prompts-$tag.json"
  done
  jq -e '.ios.infoPlist += input' "$stage/mygo.json" "$stage/prompts-en.json" > "$stage/ios.json"
  mv "$stage/ios.json" "$stage/mygo.json"
fi

cd "$stage"
case "$platform" in
  android)
    "$stage/mygo-cli" build -platform android/arm64 -o "$stage/out"
    mv "$stage/out/android/sailry-code-mobile-$version.apk" "$out/Sailry-android-arm64.apk" ;;
  ios-simulator)
    "$stage/mygo-cli" build -platform ios/simulator -o "$out" ;;
  ios)
    "$stage/mygo-cli" build -platform ios -o "$stage/out"
    mv "$stage/out/ios-arm64/sailry-code-mobile-$version.ipa" "$out/Sailry-ios.ipa" ;;
esac
