# Architecture

**Sailry Code** (`github.com/sailry/sailry-code`) is a downstream open-source AI developer workstation built as a single-direction product assembly over [Sailry Harness](https://github.com/sailry/sailry-harness). Engineering rules live in [AGENTS.md](AGENTS.md) and build/release procedures in [CONTRIBUTING.md](CONTRIBUTING.md).

## System context

```text
cmd/sailry-code-desktop ─▶ codedesktop.Assembly() ─▶ Harness sdk/desktop + 6 Code desktop modules
                         └▶ codehost.Assembly()    ─▶ Harness sdk/native/node + 5 Code node modules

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
| `internal/assembly/codehost` | Combines `sdk/native/node.HarnessAssembly()` with Code's 5 Node modules |
| `modules/code/*` | Native Code Desktop, Node, and backend service implementations |
| `apps/mobile` | Flutter controller (`sailry_code_mobile`), `codeAssembly`, Code `git` & `files` project resources |
| `internal/testsupport`, `internal/visualparity` | Shared Go test fixtures and visual parity comparisons against legacy plugin baselines |

## Native developer modules (`modules/code/`)

Code modules register directly with Harness contracts in Go. Modules replacing a retired package declare the matching legacy contributions so historical transcripts and user layouts transition cleanly:

| Module | Replaces | Desktop (`codedesktop`) | Node (`codehost`) & Backend Service |
| --- | --- | --- | --- |
| `assistant` | — | `page:code-assistant`; one Shell workspace with recipient navigation, a work board with modal task details, an embedded native conversation, and a recipient activity column | Local Code profile work items; conversation associations, history, team/role configuration, and execution remain on the Harness Node |
| `databases` | `databases` | `page:databases` (default-pinned, `moejs` view, `database` link handler) | `databasesnode.Module()` (`DatabaseServiceProvider`), MySQL (`go-sql-driver/mysql`), PostgreSQL (`pgx/v5`), SQLite (`modernc.org/sqlite`), optional SSH tunnel, 5 tools (`database_catalog`, `database_query`, `database_execute`, `database_connections`, `database_save_connection`) |
| `files` | `files` / `files-workspace` | `native.FilesPage` (default-pinned), `native.Files` conversation panel (`Cmd+P`), file tree/search/tabs/trash/transfers, `file`/`directory` links | Uses Harness's `modules/files/node` via `HarnessAssembly()` for `find_files`, `search_files`, `read_file`, and other file tools |
| `git` | `git` | `page:git` (`Ctrl+Shift+G`, default-pinned, checkpoint history), project context menu, replaces `git` slot controls (`branch`, `manage`, `changes`) | `gitnode.Module()` (`WorkspaceServiceProvider{Git: true}`), native Git + `go-git/v5` engine, repo watch, `clone` preparer, hunk checkpoints, workspace commands, 2 read-only tools (`git_status`, `git_diff`) using the same Git service |
| `ssh` | `ssh` | `page:ssh` (default-pinned, `moejs` view), SFTP transfer worker, session tabs, `ssh` link handler | `sshnode.Module()` (`SSHServiceProvider`), `x/crypto/ssh` + `pkg/sftp` pool, remote command & file transfers, remote `sailry-host` install/update, 4 tools (`ssh_run`, `ssh_transfer`, `ssh_connections`, `ssh_save_connection`) |
| `terminal` | `commands` slots | Registered main-workspace terminal pane for project rows and header tabs, `native.Terminal` panel (`Ctrl+\``), project "new terminal" action, `settings.Terminal` page, replaces `commands` terminal slots (`terminal-cli`, `terminal-menu-new`, `terminal-menu-cli`) | `terminalnode.Module()` (`TerminalServiceProvider` via `node.NewTerminalService`) + embedded `python` skill (`$SAILRY_PYTHON`, Python 3.12.13) |
| `worktrees` | `worktrees` | Project/conversation worktree workflows (`worktree_create`, `worktree_manage`, `worktree_fork_from`, branch forks), replaces `worktrees` controls (`location`, `manage`, `create`, `fork`) | `worktreesnode.Module()` (`WorkspaceServiceProvider{Worktrees: true}`), managed `.sailry/worktrees/<id>` lifecycle & cleanup, 5 workspace commands, 4 tools (`list_worktrees`, `create_worktree`, `register_worktree`, `remove_worktree`) |

### Service boundaries and resource budgets

- **Assistant**: Bot is the first default feature after Sessions; a saved rail order still takes precedence. Sailry Group Chat and named group chats start project-independent discussions on the local Node. A named group has its own stable identity and can include multiple teams and individual roles; creating it only saves its definition. Its immutable group-chat association allows the native composer to address a role or a team for a single turn without changing the conversation's default team. Ordinary project chats can address roles from their own roster, not whole teams. Plain text does not address anyone. New Bot, team, and role chats in the Assistant workspace have no project. An optional `@` project reference applies only to the message that includes it and does not set the session's project. The board stays in the main pane when a group, team or role opens its conversation in the Shell details column. The recipient header offers new conversation and history; a separate activity popover lists nonempty groups. The navigation keeps New task above Board and folds each recipient group independently. New task opens a separate Kit dialog over the board, with the current project filter as the initial project; dismissing it does not create a card. The board scrolls its four bounded-width lanes horizontally rather than stacking them when space is short. Existing Bot sessions keep their original identity. Project-bound Bot, role, and team sessions open by exact session ID as read-only history in the Assistant workspace, using the stored recipient association or a ready legacy binding in the original scope. They are not defaults for a recipient; no stored association, project, or binding is migrated. Ordinary project pages retain their own conversation scope. Empty recipient chats omit the standard project's development prompt cards. Selecting a recipient does not create a session or send a turn. The Node stores the recipient association when the user sends the first message. A team captures its Node team configuration; a role selection scopes the lead agent to a single-role delegation roster. The board does not turn internal agent delegation, project mentions or discussions into new work items. Existing cards that refer to delegated children remain linked by their saved IDs. Manual tasks may start without a project, owner or conversation. A task's number is stable across assignment, execution, explicit delivery and human review. Node work is reconciled by stable work ID and verified execution session; legacy assignments retain their original source and child session. A matching title, project or participant never establishes dispatch. Selecting a card opens a task dialog over the board without opening the Shell details column or selecting a project chat. The dialog fits its contents up to a height limit and separates the current question or delivery, brief and history from project, people and conversation links. Edits replace the displayed fields in place; each linked conversation opens from its entire row. Opening a linked session replaces the task text in the left column with a Back action, its title and the native conversation; the properties column remains available on wide windows. The source is read-only; a verified execution has its own composer and approvals. Back returns to the task, while closing the dialog returns to the board without stopping work. Task details distinguish the editable primary owner from the executor captured at dispatch. The source discussion is not the execution conversation. Changing the owner never relabels an earlier run, opening a conversation never starts one, and stopping the current execution turn does not change the task stage. Task events use the application's themed CrychicUI timeline; run start and finish times refer to one verified turn, not total time spent on the task. Entering In progress manually requires an owner. Starting AI work from Details is a separate action that specifies a project and a revision-bound team or role. The prepared request is persisted before dispatch so an uncertain start can be resolved without starting another session. The displayed update time comes from the linked activity or a persisted item change, not from viewing the board. Existing profile cards remain accessible. The default view shows every status and project on the current Node, with an optional project filter. To do, In progress, In review and Done describe the task's stage. Dropping a card into another lane moves it using its stored revision; clicking the card opens its details instead. A separate indicator reads the linked session's own execution status. Changing stage never starts or stops a run; a finished turn does not accept the work. In the recipient view the details column lists waiting and followed conversations from Client state. Project-bound role and team sessions retain their original project for replies and approvals outside the Assistant history view.
  In a Bot discussion, `create_project_todo` and `assign_task_owner` require an explicitly selected project and use the same local work-item store as the board. Node checks the caller, project access and revision-bound team or role; `list_project_tasks` returns the card ID and revision without exposing another project's board. Changing the primary owner does not change or start execution. `dispatch_project_task` still requires its own one-time approval. This does not approve later execution commands. The Bot composer has no mode or permission selector; its native document tools can read and revise documents in the current discussion, not files in a project.
- **Databases**: Enforces `64 KiB` max SQL, `10,000` max rows, `512 KiB` max serialized response, and `3,600,000 ms` max timeout. `database_query` forces read-only execution; `database_execute` goes through session permission checks and honors read-only profiles. SQLite paths inside the Node storage directory are rejected; credentials remain isolated on the owning Node.
- **Terminal**: Settings reject reserved environment variables (`SAILRY_*`, `DMUX_*`, `LD_*`, `DYLD_*`, `*_PRELOAD`, `TERM`, `PWD`, `BASH_ENV`, `ENV`, `ZDOTDIR`, `IFS`, `NODE_OPTIONS`, `PERL5OPT`, `PYTHONSTARTUP`).
- **Git & Worktrees**: Managed worktrees isolate parallel conversations/subagents; Git operations preserve worktree locks, revision checks, and sandbox constraints inherited from Harness.
- **SSH**: Enforces host-key verification and `HostPath` Node ownership across remote commands, SFTP transfers, and `sailry-host` deployment.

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
