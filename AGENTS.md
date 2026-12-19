# Sailry Code

- Go commands: `unset GOROOT && export GOTOOLCHAIN=go1.27.3 CGO_ENABLED=0 GOFLAGS=-mod=readonly` (or use `just vet` / `just build` / `just test`). Automated Harness boundary, import DAG, version parity, UI token, clipboard error, and locale rules live in `internal/archcheck/rules_test.go`.
- Stay strictly within the requested scope; do not add unrequested UI, features, or refactor unrelated files. Preserve unrelated edits and staged work.
- In a Git repository, verify each completed task and make a separate local commit for it by default, unless the user explicitly asks not to commit. Include only that task's changes and tests. Report the branch, commit ID, checks, and any remaining changes or blockers. A working-tree edit is not a commit, and a local commit is not a release.
- Use the current checkout by default. If a worktree or isolated branch is used, record the original branch first. At handoff, explicitly ask whether to merge the verified commits back into that original branch and wait for approval before merging. Do not push, package, or publish unless explicitly requested.
- Preserve accepted shell layout and copy style: do not use middot (`·`) dividers in new UI rows or item counts in tab labels; keep copy short and actionable.
- Source, comments, logs, and public docs are English (except `README.zh-CN.md`); user reports are Chinese.

## Desktop design

- Use regular weight for all UI text. Only use bold or semibold when the user explicitly requests it.
- Reuse shared controls at their default size. Use `sm`, `SizeSmall` or `Small: true` only when explicitly requested.
- Use `kit.RowFont` (14 DIP) for group headings, including Settings, and as the minimum for ordinary text, descriptions, errors and status labels. Use `kit.CountFont` (10 DIP) for numeric badges and `kit.BadgeFont` (12 DIP) for other tags, sidebar session ages and Git line counts. Use `SecondaryInk()` for session ages.
- Render a label's count separately with `kit.Tag`. Preserve the full accessible label and count. Keep counts out of tab titles. Right-align Git additions and deletions, omitting empty columns.
- Use theme tokens. Use the theme accent for the selected feature and sidebar menu, with a light tint behind it. Keep hover, tabs and toolbar controls neutral. Reserve brand color for accents such as links, subtle chat highlights (6% tint) and the queue background. Use the shared green success token for positive states.
- Align panel header heights and vertical centers. Use subtle borders and inset dividers. Apply the panel gutter once so headers, rows and divider ends align. Use a rounded background for the Git commit input.
- Give each split pane its own rounded card and gutter. Share one right sidebar. Place its tabs, overflow menu and add button in the shell header above the sidebar, with the toggle at the far right. Use shell tabs for files, SSH and databases.
- Keep tab titles on the left and status on the right. Let the close control replace the status on hover or keyboard focus without moving the title or neighboring tabs.
- Reuse single-line sidebar rows and `kit.SidebarTree` for expanded groups. Align the left guide with the parent icon, put status dots on the right and lead Show more/less with a chevron. Leave at least 1 DIP between row backgrounds, including parent and child rows. The shared gap is 2 DIP.
- In the context header, put the large project icon to the left of a stacked title and description. Avoid repeating the project icon. Keep session scroll positions stable when switching tabs.
