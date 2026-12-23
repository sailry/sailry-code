# Sailry Mobile

The phone runs a Go application drawn with MyGo. Projects, conversations,
model calls and PTYs run on the paired computer. The client uses the Harness
`sdk/mobile` controller and the same observation and request IDs as the host.

## Connect

1. On the computer, open Sailry and go to Settings → Devices. Create
   a pairing invitation for a remote device.
2. On the phone, scan the QR code or enter the six digits under Pairing code.
   The code submits automatically. Allow camera access to scan.
3. Use Me → My devices to switch computers or remove a pairing. Use
   Me → Connect device to add another computer.

Enter `888888` under Pairing code for a local demo. No computer or model is
required. Demo conversations, example files and terminal output stay local.
Choose Me → Return to previous device if you started from a connected computer,
or Me → Disconnect to return to the pairing screen.

## Use the client

Swipe right to go back one level. Horizontal scroll areas keep their own gestures.

- Messages shows recent conversations, unread messages, groups and pending
  requests. Open a conversation to send a message, inspect tool calls,
  review a request or stop the active turn. A message sent during a turn
  joins the queue. Scroll up to load earlier messages automatically. If loading
  fails, pull down at the top to retry. Use chat settings to change the long
  task preference or search for a model.
- Open a shared file or a link in a reply to read Markdown, inspect an
  image or preview a self-contained HTML page. The Artifacts page in chat settings
  lists the session's published documents and files in loaded messages.
  Saving uses the original file. A changed publication must be reopened
  from a valid revision. HTML runs in an isolated frame without a host
  bridge. Pages that need external scripts, styles or data may be incomplete.
- Tap a task section to open the full formatted report. Back returns to
  the previous reader or conversation and preserves the current draft.
- Assistants manages assistants and groups. Projects opens project chats,
  files, Git, terminal sessions, ports and tasks. From a project chat, the
  tools in chat settings follow the chat's worktree.
- Me includes system, light and dark appearances, model channels, usage,
  device settings, session notifications and version information.
  Opening Version and updates on Android distribution builds checks GitHub
  for a newer build. Choose a direct or mirrored download and keep the page
  open while it downloads. Leaving the page cancels an unfinished transfer.
  The app verifies the official SHA-256, package, build and signing identity
  before opening Android's installer. Android may require permission to
  install from this source. Return and tap Install update after granting it.
  Previews cannot install distribution updates. iOS checks are manual.
  Local notifications cover completion, failure, approval requests and
  questions. They require a running, connected client. Android asks for
  notification permission on the first live connection and keeps a messaging
  foreground service active by default. Me retains explicit choices for both
  switches. The ongoing service notification stops on disconnect or task
  removal. Power policies can still interrupt networking. On iOS, enable
  Session notifications in Me. A suspended app cannot receive live events
  through the connection.

Drafts survive navigation and reconnection in the same process. When a
request may already have reached the computer, check its status before
sending again. Closing the app may discard unsent drafts.

## Build locally

Run commands from the Code repository root. Use Go 1.27.3, Bash, jq and
just. The build scripts compile the MyGo CLI from the pinned module.

The scripts patch a private copy of the MyGo version pinned in `go.mod`,
leaving local checkouts and the module cache unchanged. MyGo v1.0.0-beta.15
handles styled Markdown link taps and scrolling over selectable text itself.
The mobile patches route image taps through the app's link checks, let a
message handle a long press, and keep selection handles available in read-only
fields without opening the keyboard.
On Android the spring starts on the frame a fling reaches the list boundary.

Both platforms keep horizontal drags inside scrollable strips, turn off
capitalization and autocorrect for terminal input, and use native PDF
preview with a share fallback. MyGo handles keyboard insets on each surface
frame. A layout test checks the bottom bar when the keyboard opens and
closes without resizing the surface or remounting the view.

Run `just mobile-test` to retest the staged framework and the mobile app
when updating MyGo. `bash apps/mobile/tool/test.sh --touch` runs the focused
gesture and keyboard checks. The staging script rejects a workspace `use`
or `replace` for MyGo rather than silently skipping patches.

