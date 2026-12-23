# Desktop performance regression

Run from the Code checkout. Use the development `go.work` with Code and a matching Harness checkout containing `TestPerfSessionLifecycle`, `TestPerfStreamingFrames`, and `TestPerfAgentHistory`. The current released pin does not contain these tests. Follow the repository's native setup first (`just native`, or point `SAILRY_TURSO_LIB` at the matching library). Git must be on PATH. Test data lives in temporary directories. No running desktop, port 6061, personal profile, model account or cloud service is required. The runner does not start the product or collect profiles from a running app.

```sh
just perf                     # quick, no baseline required
just perf-full                # larger fixtures plus recovery and workflow cases
just perf-soak 30m            # repeated session switches; 1s to 24h, default 30m
just perf-baseline quick      # explicitly accept the latest successful quick run
just perf                     # now also compares to the accepted quick baseline
just perf-compare quick       # compare latest.json again, no test execution
bash dev.sh perf render full  # rebuild HTML from the recorded results
bash dev.sh perf quick -profiles  # include diagnostic reruns of passing measured scenarios
```

`full` and `soak` have separate baseline and comparison files. Pass the mode to `perf-baseline` or `perf-compare`. Keep runs on the same machine, power mode and workload; do not run suites concurrently. Incompatible Go versions, OS/architecture, logical CPU counts or workload sizes (including soak duration) are rejected. To change environments archive the mode's baseline first. Review warnings before accepting a baseline. Never accept a regression as a baseline to make the gate green.

## What is measured

| Scenario | Quick | Full | Boundary |
| --- | --- | --- | --- |
| Sessions | 2 x 8 turns, 10 switches | 2 x 100 turns, 100 switches | Persist scripted replies on a temporary Node, restart, then time one `OpenSession` until the target tail question and answer are visible. No model/network variance. Cold open excludes seeding and Node startup. |
| Streaming | 60 updates | 300 updates | Markdown, tool history, scroll, switch and follow. One tester update can include settling passes. |
| Agent history | 128 records / 10 KiB tool results | 2048 records / 100 KiB tool results | Every 32 records include a tool pair. Measure load without prior AgentState, increment and snapshot separately. Database page caches are not flushed. |
| Git tree | 1000 tracked / 10 edited | 20000 tracked / 200 edited | Real temporary repository, fresh status and single-file diff. No fixture construction time in samples. |
| Git review | 10 selections | 100 selections | In-memory checkpoint patches with 192 lines per file. Select a normal or nested path and require its specific insertion to be rendered with no loader. Not a disk/RPC measurement. |
| Navigation and Git recovery | Included | Included | Functional gates for delayed history, timeouts, refresh, late responses, failed inspection and both loading regions. |
| Workflow gates | — | Included | Saved transcript restart, child tabs, attachments, Bot handoff, multi-agent, cancellation and failure isolation. |

Soak exercises two persisted sessions of 32 turns each. It checks every switch and spreads up to 100 latency samples across the run, alongside total counts, worst delay and sampled peaks. Only soak builds with `mygo_noinspector` because MyGo's tester retains every remake for the lifetime of the test. The report records this build tag to keep older inspector-enabled baselines separate. Quick and full keep the inspector enabled. Use `just stress-memory` separately for the larger memory-specific suite.

`frame_ms` is the first tester frame after selection, `visible_frame_ms` the frame with the expected content, and `switch_ms` the end-to-end wait including intervening frames. None measures Metal, GPU, native window compositing or display refresh. Requests are client dispatches and subscriptions, including concurrent background work, not SQL counts. Idle CPU on Darwin/Linux is process CPU over approximately one second after settling (100% = one core). Heap growth compares Go heaps after forced boundary GCs, not RSS. Allocation samples use TotalAlloc, not retained memory. Process wall/CPU totals include setup and teardown but exclude compilation. Functional-only scenarios report process totals, not action timings.

`steady_alloc_bytes` and `steady_update_ms` cover ordinary streaming updates (26 in every 30). `switch_alloc_bytes` and `switch_update_ms` cover both switching away and restoring the reading position (2 in 30). Scroll and jump-to-tail updates are only in the overall distribution and `peak_alloc_bytes`, the single maximum across all updates. These samples measure the synchronous tester with in-memory turns, separately from end-to-end `switch_ms`. The initial allocation failure thresholds are 512 KiB for steady P95, 2 MiB for switch P95 and 4 MiB for the overall peak. Runs predating the split lack required samples; do not compare them as if they had the same coverage.

## Gates and artifacts

The runner compiles each package once, then runs scenarios sequentially in fresh processes. A missing or skipped required test, invalid/missing sample, test failure or timeout fails the suite. `metrics.go` defines absolute P95 budgets. P95 is nearest rank; with very few samples it is the maximum, not a robust tail estimate. Compare median latencies (at least three samples) at +20% and over 5 ms, allocations at +15% and over 8 KiB, requests per switch at +20% and over one request. Other counters are descriptive. A budget failure triggers one fresh confirmation in quick/full. An isolated spike becomes a warning. Soak does not repeat a long run. `perf-compare` evaluates saved data only. Test failures are never downgraded by profiling.

See `.runtime/performance/<mode>/report.html`, `latest.json`, optional `baseline.json`, `comparison.html` and `runs/<utc-id>/results.json`. Each scenario has a local `test.log` with raw samples; build, confirmation and diagnostic logs are stored when applicable. Keep logs local; Go traces may contain machine-specific paths. A confirmed regression or failed scenario triggers a separate diagnostic replay (15s excerpt for soak); a crash or unbuildable package may prevent profiles from completing. Inspect with:

```sh
go tool pprof -top cpu.pprof
go tool pprof -top -alloc_space heap.pprof
go tool pprof -top -inuse_space heap.pprof
go tool trace trace.out
```

To add a scenario, use opt-in deterministic Go tests, log `t.Logf("PERF %s %.6f", metric, value)` once per measurement outside its timing window, and register the test plus minimum sample counts in `suite.go`. Use stable lowercase names with units; keep unique IDs and user data out of metric names. Update the report version if the meaning of a metric changes. Run `just test ./tools/perf` to verify the parser, gates, baseline workflow, and actual diagnostic subprocess.
