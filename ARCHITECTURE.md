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
| `cmd/sailry-code-desktop` | Desktop binary (`mygo.json` v`0.3.1`, `ai.sailry.desktop`, bilingual `--demo` workspace seeder, macOS/Windows packaging scripts) |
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
| `assistant` | — | Shared sidebar (Work Board & Inbox, Sailry, Bots, Groups, Projects), Work Board/Inbox/Contact views, live conversation task strips (` ```tasks `), `sailry-task://` links, and `@` task entity references | Stores task cards, project charters, reports, inbox entries, and external sources; registers `bot_desk`/`squad_desk` discussions, task tools, scheduled checks and briefs, and source sync while Harness owns the roster, conversation history, permissions, and execution |
| `databases` | `databases` | `page:databases` (default-pinned, `moejs` view, `database` link handler, `@` mention registration via `RegisterComposerReference`) | `databasesnode.Module()` (`DatabaseServiceProvider`), MySQL (`go-sql-driver/mysql`), PostgreSQL (`pgx/v5`), SQLite (`modernc.org/sqlite`), optional SSH tunnel, 5 tools (`database_catalog`, `database_query`, `database_execute`, `database_connections`, `database_save_connection`) |
| `files` | `files` / `files-workspace` | `native.FilesPage` (default-pinned), `native.Files` conversation panel (`Cmd+P`), file tree/search/tabs/trash/transfers, `file`/`directory` links | Uses Harness's `modules/files/node` via `HarnessAssembly()` for `find_files`, `search_files`, `read_file`, and other file tools |
| `git` | `git` | `page:git` (`Ctrl+Shift+G`, default-pinned, checkpoint history), project context menu, replaces `git` slot controls (`branch`, `manage`, `changes`) | `gitnode.Module()` (`WorkspaceServiceProvider{Git: true}`), native Git + `go-git/v5` engine, repo watch, `clone` preparer, hunk checkpoints, workspace commands, 2 read-only tools (`git_status`, `git_diff`) using the same Git service |
| `ssh` | `ssh` | `page:ssh` (default-pinned, `moejs` view, `@` mention registration via `RegisterComposerReference`), SFTP transfer worker, session tabs, `ssh` link handler | `sshnode.Module()` (`SSHServiceProvider`), `x/crypto/ssh` + `pkg/sftp` pool, remote command & file transfers, remote `sailry-host` install/update, 4 tools (`ssh_run`, `ssh_transfer`, `ssh_connections`, `ssh_save_connection`) |
| `terminal` | `commands` slots | Registered main-workspace terminal pane for project rows and header tabs, `native.Terminal` panel (`Ctrl+\``), project "new terminal" action, `settings.Terminal` page, replaces `commands` terminal slots (`terminal-cli`, `terminal-menu-new`, `terminal-menu-cli`) | `terminalnode.Module()` (`TerminalServiceProvider` via `node.NewTerminalService`) + embedded `python` skill (`$SAILRY_PYTHON`, Python 3.12.13) |
| `worktrees` | `worktrees` | Project/conversation worktree workflows (`worktree_create`, `worktree_manage`, `worktree_fork_from`, branch forks), replaces `worktrees` controls (`location`, `manage`, `create`, `fork`) | `worktreesnode.Module()` (`WorkspaceServiceProvider{Worktrees: true}`), managed `.sailry/worktrees/<id>` lifecycle & cleanup, 5 workspace commands, 4 tools (`list_worktrees`, `create_worktree`, `register_worktree`, `remove_worktree`) |

## Assistant and Work architecture (`modules/code/assistant`)

### Bots, Groups, and contact discussions

- **Unified Bots and Groups**: Bots (`role:<id>`) and Groups (`team:<id>`) are stored in Harness's roster with persistent per-Bot and per-member model settings. Each Group designates a **Group Lead** responsible for coordinating work across its live members; fresh workspaces seed default starter Bots and a default Group. Role and group pickers across Desktop use unified avatar + name triggers with trigger-matched popovers.
- **Personal contact discussions**: Each Bot and Group has one active personal conversation per owner and Node, capturing a `sailry-code` association of kind `bot_desk` (Bot) or `squad_desk` (Group) registered through Harness's `DirectoryDiscussionProvider`. Reopening a contact returns to its active discussion; deleting a contact retires its discussion to read-only history while preserving frozen recipients and links on existing project executions.
- **Scoped authority and memory**:
  - **Sailry** retains cross-project management, reporting, and external triage tools and can dispatch work to any authorized Bot or Group.
  - **Bots** can only dispatch tasks to themselves and read/answer their own assignments. Executing Bots receive their own visible memories; their contact inspector displays up to five recent memory entries (linking directly to the Node's shared memory settings) and refreshes when the Node's memory revision changes.
  - **Groups** coordinate through their Group Lead, who may dispatch tasks to any current member and answer member task questions (`answer_task_question`) for tasks belonging to that Group (while remaining blocked from members' private DM tasks). Non-lead Group members can only assign work to themselves. Group-level calls have no access to individual members' private memories, and Group inspectors omit the memory section.
- **Coordinators, not executors**: Sailry, Bots, Group Leads and Group members hand project work to execution sessions instead of doing it in the chat. When the owner clearly asks for work they dispatch it right away (a project that asks first is confirmed on the task card) and reply like a project lead: what was started and by whom, the goal and open points, and any task still waiting on the owner.
- **Progress back in the chat**: Deliveries, late deliveries and questions of a dispatched task are posted, signed by the executor and led by its `sailry-task://` link, in the Bot or Group chat it came from and, without intermediate progress, in Sailry.
- **Session handoff**: Any ordinary project conversation can open an editable handoff in Sailry capturing the source project, conversation, and recent visible exchange while preserving existing composer drafts.

### Task board, execution, and lifecycle

- **Isolated execution**: Admitted tasks run in dedicated project execution sessions with their own revisioned board cards (`modules/code/assistant/service`), linking the originating discussion, executor identity, work receipt, acceptance criteria, progress, blockers (`NeedsInput`), and delivery.
- **Lifecycle states**: Tasks progress through `Todo` → `InProgress` → `InReview` → `Done`, with a soft `Cancelled` terminal state.
  - Moving a task to `Cancelled` preserves full history, clears active blocker/pending-delivery state, resolves linked review and blocked inbox items, excludes the task from active digests, and suppresses late Node work reports or deliveries so cancelled work cannot resurrect.
  - **Manual `Submit for review`** is restricted to human (`self`) or unassigned tasks; agent-owned tasks deliver exclusively through Node execution tools so acceptance always reflects verified execution output.
- **Autonomy and approvals**: Projects under **Ask me first** (`propose`) pause for one-time owner approval on dispatch; **Act directly** (`act`) follows saved standing approvals. Project settings expose the choice as the heartbeat's after-triage policy: **File tasks** (`propose`) or **File and start** (`act`). Admitted dispatches project a live card on the originating conversation turn that refreshes status, steps, pause, and delivery directly from Node data without another model call.
- **Resumable Work migration**: The Node records a resumable migration converting legacy manager Bots into Harness Bots with stable identities, moving project management to Sailry, and retaining legacy Bot/group discussions as read-only history.

### Sidebar, Inbox, and scheduled checks

- **Shared sidebar**: Places **Board** and **Inbox** above pinned conversations, followed by user-configured **Bots** (up to 5 shown, separate from Sailry), **Groups**, and **Projects**. Contact rows show latest activity using unified shorthand relative timestamps (`sidebar_age_*`) matching the session sidebar, plus outstanding work indicators; project rows carry health badges. The group inspector binds projects through the charter lead and opens their settings, sources and pending feedback. Bot and Group editors open over the current page without losing the active conversation or draft.
- **Contact inspector**: Composes foldable sections (current work, owner's open items on its tasks, projects, Group members and recent completions, and Bot memories), omitting empty sections.
- **Inbox**: Displays list and detail side-by-side (or stacked on narrow windows) with an icon toolbar and project/type filters. Open external feedback shows its full detail, can be handed to the project's lead (who files a Todo card or dismisses it, and whose conclusion is relayed to the lead's chat), and the listed open feedback can be dismissed at once.
  - **Pending** holds actionable owner items (decisions, blockers, task reviews, live approvals, and open external triage) and drives the navigation badge. Decision options follow a select-then-confirm flow; `Mark as handled` and the `E` shortcut resolve local items and advance selection.
  - **All** adds informational history (reports, briefs, handled items, and task progress with consecutive updates to one task collapsed to its latest state).
- **Scheduled checks and briefs**: Node Dispatch runs project heartbeats and briefs against persisted schedules and per-project wake budgets.
  - A heartbeat syncs the project's sources and wakes its lead only when something changed. The lead triages its own project's feedback directly: it reads full details with `read_triage_detail`, files Todo cards or dismisses noise (the newest 20 items per heartbeat; an older backlog stays in the Inbox), follows up stuck tasks and, under **File and start**, also starts work.
  - A lead's briefs for its brief-enabled projects are combined a few minutes after the first one into one post in the lead's own chat (Group, Bot or Sailry), drawn from a `` ```report `` block as one card per project with health, summary, done, doing, risks, next and live task rows. Briefs without changes are left out.

### Conversation cards, live task strips, and `@` entity references

- **Declarative data cards**: Structured summaries and task cards build on Harness's generic `view.ActionCard` (frosted surface material, unified `kit.RowFont` typography, status tones, badges, metadata rows, and action buttons) and Harness's built-in Markdown `` ```card `` JSON block.
- **Live task strips (` ```tasks `)**: `modules/code/assistant/desktop` registers a custom Markdown block via Harness's `Assembly.RegisterMarkdownBlock` that resolves task IDs (`T-2`, `#T-5`) into live frosted strips showing status dot, project badge, assignee avatar, and live state.
- **Cross-page task links (`sailry-task://`)**: Clicking a `sailry-task://<id>` link or card button opens the task modal immediately when Work is visible, or queues the deep link and switches the window to the Work page (`OpenPage`) when invoked from any other page (such as a project conversation).
- **`@` task entity references**: Registers a `task` provider through Harness's generic `"entity"` `EntityReferenceProvider` protocol (`@T-2` or title search across projects). Composer and transcripts render atomic inline rounded `@xxxx` chips that resolve to structured entity references for the model and navigate to the referenced task on click.

### External sources and demo workspace

- Project sources use Node-held connector credentials for code hosts, Sentry, Linear and Jira. RSS and Atom feeds also support anonymous reads. Each source keeps polling cursors and deduplicated triage. Groups bind built-in IM drivers or installed channel plugins and may have an optional default project. The source binding authenticates external owners and grants members or observers transcript-only posts. A member request enters the inbox for confirmation. Completed owner turns and card updates use durable outbound receipts. [Work sources and plugin contract](docs/work-sources.md).
- **Demo workspace (`--demo`)**: `cmd/sailry-code-desktop` includes a bilingual (`en` / `zh-CN`) demo seeder that provisions a realistic local profile with Sailry, starter Bots and Groups, seeded Bot/Group conversations (including `@` task entity chips, `` ```tasks `` live strips, and `` ```card `` summaries), sample projects, tasks, and database/SSH fixtures.

## Service boundaries and resource budgets

- **Databases**: Enforces `64 KiB` max SQL, `10,000` max rows, `512 KiB` max serialized response, and `3,600,000 ms` max timeout. `database_query` forces read-only execution; `database_execute` goes through session permission checks and honors read-only profiles. SQLite paths inside the Node storage directory are rejected; credentials remain isolated on the owning Node. `modules/code/databases/desktop` registers its `@` mention entry via `sdk/desktop/native.Assembly.RegisterComposerReference` (`ComposerReferenceDatabases`).
- **Terminal**: Settings reject reserved environment variables (`SAILRY_*`, `DMUX_*`, `LD_*`, `DYLD_*`, `*_PRELOAD`, `TERM`, `PWD`, `BASH_ENV`, `ENV`, `ZDOTDIR`, `IFS`, `NODE_OPTIONS`, `PERL5OPT`, `PYTHONSTARTUP`).
- **Git & Worktrees**: Managed worktrees isolate parallel conversations/subagents; Git operations preserve worktree locks, revision checks, and sandbox constraints inherited from Harness.
- **SSH**: Enforces host-key verification and `HostPath` Node ownership across remote commands, SFTP transfers, and `sailry-host` deployment. `modules/code/ssh/desktop` registers its `@` mention entry via `sdk/desktop/native.Assembly.RegisterComposerReference` (`ComposerReferenceSSH`).

## Product identity, profiles, and legacy migration

- **Identity (`internal/product/identity.go`)**: Sets `ID = "code"`, `Name = "Sailry Code"`, `Version = "0.3.1"`, and preserves installed package compatibility (`ai.sailry.desktop`, `sailry-desktop`, and `product.CodeHost()` keeping `sailry-host` / `~/.sailry-host` service layout while switching release feeds to `sailry/sailry-code`).
- **Profiles**: Default Desktop and foreground Host profile is `~/.sailry-code`; `just desktop dev` uses `~/.sailry-code-dev`; `just desktop <name>` uses `.runtime/profiles/<name>`.
- **Crash-safe legacy adoption**: With `LegacyProfile = "~/.sailry"`, starting Desktop without `--data-dir` when `~/.sailry-code` is absent and `~/.sailry` is stopped runs Harness's journaled migration (`~/.sailry-code.legacy-profile/`), relocating stored profile paths, keeping database backups, and repairing linked Git worktree metadata.

## Mobile architecture (`apps/mobile`)

- Package `sailry_code_mobile` (`0.3.1+33`) shares Harness's Go C ABI bridge (`sailry_bridge`) prepared by `apps/mobile/tool/prepare.sh` and `tool/build_native.sh`.
- `lib/assembly/code.dart` mounts Harness's core pages (`chat`, `hosts`, `projects`, `settings`) alongside ordered project resources (`gitResource`, `filesResource`, `terminalResource`, `portsResource`), `DraftWorkspace` (worktree/branch selection), and `ModePicker` (`code`, `plan`, `flagship`).
- Uses its own release feed (`sailry/sailry-code`, `mobile-v<SemVer>+<build>`) independent of Desktop and Host releases.

## Packaging, signing, and updates

- `cmd/sailry-code-desktop/{macos,windows}/package.sh` and `cmd/sailry-code-host/package.sh` source `cmd/package-env.sh` and delegate directly to `$SAILRY_HARNESS_DIR` packaging and Host archive scripts.
- `.github/workflows/release.yml` validates tag parity (`v<Version>` == `product.Version` == `mygo.json`), produces macOS ARM64/Intel DMGs & unsigned ZIPs, Windows x64 NSIS installer & portable ZIP, and macOS/Linux Host tarballs, then runs `./cmd/update-feed` to generate Ed25519-signed `*.zip.update.json` catalogs for all three Desktop targets (`aarch64-apple-darwin`, `x86_64-apple-darwin`, `x86_64-pc-windows-msvc`).
