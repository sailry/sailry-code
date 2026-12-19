# Contributing to Sailry Code

Read [ARCHITECTURE.md](ARCHITECTURE.md) and [AGENTS.md](AGENTS.md) before making
changes. The Go module is `github.com/sailry/sailry-code`, built on the pinned
`github.com/sailry/sailry-harness` SDK.

## Where changes belong

Most core development happens upstream in **[Sailry Harness](https://github.com/sailry/sailry-harness)** (see Harness's `CONTRIBUTING.md` and `AGENTS.md`). Contribute there for:

- Core agent runtime, tool execution/sandboxing, approvals, model routing, and storage
- P2P Link v2 networking, relays, pairing, and Client state recovery
- Desktop Kit/shell, mobile controller (`sdk/mobile`), shared protocol, general modules, and plugin SDKs

Contribute here in **`sailry-code`** for:

- Code's native modules (`modules/code/*`: `tasks`, `files`, `git`, `worktrees`, `terminal`, `databases`, `ssh`, `welcome`)
- Product identity, `~/.sailry-code` / legacy migration (`internal/product`), and Code's Mobile views (`internal/mobile`)
- Desktop, Host, and Mobile packaging, signing, and end-user releases (`cmd/*`, `.github/`)

## Performance regression

Use `just perf` for the isolated desktop and storage scenarios. See the [performance guide](tools/perf/README.md) for larger workloads, soak runs, local baselines, failure profiles and measurement boundaries.

## Selecting modules

The Desktop and Host packages and `just desktop` use `cmd/code.tags` to omit
the decision model and knowledge index, including embedding and reranking.
Code keeps memory and microphone dictation without a continuous voice chat button.
When setting explicit Go tags, include the product tags. For example,
`go build -tags="$(cat cmd/code.tags),sailry_no_terminal,sailry_no_speech" ./cmd/sailry-code-desktop`
excludes the interactive terminal and speech. SSH file browsing and ordinary
agent shell commands remain available.

Code also accepts `sailry_no_databases`, `sailry_no_ssh`, `sailry_no_files`,
`sailry_no_git`, `sailry_no_worktrees`, `sailry_no_tasks`, `sailry_no_welcome`,
`sailry_no_projects` and `sailry_no_bot`. Worktrees need Git. The task board
and its demo fixture need both Projects and Bot. Database tunnels use the
SSH transport even when the SSH workspace is excluded. Use the Harness
`modules --omit all --tags` output for the shared preset and append the
Code-specific exclusions when checking a minimal build.

## Setup

### Prerequisites

- **Go 1.27.3**, **Git**, **Bash**, and **jq**.
- **Rust (`rustup` + system C linker)** for building the local FTS-enabled Turso
  shared library (toolchain version pinned in `<harness>/native/turso/rust-toolchain.toml`).
- The [mobile build tools](apps/mobile/README.md) for Android or iOS packaging.
- **Python 3** for closed workflow/bootstrap script unit tests (`just test-scripts`).
- **Linux runtime sandboxes** require system Bubblewrap (`--bind-fd` / `--ro-bind-fd`),
  `openat2` (Linux 5.6+), user namespaces, and `git`.

Code does **not** depend on `sailry-plugins` or `sailry-themes` checkouts; new
profiles start with zero preinstalled plugins or themes.

### Option A: Independent bootstrap (default)

`dev.sh` and `justfile` prepare the exact Harness SDK commit pinned by `go.mod`
into `.runtime/harness` (shallow detached checkout, no submodules) and write
`.runtime/go.work` (first setup needs network access):

```sh
just bootstrap
(cd .runtime/harness/native/turso && rustup toolchain install)
just native
```

Verify the staged Turso library (`file` and `otool -L` on macOS, or `ldd` on
Linux), then launch Code Desktop:

```sh
just desktop               # Default profile ~/.sailry-code (preserves ~/.sailry migration)
just desktop dev           # Isolated Code dev profile ~/.sailry-code-dev
just demo                  # Seeded Chinese Code workspace, equivalent to just desktop demo zh-CN
just desktop demo en       # Separate English demo workspace
just desktop native-smoke  # Isolated checkout profile .runtime/profiles/native-smoke
```

Run `just desktop native-smoke` twice and confirm the window and history open
without loader errors. `just desktop` serves Go profiles on
`http://127.0.0.1:6061/debug/pprof/` by default (override with
`SAILRY_PPROF=<loopback-addr>` or disable with `SAILRY_PPROF=`). Use
`just desktop <fixed-name>` for routine manual tests instead of touching `~/.sailry-code`.

### Option B: Co-development with a local Sailry Harness checkout

When developing changes across both `sailry-harness` and `sailry-code`, create a
root `go.work` (gitignored) referencing both local checkouts:

```sh
unset GOROOT
export GOTOOLCHAIN=go1.27.3 CGO_ENABLED=0
go work init . ../sailry-go
```

If the pinned Harness commit is only available locally, point that exact
version at the sibling checkout. This lets Go read the module graph without
fetching an unpublished version on a machine with an empty module cache.

```sh
module=github.com/sailry/sailry-harness
pin=$(go mod edit -json | jq -er --arg module "$module" '.Require[] | select(.Path == $module) | .Version')
go work edit -replace="$module@$pin=../sailry-go"
```

With a root `go.work`, `just build`, `just vet`, `just test`, `just native`, and
`just desktop` use the local Harness checkout. The last two commands stage or
reuse its Turso library. Keep `go.work` and `go.work.sum` local.

## Inspect event routes

Use a Harness checkout that includes `cmd/harness event`. Source inspection
follows the desktop entry's build graph. A startup snapshot records actual
registrations for one Node or kit. To capture a deterministic Node without
opening the desktop, use the assembly test below.

```sh
just event source --name work.delivery.queued
SAILRY_EVENT_DIR="$PWD/.runtime/events" just test -count=1 \
  -run '^TestCodeSystemPromptReachesModel$' ./internal/assembly/codehost
just event --name work.delivery.queued
just event --module tasks --json
```

For interactive development, run
`SAILRY_EVENT_DIR="$PWD/.runtime/events" just desktop dev`. The default
capture directory for `just event` is `.runtime/events`. Each launch adds a
separate file. Supply a file or directory as the last argument to inspect a
specific capture. Use `--kind event`, `request`, `command`, `topic`, `wake` or
`service` to narrow the results. Listener order, priority, isolation and
module dependencies come from registrations. A snapshot cannot confirm that
a particular event reached its destination. No message contents are saved.

## Layout

| Path | Responsibility |
| --- | --- |
| `cmd/sailry-code-desktop` | Desktop entry point, `mygo.json` metadata (`0.4.0`, `ai.sailry.desktop`), macOS/Windows packaging wrappers |
| `cmd/sailry-code-host` | Headless Host entry point and archive packaging wrapper |
| `cmd/update-feed` | Ed25519 update feed signer for macOS and Windows Desktop archives |
| `cmd/package-env.sh` | Shared packaging environment (`SAILRY_PRODUCT=code`, Desktop/Host entry paths, release repo) |
| `internal/product` | Product identity, release URLs, `~/.sailry-code` / `~/.sailry` defaults, update public key |
| `internal/assembly/codedesktop` | Combines Code's Desktop modules with `sdk/desktop/harness.Modules()` |
| `internal/assembly/codehost` | Combines `sdk/native/node.HarnessAssembly()` (empty `BundledDefaults`) with Code's 6 Node modules |
| `modules/code/{databases,files,git,ssh,tasks,terminal,worktrees}` | Code-owned Desktop, Node, and backend service packages |
| `apps/mobile`, `internal/mobile` | MyGo launcher, packaging, native phone UI and Go controller adapters |
| `internal/testsupport` | Shared Go test fixtures |
| `docs/` | Code user guides |
| `.github/` | CI, Release, Mobile workflows, composite actions, and Python/shell script test suites |

## Checks

All `just` and `dev.sh` commands enforce `unset GOROOT`, `GOTOOLCHAIN=go1.27.3`,
`CGO_ENABLED=0`, and `GOFLAGS=-mod=readonly` (read-only `go.mod`/`go.sum`).

### Standard Go and script checks

```sh
just build          # ./dev.sh build ./...
just vet            # ./dev.sh vet ./...
just test           # ./dev.sh test ./... (requires the staged Turso runtime)
just test-scripts   # python3 -B -m unittest discover -s .github/scripts -p 'test_*.py'
bash -n dev.sh
just --fmt --check
```

For storage tests, run `just native` and set `SAILRY_TURSO_LIB` to the library
path it prints before running `just test`.

### Desktop memory stress

With a local Harness checkout containing the stress tests and the staged Turso
library, run `just stress-memory` on macOS or Linux (arm64 or amd64). The suite
uses isolated test processes, temporary databases and synthetic conversations.
It touches 640 MiB of temporary pages by default and keeps about 200 MiB live.
`just stress-memory 2816` raises the combined load to about 3 GiB. Allow extra
headroom for the toolchain and native libraries.

The eight accelerated bursts advance the governor clock between sweeps. Each
burst starts with a baseline GC. Reported CPU time, elapsed time, stop-the-world
pause and additional forced collections cover the second sweep only. CPU time
sums work across cores. To also observe natural reclamation over two real
intervals, run `SAILRY_MEMORY_REALTIME=1 just stress-memory 2816` (adds 245 s).
The real-time test permits the runtime to return pages before the second sweep.

The suite also reopens 2,048 history records 16 times, switches and closes child
tabs in a fixed inventory, verifies that the window reuses scroll handles, and
opens a 3072 × 3072 image six times with HTML and Markdown previews. It checks
for reachable closed objects and applies regression budgets of 4 MiB for closed
histories and 2 MiB for the post-warmup tab heap. Set `SAILRY_CHILD_HEAP_DIR`
to an existing directory to compare the first and last post-close heap profiles
with `go tool pprof -base`. Go heap tests exclude the native window and GPU.
For a running desktop, compare OS footprint separately and use binary heap
profiles. Formatting large stack tables with `debug=1` can distort peak usage.

### Cross-OS vet, race detector, integration & parity

Matches `.github/workflows/ci.yml`:

```sh
# Cross-OS vet including integration-tagged test code:
unset GOROOT && export GOTOOLCHAIN=go1.27.3 CGO_ENABLED=0 GOWORK="$PWD/.runtime/go.work" GOFLAGS=-mod=readonly
for goos in linux windows darwin; do GOOS=$goos go vet -tags integration ./...; done

# Race detector on concurrency-heavy Code modules (requires cgo + SAILRY_TURSO_LIB):
CGO_ENABLED=1 go test -race -p 4 -parallel 4 \
  ./modules/code/tasks/service ./modules/code/tasks/node \
  ./modules/code/ssh/service ./modules/code/ssh/service/transport ./modules/code/ssh/node \
  ./modules/code/databases/service ./modules/code/databases/node \
  ./modules/code/git/service ./modules/code/git/node \
  ./modules/code/terminal/service ./modules/code/terminal/node \
  ./modules/code/worktrees/node ./internal/codecmd

# SSH and database integration tests (require PostgreSQL 17, MySQL 8.4, and SSH fixtures):
go run ./.github/scripts/integration \
  ./modules/code/ssh/service ./modules/code/databases/service

# Visual parity captures against legacy baseline fixtures:
bash internal/visualparity/run.sh
```

### Mobile checks

```sh
just mobile-test
just mobile-devices
just mobile <device-id>
```

Preview builds use an isolated identity. See the [mobile guide](apps/mobile/README.md)
for the loopback integration test and distribution configuration.

## Continuous integration

Code CI runs for pull requests, pushes to `main`, manual dispatches and Code
Release. The scope check skips documentation-only changes and verifies releases
promoted to `main` as described below.

- Go changes run script fixtures, formatting, three-OS vet with integration tags,
  three disjoint Linux test shards and race detection on 13 backend packages.
  Package discovery or planning failures stop the shard.
- Mobile changes and shared dependency updates run Go vet and the native mobile
  tests without signing credentials. Mobile-only changes also run the workflow
  fixtures and Go checks for architecture, style and version consistency.
- Packages run on regular main code pushes, packaging-sensitive pull requests,
  manual dispatches and releases. Each target stages its own checksummed native
  libraries in parallel with Go checks. Packaging waits for its own runtime,
  lint, all three vet jobs, Linux tests and race detection. macOS builds Desktop
  and Host on Intel and ARM64. Linux builds both Host architectures and
  cross-builds Windows x64.
- Windows and macOS run their platform suites on native runners. A release or a
  manual run with `integration: true` also tests Git, worktrees, SSH, PostgreSQL
  17 and MySQL 8.4. The integration runner selects tests added by the integration
  tag for each platform. Linux supplies zsh for login tests and macOS exercises
  owner Git pushes and credential helpers.
- `mobile.yml` runs once per Code Release or via manual dispatch. Manual builds
  can produce an Android ARM64 APK or iOS simulator app. Uploads require all seven
  signing secrets and the relevant platform settings. A release requires both
  signed packages and uploads the IPA to App Store Connect. Successful upload
  alone does not establish TestFlight availability.

## Release packages

Desktop, Host and mobile releases are tag-first. `Code Release` (`.github/workflows/release.yml`)
triggers on `v*` tags, stages verified assets in a draft and publishes that release.

1. Start with a clean worktree at the current remote `main`. Prepare the candidate
   commit there without pushing it to `main`: set `internal/product/identity.go`
   (`ID = "code"`, `Version`) and `cmd/sailry-code-desktop/mygo.json` (`.version`)
   to match `vX.Y.Z`. Set `apps/mobile/mygo.json` to version `X.Y.Z`. Increment
   `android.versionCode`, `ios.buildNumber` and `internal/mobile/identity.Build` together. Tag that commit and push **only** the tag:
   `git push --no-follow-tags origin refs/tags/vX.Y.Z`.
2. Wait for the tag-triggered `Code Release` run to succeed. It calls `ci.yml` with
   `distribution: true` once: checks, integration, Developer ID signing and
   notarization, both macOS DMGs/ZIPs, macOS/Linux Host tarballs, and Windows x64
   setup/portable ZIPs. `./cmd/update-feed` signs the Ed25519 `update-v1` manifests
   (`*.zip.update.json`) for all three Desktop targets using `SAILRY_UPDATE_SIGNING_KEY`.
   The workflow verifies `install-host.sh` (`task_repository=https://github.com/sailry/sailry-code`)
   and checksums, then uploads draft assets without replacing differing or published assets.
3. Fast-forward `main` to that exact tagged commit, e.g.
   `git push --no-follow-tags origin 'refs/tags/vX.Y.Z^{commit}:refs/heads/main'`.
   Do not squash, rebase, or add a merge commit after the run. If `main` has
   diverged, stop without forcing the push or moving the tag.

On `main`, `scope` compares the Desktop version at GitHub's `before` SHA and the
pushed tip. A version change requires the exact tag and a successful tag-push
`release.yml` run for the same repository and commit, including the pinned
`ci.yml` call. It must have finished before the main push. An unverifiable range,
tag, run or ordering fails the gate. A rerun or manual release cannot establish
an earlier tag-push result. A same-version revision with the same proof also
reuses the release. Other same-version changes follow the usual path checks.

## Updating Harness

When advancing the pinned `sailry-harness` revision:

1. Update `github.com/sailry/sailry-harness` in `go.mod` and `go.sum`. All platforms use that revision.
2. Move any obsolete `.runtime/harness` and `.runtime/go.work` aside before running
   `just bootstrap` (since `dev.sh` refuses to overwrite a mismatched checkout automatically).
3. Run `just test-scripts`, `just vet`, `just test`, and `just mobile-test`.

## Trace native turns and event delivery

Enable tracing for one run. Use a fresh directory so results from other
processes stay separate. The following offline test exercises a native turn.

```sh
export SAILRY_TRACE_DIR="$(mktemp -d)"
just test -count=1 -run '^TestCodeSystemPromptReachesModel$' ./internal/assembly/codehost
just trace --list
just trace --turn "$TURN_ID"
just test -count=1 -run '^TestLegacyPluginChannelOwnerMessageRoutesToBotAndReplies$' ./modules/code/tasks/node
just event history --name work.delivery.queued
unset SAILRY_TRACE_DIR
```

Set `TURN_ID` to an ID from the list. To inspect the desktop, launch
`just desktop dev` with the same environment variable. The readers default
to `.runtime/traces`. Recording is opt-in. Traces contain identifiers,
timings and failure flags. They omit messages, tool arguments and error
text. Remove local diagnostic files after the investigation.

## Test a reduced desktop

The default profile keeps microphone capture for configured transcription
providers. Desktop and Host omit ONNX Runtime, sherpa-onnx, llama.cpp,
GGML and model weights. With a matching Harness checkout, use
`SAILRY_OMIT=speech just desktop demo` to remove the microphone and
speech capability too. Use a separate demo profile for testing.

```sh
tags=$(go run github.com/sailry/sailry-harness/cmd/harness modules --omit speech --tags)
just build -tags "$tags" ./cmd/sailry-code-desktop ./cmd/sailry-code-host
go run github.com/sailry/sailry-harness/cmd/harness doctor --omit speech ./cmd/sailry-code-desktop
```

For a custom bundle use the same omission list when running Harness
`native/fetch` for staging and sealing. The release scripts retain the
default profile. To build a custom legacy configuration use
`sailry_with_onnx` or `sailry_with_decision` consistently on the application,
the Harness profile tool and both invocations of `native/fetch`.
