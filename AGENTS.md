# Sailry Code

- Go commands: `unset GOROOT && export GOTOOLCHAIN=go1.27.3 CGO_ENABLED=0 GOFLAGS=-mod=readonly` (or use `just vet` / `just build` / `just test`). Automated Harness boundary, import DAG, version parity, UI token, clipboard error, and locale rules live in `internal/archcheck/rules_test.go`.
- Stay strictly within the requested scope; do not add unrequested UI, features, or refactor unrelated files. Preserve unrelated edits; commit or push only when asked.
- Preserve accepted shell layout and copy style: do not use middot (`·`) dividers in new UI rows or item counts in tab labels; keep copy short and actionable.
- Source, comments, logs, and public docs are English (except `README.zh-CN.md`); user reports are Chinese.