Use the Harness revision pinned in `go.mod`. It includes `sdk/mobile` and
the thumbnail transfer fix. To develop both repositories together, include
both checkouts in a gitignored `go.work` and map that exact version to the
local Harness directory. See [local workspace setup](../../CONTRIBUTING.md#option-b-co-development-with-a-local-sailry-harness-checkout).

| Command | Result |
| --- | --- |
| `just mobile-test` | Vet and test the UI, protocol adapters and product boundaries |
| `just mobile-devices` | List connected Android devices and booted iOS simulators |
| `just mobile DEVICE_ID` | Build, install and launch the preview on the specified device |
| `just mobile-apk` | Build `apps/mobile/build/Sailry-android-arm64.apk` |
| `just mobile-ios` | Build `apps/mobile/build/ios-simulator/Sailry.app` |

Android targets ARM64 devices running Android 8 or newer. Set `JAVA_HOME`
to JDK 21 and `ANDROID_HOME` to the Android SDK. Install platform-tools,
platform 36, build-tools 36.0.0 and NDK 28.2.13676358.
For iOS, use macOS with Xcode, its command line tools and an installed
simulator runtime. The minimum iOS deployment target is 17.

To run the loopback integration test, prepare the host's Turso library with
`just native` or set `SAILRY_TURSO_LIB` to a compatible existing library.
Run `bash dev.sh test -tags=integration -count=1 ./internal/mobile/integration`.
The test uses temporary identities, a local pairing service and scripted
model replies. It checks the real host connection, messages, attachments
and paged history after reconnecting.

## Localization and UI tests

Mobile uses MyGo's i18n catalog in `internal/mobile/i18n/locales`. Add the
English message to `en.json` and its Simplified Chinese translation to
`zh-CN.json` under the same key. Use `i18n.T` for labels, `i18n.With` for a
named argument and `i18n.Count` for ICU plural messages. Keep translations
out of Go files. User messages, names, file contents and terminal output
retain their original text.

The host supplies stable tool names and request IDs. For approval titles,
descriptions, notices and plugin modes, resolve the host's `locales` at
render time. Fall back to its default `label`, then the tool or mode ID when
no display name is available. Keep the identifiers unchanged in commands.
Activity counts and notification text use the app catalog.

Both platforms use this one set of catalogs. Put iOS permission prompts in
the same files under their native `NS…UsageDescription` keys. The build
extracts those keys into localized InfoPlist.strings files and uses English
as the Info.plist fallback. Android supplies its own system permission UI.

Write UI tests in English. Run `just mobile-test` to check the catalogs,
message arguments and call sites. For layout benchmarks, run
`bash dev.sh test -run '^$' -bench 'MobilePickers|DirectorySearch|MobileDirectories' -benchmem ./internal/mobile`.
These measure mounted views on the development machine.

## Packaging and upgrades

Previews use `dev.sailry.code.preview` and have their own device profiles.
The Android preview adds 500 to the release build number to allow upgrades
from earlier previews. Use the same debug signing key for in-place upgrades.
The iOS simulator bundle runs only in Simulator.

Distribution builds retain the production application IDs and controller
data directory. The operating system also requires the existing signing
identity for an in-place upgrade. Earlier local UI preferences and unsent
drafts are not migrated. Keep the release version and both platform build
numbers in `mygo.json` aligned with Code and `internal/mobile/identity`.

The [mobile workflow](../../.github/workflows/mobile.yml) invokes
`bash apps/mobile/tool/build.sh android --distribution` with
`ANDROID_KEYSTORE_PATH`, `ANDROID_KEY_ALIAS`, `ANDROID_STORE_PASSWORD`
and `ANDROID_KEY_PASSWORD`. For iOS, install the distribution identity and
provisioning profile and run `bash apps/mobile/tool/build.sh ios --distribution`
with `APPLE_TEAM_ID` and `IOS_PROFILE_UUID`. Keep credentials outside the
source tree.

## Code map

The launcher is in `apps/mobile/main.go`. Under `internal/mobile`, `wire`
adapts the controller and `inbox` owns conversation models and commands.
The `document` package owns link resolution, file revisions, read-only
previews and export. Shared controls and layouts live in `form` and
`viewport`. The `attention`, `contacts`, `resources`, `settings` and
`updates` packages own their respective screens. The `term` package mirrors the remote PTY,
parses VT sequences in Go with CVT and paints the grid using MyGo.
