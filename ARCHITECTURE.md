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

Desktop owns the contact directory, personal chats, task records and reports.
An executor runs projects using its local model, tools, plugins and MCP, under a
separate user for each paired desktop. Mobile connects to Desktop by QR code
and uses its resource directory to reach projects.

Sailry Code depends one-way on `github.com/sailry/sailry-harness` through its public `sdk/*` Go packages and Flutter packages (`sailry_mobile`, `sailry_bridge`):

- **`go.mod` and `apps/mobile/pubspec.yaml`** pin the exact same `sailry-harness` Git commit SHA (verified by `.github/actions/mobile/action.yml`).
- **Node execution, Link v2 P2P transport, Client projections, Shell/Kit, and general modules** (browser, computer use, files core, memory, OCR, web search, scheduled tasks, reminders, statistics, provider status) come from Harness via `sdk/native/node.HarnessAssembly()` and `sdk/desktop/harness.Modules()`.
- **Code adds compile-time native developer modules** under `modules/code/*`, product identity under `internal/product`, Mobile views under `apps/mobile`, and end-user Desktop/Host/Mobile releases.
- **Zero preinstalled plugins or themes**: `internal/assembly/codehost/defaults.go` returns an empty `[]node.DefaultPlugin{}`. Users install optional packages from [sailry-plugins](https://github.com/sailry/sailry-plugins) and themes from [sailry-themes](https://github.com/sailry/sailry-themes) at runtime.

## Repository layout and assemblies

| Component | Responsibility |
| --- | --- |
| `cmd/sailry-code-desktop` | Desktop binary (`mygo.json` v`0.4.0-alpha.6`, `ai.sailry.desktop`, bilingual `--demo` workspace seeder, macOS/Windows packaging scripts) |
| `cmd/sailry-code-host` | Headless `sailry-host` binary and Host archive packaging wrapper |
| `cmd/update-feed` | Ed25519 Desktop update catalog signer using `sdk/release.PublishDesktop` |
| `cmd/package-env.sh` | Packaging environment (`SAILRY_PRODUCT=code`, Desktop/Host entry paths, release repository) |
| `internal/product` | Product identity (`ID="code"`, `~/.sailry-code`, `~/.sailry` legacy migration, embedded update public key) |
| `internal/assembly/codedesktop` | Combines Code's Desktop modules with `sdk/desktop/harness.Modules()` |
| `internal/assembly/codehost` | Combines `sdk/native/node.HarnessAssembly()` with Code's 7 Node modules |
| `modules/code/*` | Native Code Desktop, Node, and backend service implementations |
| `apps/mobile` | Flutter controller (`sailry_code_mobile`), `codeAssembly`, Code `git` & `files` project resources |
| `internal/testsupport`, `internal/visualparity` | Shared Go test fixtures and visual parity comparisons against legacy plugin baselines |

## Native developer modules (`modules/code/`)

Code modules register directly with Harness contracts in Go. Modules replacing a retired package declare the matching legacy contributions so historical transcripts and user layouts transition cleanly:

| Module | Replaces | Desktop (`codedesktop`) | Node (`codehost`) & Backend Service |
| --- | --- | --- | --- |
| `tasks` | — | Shared sidebar (Bots with `Records` header action, Groups, Projects), Contact Card (`ConversationSpec.Overview`), right-panel Task Detail tab (`PanelTabSpec`), Records page, live conversation task strips (` ```tasks `), in-message ask cards (` ```sailry-task-ask `), `sailry-task://` links, and `@` task entity references | Stores task records, project charters, reports, approval/blocked inbox records, and external sources; registers `bot_desk`/`squad_desk` discussions, silent internal pre-review/approval sessions, task tools, scheduled checks and briefs, and source sync while Harness owns the roster, conversation history, permissions, and execution |
| `databases` | `databases` | `page:databases` (default-pinned, `moejs` view, `database` link handler, `@` mention registration via `RegisterComposerReference`) | `databasesnode.Module()` (`DatabaseServiceProvider`), MySQL (`go-sql-driver/mysql`), PostgreSQL (`pgx/v5`), SQLite (`modernc.org/sqlite`), optional SSH tunnel, 5 tools (`database_catalog`, `database_query`, `database_execute`, `database_connections`, `database_save_connection`) |
| `files` | `files` / `files-workspace` | `native.FilesPage` (default-pinned), `native.Files` conversation panel (`Cmd+P`), file tree/search/tabs/trash/transfers, `file`/`directory` links | Uses Harness's `modules/files/node` via `HarnessAssembly()` for `find_files`, `search_files`, `read_file`, and other file tools |
| `git` | `git` | `page:git` (`Ctrl+Shift+G`, default-pinned, checkpoint history), project context menu, replaces `git` slot controls (`branch`, `manage`, `changes`) | `gitnode.Module()` (`WorkspaceServiceProvider{Git: true}`), native Git + `go-git/v5` engine, repo watch, `clone` preparer, hunk checkpoints, workspace commands, 2 read-only tools (`git_status`, `git_diff`) using the same Git service |
| `ssh` | `ssh` | `page:ssh` (default-pinned, `moejs` view, `@` mention registration via `RegisterComposerReference`), SFTP transfer worker, session tabs, `ssh` link handler | `sshnode.Module()` (`SSHServiceProvider`), `x/crypto/ssh` + `pkg/sftp` pool, remote command & file transfers, remote `sailry-host` install/update, 4 tools (`ssh_run`, `ssh_transfer`, `ssh_connections`, `ssh_save_connection`) |
| `terminal` | `commands` slots | Registered main-workspace terminal pane for project rows and header tabs, `native.Terminal` panel (`Ctrl+\``), project "new terminal" action, `settings.Terminal` page, replaces `commands` terminal slots (`terminal-cli`, `terminal-menu-new`, `terminal-menu-cli`) | `terminalnode.Module()` (`TerminalServiceProvider` via `node.NewTerminalService`) + embedded `python` skill (`$SAILRY_PYTHON`, Python 3.12.13) |
| `worktrees` | `worktrees` | Project/conversation worktree workflows (`worktree_create`, `worktree_manage`, `worktree_fork_from`, branch forks), replaces `worktrees` controls (`location`, `manage`, `create`, `fork`) | `worktreesnode.Module()` (`WorkspaceServiceProvider{Worktrees: true}`), managed `.sailry/worktrees/<id>` lifecycle & cleanup, 5 workspace commands, 4 tools (`list_worktrees`, `create_worktree`, `register_worktree`, `remove_worktree`) |

Code registers its application links in the Harness desktop assembly. Mobile resource features can register URI schemes through `ProjectLinkContribution.scheme`. Desktop card actions and Markdown links use the desktop registry. Mobile Markdown links use the mobile registry.

## Project Tasks and Bot Extension Architecture (`modules/code/tasks`)

### Bots, Groups, and contact discussions

- **Unified Bots and Groups**: Bots (`role:<id>`) and Groups (`team:<id>`) are stored in Harness's roster with persistent per-Bot and per-member model settings. Each Group designates a **Group Lead** responsible for coordinating work across its live members; fresh workspaces seed default starter Bots and a default Group. Role and group pickers across Desktop use unified avatar + name triggers with trigger-matched popovers.
- **Personal contact discussions**: Each desktop Bot and Group has one active personal conversation per owner on that desktop, capturing a `sailry-code` association of kind `bot_desk` (Bot) or `squad_desk` (Group) registered through Harness's `DirectoryDiscussionProvider`. Reopening a contact returns to its active discussion; deleting a contact retires its discussion to read-only history while preserving frozen recipients and links on existing project executions.
- **Scoped authority and memory**:
  - **Sailry** retains cross-project management, reporting, and external triage tools and can dispatch work to any authorized Bot or Group.
  - **Bots** can only dispatch tasks to themselves and read/answer their own assignments. The desktop owns Bots and their memories. It provides the contact inspector and settings. Executors run the tasks assigned to their projects.
  - **Groups** coordinate through their Group Lead, who may dispatch tasks to any current member and answer member task questions (`answer_task_question`) for tasks belonging to that Group (while remaining blocked from members' private DM tasks). Non-lead Group members can only assign work to themselves. Group-level calls have no access to individual members' private memories, and Group inspectors omit the memory section.
  - In a Group chat, explicitly mentioned members each reply under their own name in the order addressed. The queue retains the mentions when the group is busy. The Lead handles an explicit task request when mentioned, otherwise the first mentioned member handles it under the usual permissions. A task's execution target is one Bot or the Group. A Group execution session can delegate parts of its work to individual members.
- **Coordinators, not executors**: Sailry, Bots, Group Leads and Group members hand project work to execution sessions instead of doing it in the chat. When the owner clearly asks for work they dispatch it right away (a project that asks first is confirmed on the task card) and reply like a project lead: what was started and by whom, the goal and open points, and any task still waiting on the owner.
- **Progress back in the chat**: Deliveries, late deliveries and questions of a dispatched task are posted, signed by the executor and led by its `sailry-task://` link, in the Bot or Group chat it came from and, without intermediate progress, in Sailry.
- **Session handoff**: Any ordinary project conversation can open an editable handoff in Sailry capturing the source project, conversation, and recent visible exchange while preserving existing composer drafts.

### Task execution, pre-review, and lifecycle

- **Isolated execution**: Admitted tasks run in dedicated project execution sessions with revisioned task records (`modules/code/tasks/service`), linking the originating discussion, executor identity, work receipt, acceptance criteria, progress, blockers (`NeedsInput`), owner confirmation prompt (`OwnerAsk`), and delivery.
- Desktop dispatches a project task to the Node that owns the project. It retains the assignment and delivery report, and reconciles the executor receipt after reconnection. The process transcript stays on the executor. The detail panel uses the saved execution Node and its availability to open the transcript or explain an offline or removed executor. New dispatches to offline executors are rejected.
- A Bot can dispatch from a conversation with an explicitly selected model even when the Bot and executor have no configured default. Harness carries the source turn's model selection and resolves it against the paired user's channel on the executor.
- Code supplies the desktop contact's saved task permission independently of the chat model and chat permission. Harness captures it in the approved dispatch so a task on an executor observes the same contact policy as local work.
- Cards keep their stable IDs across deletion and restart. Reopening a failed or cancelled execution binds its new work ID, session and checkout together. Late receipts for the retired execution leave this binding intact. With worktree isolation, the project Node derives a new checkout from the selected worktree.
- A managed task's formal delivery carries the clean source commit captured by its executor. A manual delivery or an owner pre-review started directly after a turn records the executor's clean branch tip on the card. The first merge confirmation checks that same commit before recording the target branch and exact Git request. A changed branch or an older delivery without a recorded commit requires a new review. Returning the task clears its review commit for the next delivery.
- After a lost merge reply the desktop inspects the original request and checks whether its named target contains the recorded commit. A pending admission or unfinished merge keeps the card in review. Once the executor confirms the change is absent and the source has moved, the owner can return or cancel the task. Cleanup uses the original checkout, branch and commit, preserving later work.
- Cancelling a routed task saves the pending stop with the card change. The assistant hands the original work ID and session to the Harness controller for delivery, including after a restart or deletion of the card.
- The assistant registers channel configuration, channel sign-in and contact permission writes with the Harness command policy. Executors reject these actions at admission. Project task actions keep their normal access checks.
- For a routed Bot or group task, the desktop reviews its local copy of the delivery in the assigned owner's silent discussion and posts the reviewed report to the original desktop conversation. Its `read_task_session` tool checks the current contact's assignment, then reads the saved execution session through Harness's receipt-bound `ProjectTaskTranscriptHost`. The executor enforces current access. The desktop report remains available while the executor is offline.
- Returning an executor delivery saves the owner's feedback against its receipt revision. A durable desktop wake requests a turn on the original executor. This requires the isolated follow-up capability: a legacy host is not a fallback. The controller retains the feedback; the executor queues a binding, not the text, and obtains the text from the controller only for the authorized execution turn. Local answers and rework likewise require a permission-bound turn, rather than changing the shared session. The desktop retries transient handoff failures after a disconnect. Retrying the same revision and instructions recovers the admitted turn. The executor reports the delivery revision that initiated the new turn, so the desktop can accept the revised submission even when the clocks differ. A failed execution carries its reason back to the desktop card.
- The assistant Node projects canonical task receipts into cards, including work recovered at startup. It routes pending questions to the project lead and restores their existing escalation deadlines. Desktop and Mobile read the board through the same paged `command_center_list` command. Each page belongs to a snapshot of the caller's visible cards and their structured report sections. A local owner's continuation can reuse the snapshot while its file version and visible projects match.
- **Lifecycle states**: Tasks progress through `Todo` → `InProgress` → `InReview` → `Done`, with a soft `Cancelled` terminal state.
  - Group Leads and Bots pre-review deliveries in silent sessions (`Silent: true`). An explicit review decision can complete the task and post a concise work report. A turn ending with only text, an interruption, or an error leaves the delivery in `InReview` with a decision in the owner's inbox. Reports and confirmation shortcuts show the reviewed card revision. Accepting a delivery in chat requires a one-time user approval for that revision. A revised delivery needs a fresh approval.
  - Moving a task to `Cancelled` (or delivering/completing a task) preserves full history, clears active blocker/pending-delivery state, resolves linked review, blocked, and pending-approval inbox items alongside their persistent notifications, excludes the task from active digests, and suppresses late Node work reports or deliveries so cancelled work cannot resurrect. Execution turn completion, IM approval actions, and `review_task_approval` decisions likewise close open `InboxApproval` records immediately.
- **Autonomy and approvals**: Projects under **Ask me first** (`propose`) pause for one-time owner approval on dispatch; **Act directly** (`act`) follows saved standing approvals. Admitted dispatches project a live card on the originating conversation turn that refreshes status, steps, pause, and delivery directly from Node data without another model call.
- **Resumable Work migration**: The Node records a resumable migration converting legacy manager Bots into Harness Bots with stable identities, moving project management to Sailry, and retaining legacy Bot/group discussions as read-only history.

### Sidebar, Contact Card, Task Detail tab, and Records page

- **Shared sidebar**: Places **Bots** (with a permanent **Records** icon in the section header), **Groups**, and **Projects** below pinned conversations. Contact rows come from the desktop roster. An executor's synced roster contributes no contact rows, device badges or attention counts. Projects keep their owning Node. Contact rows show shorthand relative timestamps (`sidebar_age_*`), unread bold titles, a spinning avatar ring while running, and a unified orange waiting indicator (a single dot for 1 item, or a numeric badge for >1 items) computed via `service.ComputeContactWaitingCounts` (`NeedsOwnerAction` / `NeedsOwnerReview`, blocked and decision items, pending approvals, unconfirmed proposals, and unreplied external feedback summaries). Bot and Group editors open over the current page without losing the active conversation or draft.
- **Contact Card (`ConversationSpec.Overview`)**: Replaces the legacy right-hand inspector by plugging into Harness's conversation overview card extension, inheriting its three-tier width and placement rules (popover on narrow panes, docked on medium panes, side-margin docked on wide panes). Group cards organize content into three segmented tabs (**Tasks**, **Members**, **Projects**) with **Records** and **Group settings** in the footer; Bot cards render a single column of tasks and recent Bot memories with **Records** and **Bot settings** in the footer.
- **Right-panel Task Detail tab (`PanelTabSpec`)**: Clicking a task row in the Contact Card or a `sailry-task://<id>` link in chat opens a closable `#<id> <title>` tab in the window's right panel without leaving the conversation, updating its title and busy indicator via `UpdatePanelTab` as execution progresses. **View process** identifies the conversation by both execution Node and session; the board card stays on its owning Node. Owner actions distinguish replying to a question, confirming delivery, and merging a reviewed commit. A reply goes to the owning contact, not through an acceptance command. The tab also displays Markdown summaries, acceptance criteria, structured done/skipped lists, and a timeline keyed by board Node and item ID.
- **Records page** groups tasks, reports, external feedback and approvals by day. The owner can filter by contact, status, time or search text. **Show internal steps** reveals pre-review and rework entries. Clicking a row opens its detail tab. The header's cleanup menu counts finished or cancelled tasks, handled approvals and reports older than 30 days across the desktop board. Cleanup rechecks eligibility when writing and closes deleted records' tabs after a successful refresh. Project files and worktrees have a separate lifecycle under task execution and merge.
- **Scheduled checks and briefs**: Node Dispatch runs project heartbeats and briefs against persisted schedules and per-project wake budgets.
  - A heartbeat syncs the project's sources, removes items closed upstream, and wakes the project's lead only when something changed. The lead posts a concise feedback summary (including any prior unresolved count) to the bound Group chat, putting the Group into the waiting state; raw open feedback remains inspectable under the project menu in the Contact Card.
  - A lead's briefs for its brief-enabled projects are combined into one post in the lead's own chat (Group, Bot or Sailry), drawn from a `` ```report `` block. Briefs without changes are left out.

### Conversation cards, live task strips, and `@` entity references

- **Declarative data cards**: Structured summaries and task cards build on Harness's generic `view.ActionCard` (frosted surface material, unified `kit.RowFont` typography, status tones, badges, metadata rows, and action buttons) and Harness's built-in Markdown `` ```card `` JSON block.
- **Live task strips (` ```tasks `)**: `modules/code/tasks/desktop` registers custom Markdown blocks via Harness's `Assembly.RegisterMarkdownBlock` (`tasks` and `lead-report`) and mounts Code's project-task UI slots (sidebar badges, linked task chips, Tasks/Projects inspector tabs, profile stats, starter prompts) onto Harness's `sdk/desktop/bot` workspace.
- **Cross-page task links (`sailry-task://`)**: Clicking a `sailry-task://<id>` link or card button opens the task detail tab directly in the window's right panel (`OpenPanelTab`).
- **`@` task entity references**: Registers a `task` provider through Harness's generic `"entity"` `EntityReferenceProvider` protocol (`@T-2` or title search across projects). Composer and transcripts render atomic inline rounded `@xxxx` chips that resolve to structured entity references for the model and open the referenced task in the right panel on click.

### External sources and demo workspace

- Project sources use Node-held connector credentials for code hosts, Sentry, Linear and Jira. RSS and Atom feeds also support anonymous reads. Each source keeps polling cursors and deduplicated triage. Groups bind built-in IM drivers or installed channel plugins and may have an optional default project. The source binding authenticates external owners and grants members or observers transcript-only posts. A member request enters the inbox for confirmation. Completed owner turns and card updates use durable outbound receipts. [Work sources and plugin contract](docs/work-sources.md).
- **Demo workspace (`--demo`)**: `cmd/sailry-code-desktop` includes a bilingual (`en` / `zh-CN`) demo seeder that provisions a realistic local profile with Sailry, starter Bots and Groups, seeded Bot/Group conversations (including `@` task entity chips, `` ```tasks `` live strips, and `` ```card `` summaries), sample projects, tasks, and database/SSH fixtures.

## Service boundaries and resource budgets

- **Databases**: Enforces `64 KiB` max SQL, `10,000` max rows, `512 KiB` max serialized response, and `3,600,000 ms` max timeout. `database_query` forces read-only execution; `database_execute` goes through session permission checks and honors read-only profiles. SQLite files and `ATTACH`/`VACUUM INTO` targets inside the Node storage directory are rejected via `os.SameFile` ancestor walks, symlink resolution, and case-folded containment; credentials remain isolated on the owning Node. `modules/code/databases/desktop` registers its `@` mention entry via `sdk/desktop/native.Assembly.RegisterComposerReference` (`ComposerReferenceDatabases`).
- **Terminal**: Settings reject reserved environment variables (`SAILRY_*`, `DMUX_*`, `LD_*`, `DYLD_*`, `*_PRELOAD`, `TERM`, `PWD`, `BASH_ENV`, `ENV`, `ZDOTDIR`, `IFS`, `NODE_OPTIONS`, `PERL5OPT`, `PYTHONSTARTUP`).
- **Git and worktrees.** Managed worktrees isolate project executions. The Git module resolves HTTPS credentials through the Harness SDK for the authenticated user and destination. A private helper serves the exact repository for the lifetime of the admitted Git process. The same helper supports literal Git transfers in unrestricted `run_command` calls. Compound shell commands retain ordinary shell execution and receive no provisioned token. Local repository hooks run with either credential source. A local owner can use the system helper when no provisioned credential matches. Linux runs repository hooks in the Git mount namespace and consults the owner's helper from outside the repository on an HTTPS challenge. Remote users use isolated Git configuration with repository hooks disabled.
- **SSH**: Enforces host-key verification and `HostPath` Node ownership across remote commands, SFTP transfers, and `sailry-host` deployment. `modules/code/ssh/desktop` registers its `@` mention entry via `sdk/desktop/native.Assembly.RegisterComposerReference` (`ComposerReferenceSSH`).

## Product identity, profiles, and legacy migration

- **Identity (`internal/product/identity.go`)**: Sets `ID = "code"`, `Name = "Sailry Code"`, `Version = "0.4.0-alpha.6"`, and preserves installed package compatibility (`ai.sailry.desktop`, `sailry-desktop`, and `product.SuccessorHost("sailry/sailry-code")` keeping `sailry-host` / `~/.sailry-host` service layout while switching release feeds to `sailry/sailry-code`). Automated boundary, DAG, UI token, version parity, clipboard error, and locale rules are enforced by `internal/archcheck/rules_test.go`.
- **Profiles**: Default Desktop and foreground Host profile is `~/.sailry-code`; `just desktop dev` uses `~/.sailry-code-dev`; `just desktop <name>` uses `.runtime/profiles/<name>`.
- **Crash-safe legacy adoption**: With `LegacyProfile = "~/.sailry"`, starting Desktop without `--data-dir` when `~/.sailry-code` is absent and `~/.sailry` is stopped runs Harness's journaled migration (`~/.sailry-code.legacy-profile/`), relocating stored profile paths, keeping database backups, and repairing linked Git worktree metadata.

## Mobile architecture (`apps/mobile`)

- Package `sailry_code_mobile` (`0.4.0-alpha.6+42`) shares Harness's Go C ABI bridge (`sailry_bridge`) prepared by `apps/mobile/tool/prepare.sh` and `tool/build_native.sh`.
- `lib/assembly/code.dart` registers Bots, chat, devices and settings. The devices page opens project resources. The assembly also registers `DraftWorkspace` for worktree and branch selection and `ModePicker` for the `code`, `plan` and `flagship` modes. Its `createDemo` factory supplies Code's sample contacts, group conversations, task reports and review commands to the local demo host.
- Pairing scans the desktop's remote invitation. Mobile reaches executor projects through that desktop and shows desktop availability when the connection drops.
- Mobile report links read one authorized task from the originating desktop. The execution link follows that task's saved Node through the same desktop. An offline executor leaves the delivered report readable, and a removed session on an online executor opens a new conversation in its original project and worktree.
- Uses the unified Code release feed (`sailry/sailry-code`, `v<Version>`, `AppUpdates(..., requireBuildNumber: true, maxPages: 10)`).

## Packaging, signing, and updates

- `cmd/sailry-code-desktop/{macos,windows}/package.sh` and `cmd/sailry-code-host/package.sh` source `cmd/package-env.sh` and delegate to `$SAILRY_HARNESS_DIR/cmd/sailry-desktop/*/package.sh` and `$SAILRY_HARNESS_DIR/cmd/sailry-host/package.sh` (falling back to `internal/node/host/deployment/archive.sh` for older pinned tags).
- `.github/workflows/release.yml` checks that the `v<Version>` tag agrees with `product.Version`, `mygo.json`, and the `<Version>+<build>` in the Mobile pubspec. It builds Desktop and Host packages via `ci.yml` in parallel with signed Mobile packages via `mobile.yml`. It generates Ed25519-signed `*.zip.update.json` catalogs for all three Desktop targets (`aarch64-apple-darwin`, `x86_64-apple-darwin`, `x86_64-pc-windows-msvc`).
- The same GitHub release draft includes `Sailry-android-arm64.apk`, `Sailry-ios.ipa` (App Store Connect export), and their `SHA256SUMS-mobile`. A release requires both mobile platforms' signing and upload settings, verifies the built packages against the expected version and build number, and collects artifacts from the same run. No separate mobile tag or build is required.
- `mobile.yml` also supports manual runs for Flutter analysis, tests, and optional packaging or upload. Signed iOS runs upload the exported IPA to TestFlight; App Store Connect export-compliance declarations remain separate.
