# Architecture

**Sailry Code** (`github.com/sailry/sailry-code`) is a downstream open-source AI developer workstation built as a single-direction product assembly over [Sailry Harness](https://github.com/sailry/sailry-harness). Engineering rules live in [AGENTS.md](AGENTS.md) and build/release procedures in [CONTRIBUTING.md](CONTRIBUTING.md).

## System context

```text
cmd/sailry-code-desktop ─▶ codedesktop.Assembly() ─▶ Harness sdk/desktop + 7 Code desktop modules
                         └▶ codehost.Assembly()    ─▶ Harness sdk/native/node + 6 Code node modules

cmd/sailry-code-host    ─▶ codehost.Assembly()    ─▶ Headless Host runtime + Code node modules

apps/mobile (Flutter)   ─▶ codeAssembly           ─▶ Harness sailry_mobile + sailry_bridge (Dart FFI)
                                                   + Code git & files project resources
```

Sailry Code depends one-way on `github.com/sailry/sailry-harness` through its public `sdk/*` Go packages and Flutter packages (`sailry_mobile`, `sailry_bridge`):

- **`go.mod` and `apps/mobile/pubspec.yaml`** pin the exact same `sailry-harness` Git commit SHA (verified by `.github/actions/mobile/action.yml`).
- **Node execution, Link v2 P2P transport, Client projections, Shell/Kit, and general modules** (browser, computer use, files core, memory, OCR, web search, scheduled tasks, reminders, statistics, provider status) come from Harness via `sdk/native/node.HarnessAssembly()` and `sdk/desktop/harness.Modules()`.
- **Code adds compile-time native developer modules** under `modules/code/*`, product identity under `internal/product`, Mobile views under `apps/mobile`, and end-user Desktop/Host/Mobile releases.
- **Zero preinstalled plugins or themes**: `internal/assembly/codehost/defaults.go` returns an empty `[]node.DefaultPlugin{}`. Users install optional packages from [sailry-plugins](https://github.com/sailry/sailry-plugins) and themes from [sailry-themes](https://github.com/sailry/sailry-themes) at runtime.

## Repository layout and assemblies

| Component | Responsibility |
| --- | --- |
| `cmd/sailry-code-desktop` | Desktop binary (`mygo.json` v`0.3.1`, `ai.sailry.desktop`, macOS/Windows packaging scripts) |
| `cmd/sailry-code-host` | Headless `sailry-host` binary and Host archive packaging wrapper |
| `cmd/update-feed` | Ed25519 Desktop update catalog signer using `sdk/release.PublishDesktop` |
| `cmd/package-env.sh` | Packaging environment (`SAILRY_PRODUCT=code`, release repository, `ProductVersion` ldflags) |
| `internal/product` | Product identity (`ID="code"`, `~/.sailry-code`, `~/.sailry` legacy migration, embedded update public key) |
| `internal/assembly/codedesktop` | Combines Code's Desktop modules with `sdk/desktop/harness.Modules()` |
| `internal/assembly/codehost` | Combines `sdk/native/node.HarnessAssembly()` with Code's 6 Node modules |
| `modules/code/*` | Native Code Desktop, Node, and backend service implementations |
| `apps/mobile` | Flutter controller (`sailry_code_mobile`), `codeAssembly`, Code `git` & `files` project resources |
| `internal/testsupport`, `internal/visualparity` | Shared Go test fixtures and visual parity comparisons against legacy plugin baselines |

## Native developer modules (`modules/code/`)

Code modules register directly with Harness contracts in Go. Modules replacing a retired package declare the matching legacy contributions so historical transcripts and user layouts transition cleanly:

| Module | Replaces | Desktop (`codedesktop`) | Node (`codehost`) & Backend Service |
| --- | --- | --- | --- |
| `assistant` | — | The conversation sidebar opens Sailry, the board, the Inbox and individual Bot and squad conversations. Project rows open project settings. | Code stores board cards, project charters, reports, inbox entries and external sources. Harness owns the roster, conversation history, permissions and execution. |
| `databases` | `databases` | `page:databases` (default-pinned, `moejs` view, `database` link handler, `@` mention registration via `RegisterComposerReference`) | `databasesnode.Module()` (`DatabaseServiceProvider`), MySQL (`go-sql-driver/mysql`), PostgreSQL (`pgx/v5`), SQLite (`modernc.org/sqlite`), optional SSH tunnel, 5 tools (`database_catalog`, `database_query`, `database_execute`, `database_connections`, `database_save_connection`) |
| `files` | `files` / `files-workspace` | `native.FilesPage` (default-pinned), `native.Files` conversation panel (`Cmd+P`), file tree/search/tabs/trash/transfers, `file`/`directory` links | Uses Harness's `modules/files/node` via `HarnessAssembly()` for `find_files`, `search_files`, `read_file`, and other file tools |
| `git` | `git` | `page:git` (`Ctrl+Shift+G`, default-pinned, checkpoint history), project context menu, replaces `git` slot controls (`branch`, `manage`, `changes`) | `gitnode.Module()` (`WorkspaceServiceProvider{Git: true}`), native Git + `go-git/v5` engine, repo watch, `clone` preparer, hunk checkpoints, workspace commands, 2 read-only tools (`git_status`, `git_diff`) using the same Git service |
| `ssh` | `ssh` | `page:ssh` (default-pinned, `moejs` view, `@` mention registration via `RegisterComposerReference`), SFTP transfer worker, session tabs, `ssh` link handler | `sshnode.Module()` (`SSHServiceProvider`), `x/crypto/ssh` + `pkg/sftp` pool, remote command & file transfers, remote `sailry-host` install/update, 4 tools (`ssh_run`, `ssh_transfer`, `ssh_connections`, `ssh_save_connection`) |
| `terminal` | `commands` slots | Registered main-workspace terminal pane for project rows and header tabs, `native.Terminal` panel (`Ctrl+\``), project "new terminal" action, `settings.Terminal` page, replaces `commands` terminal slots (`terminal-cli`, `terminal-menu-new`, `terminal-menu-cli`) | `terminalnode.Module()` (`TerminalServiceProvider` via `node.NewTerminalService`) + embedded `python` skill (`$SAILRY_PYTHON`, Python 3.12.13) |
| `worktrees` | `worktrees` | Project/conversation worktree workflows (`worktree_create`, `worktree_manage`, `worktree_fork_from`, branch forks), replaces `worktrees` controls (`location`, `manage`, `create`, `fork`) | `worktreesnode.Module()` (`WorkspaceServiceProvider{Worktrees: true}`), managed `.sailry/worktrees/<id>` lifecycle & cleanup, 5 workspace commands, 4 tools (`list_worktrees`, `create_worktree`, `register_worktree`, `remove_worktree`) |

### Service boundaries and resource budgets

- **Assistant.** Sailry can dispatch to any authorized Bot or squad. Each Bot and squad also has one active personal conversation per owner and Node. Its first message captures a `sailry-code` association of kind `bot_desk` or `squad_desk`. The current Desktop requests the corresponding role or team directory when starting a contact. Its execution Node must understand directory starts. Earlier Desktop versions can send the original association to the current Code Node. Opening the contact again finds the same discussion. Deleting the contact retires that discussion to read-only history. Existing project executions keep their frozen recipients and links.
- The Code assistant Node module declares both association kinds through the native directory discussion provider. Its policy permits tasks only for that contact. Harness verifies the authenticated user's live roster entry and rechecks the Code policy when applying an approval. It binds assignments to the contact's current revision, filters task reads by owner and checks ownership before answering a question. An executing Bot receives its own visible memories. A squad answers as itself and assigns work by member descriptions. Its own model calls have no access to individual members' private memories. The contact inspector lists a Bot's five most recent entries only when it has some; a squad has no memory section. Entry links and View all open the selected Node's shared memory settings with that Bot selected. The inspector refreshes when the Node's memory revision changes. An ordinary mention cannot grant another recipient's authority. Sailry retains the management and external triage tools.
- An ordinary project's session menu opens an editable handoff in Sailry. The source project, conversation and recent visible exchange are captured. The composer preserves existing drafts and the user sends the request when ready.
- A dispatch in an Ask me first project displays the original one-time approval. Act directly follows the saved standing approval. Admitted results project a live board card on the originating conversation turn. Status changes, squad steps, pause and delivery refresh from Node data without another model call. The card opens the isolated execution session and offers the applicable task or review action. Historical cards retain navigation.
- The shared sidebar places Board and Inbox above pinned conversations and lists Bots, then Squads once one exists, above projects, with the built-in Sailry pinned first among Bots. The sidebar and contact inspector open Bot and squad editors over the current page. Saving or cancelling preserves the conversation and its draft. The template action opens the Teams settings chooser. A contact's inspector uses Sailry's parts: its current work, the owner's open items on its tasks, its projects, a squad's members and recent completions, then its memory; empty sections stay out and every section folds from its title. Contacts show their latest activity and outstanding work on the owning Node. Project rows carry health and open charter settings from their context menu. The Inbox lists entries beside the selected entry's detail, or one at a time when the main area is too narrow for both. Pending holds what needs the owner: decisions, blocks, reviews, live approvals and open external issues. Its count is the navigation badge. All adds updates that need nothing: reports, briefs, handled issues and task progress, with consecutive changes of one task collapsed into its latest state. Project and type menus filter both lists. Selecting a row shows its detail. Mark as handled and the E shortcut resolve the selected local item and advance the selection. The shortcut works from the list and the detail. The detail also offers decision options, acceptance, issue promotion and dismissal, and links to the task or conversation. The header opens daily report settings.
- The Node records a resumable Work migration. Previously created manager Bots become Harness Bots with stable identities, and project management moves to Sailry. Legacy Bot and group discussions retain their original associations and open as read-only history. Stored task owners, source sessions, execution links and previous speakers remain available. Ordinary project conversations use the Harness executor selection.
- Board work runs in its own project session. Tasks keep their delivery state, revisions and links to the discussion, independent executor and work receipt. Task details expose history, acceptance criteria and delivery for owner review. The Node scopes project operations to the requesting user, project references and the project's saved autonomy. External issue and error content is treated as source data. Cases requiring a decision and the daily report appear in the Inbox.
- Inbox decisions and task reviews keep service-owned keys and revision checks. A confirmed delivery links the review to the specific task revision. Replayed receipts and poll results reuse the existing records. Node Dispatch runs the daily report and project checks against persisted schedules and budgets. The daily report goes to the active Sailry conversation and the inbox.
- A project can bind up to eight external sources. GitHub and Sentry use scoped connector accounts, retain polling cursors and deduplicate external items. Promoted cards keep the original link. Feishu authenticates the application, group, sender and Bot mention. Installed plugins exchange requests and results through the project-bound `work.sources` capability.
- The Code Node commits write-back intents with the card change and retains receipts for recovery. The source settings control which delivery and acceptance events go back to the provider. [Work source setup and plugin contract](docs/work-sources.md).

- **Databases**: Enforces `64 KiB` max SQL, `10,000` max rows, `512 KiB` max serialized response, and `3,600,000 ms` max timeout. `database_query` forces read-only execution; `database_execute` goes through session permission checks and honors read-only profiles. SQLite paths inside the Node storage directory are rejected; credentials remain isolated on the owning Node. `modules/code/databases/desktop` registers its `@` mention entry via `sdk/desktop/native.Assembly.RegisterComposerReference` (`ComposerReferenceDatabases`).
- **Terminal**: Settings reject reserved environment variables (`SAILRY_*`, `DMUX_*`, `LD_*`, `DYLD_*`, `*_PRELOAD`, `TERM`, `PWD`, `BASH_ENV`, `ENV`, `ZDOTDIR`, `IFS`, `NODE_OPTIONS`, `PERL5OPT`, `PYTHONSTARTUP`).
- **Git & Worktrees**: Managed worktrees isolate parallel conversations/subagents; Git operations preserve worktree locks, revision checks, and sandbox constraints inherited from Harness.
- **SSH**: Enforces host-key verification and `HostPath` Node ownership across remote commands, SFTP transfers, and `sailry-host` deployment. `modules/code/ssh/desktop` registers its `@` mention entry via `sdk/desktop/native.Assembly.RegisterComposerReference` (`ComposerReferenceSSH`).

## Product identity, profiles, and legacy migration

- **Identity (`internal/product/identity.go`)**: Sets `ID = "code"`, `Name = "Sailry Code"`, `Version = "0.3.1"`, and preserves installed package compatibility (`ai.sailry.desktop`, `sailry-desktop`, and `product.CodeHost()` keeping `sailry-host` / `~/.sailry-host` service layout while switching release feeds to `sailry/sailry-code`).
- **Profiles**: Default Desktop and foreground Host profile is `~/.sailry-code`; `just desktop dev` uses `~/.sailry-code-dev`; `just desktop <name>` uses `.runtime/profiles/<name>`.
- **Crash-safe legacy adoption**: With `LegacyProfile = "~/.sailry"`, starting Desktop without `--data-dir` when `~/.sailry-code` is absent and `~/.sailry` is stopped runs Harness's journaled migration (`~/..sailry-code.legacy-profile/`), relocating stored profile paths, keeping database backups, and repairing linked Git worktree metadata.


## Mobile architecture (`apps/mobile`)

- Package `sailry_code_mobile` (`0.3.1+33`) shares Harness's Go C ABI bridge (`sailry_bridge`) prepared by `apps/mobile/tool/prepare.sh` and `tool/build_native.sh`.
- `lib/assembly/code.dart` mounts Harness's core pages (`chat`, `hosts`, `projects`, `settings`) alongside ordered project resources (`gitResource`, `filesResource`, `terminalResource`, `portsResource`), `DraftWorkspace` (worktree/branch selection), and `ModePicker` (`code`, `plan`, `flagship`).
- Uses its own release feed (`sailry/sailry-code`, `mobile-v<SemVer>+<build>`) independent of Desktop and Host releases.

## Packaging, signing, and updates

- `cmd/sailry-code-desktop/{macos,windows}/package.sh` and `cmd/sailry-code-host/package.sh` source `cmd/package-env.sh` and delegate directly to `$SAILRY_HARNESS_DIR` packaging and Host archive scripts.
- `.github/workflows/release.yml` validates tag parity (`v<Version>` == `product.Version` == `mygo.json`), produces macOS ARM64/Intel DMGs & unsigned ZIPs, Windows x64 NSIS installer & portable ZIP, and macOS/Linux Host tarballs, then runs `./cmd/update-feed` to generate Ed25519-signed `*.zip.update.json` catalogs for all three Desktop targets (`aarch64-apple-darwin`, `x86_64-apple-darwin`, `x86_64-pc-windows-msvc`).
