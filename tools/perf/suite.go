// Command perf runs selected, isolated Go test binaries against synthetic profiles.
package main

import (
	"fmt"
	"runtime"
	"time"
)

const harness = "github.com/sailry/sailry-harness/internal/"
const live = harness + "desktop/live"
const gitUI = "./modules/code/git/desktop"

type workload struct {
	Mode                                                            string
	Turns, Switches, Frames, Records, Payload, Repeats, Files, Tree int
	Duration                                                        string `json:",omitempty"`
	BuildTags                                                       string `json:",omitempty"`
}

func preset(mode string, duration time.Duration) (workload, error) {
	switch mode {
	case "quick":
		return workload{mode, 8, 10, 60, 128, 10240, 3, 10, 1000, "", ""}, nil
	case "full":
		return workload{mode, 100, 100, 300, 2048, 102400, 5, 200, 20000, "", ""}, nil
	case "soak":
		if duration < time.Second || duration > 24*time.Hour {
			return workload{}, fmt.Errorf("soak duration must be 1s to 24h")
		}
		// ui.Tester otherwise retains every Remake for the entire soak.
		return workload{Mode: mode, Turns: 32, Switches: 100, Duration: duration.String(), BuildTags: "mygo_noinspector"}, nil
	default:
		return workload{}, fmt.Errorf("unknown mode %q (quick, full or soak)", mode)
	}
}

func (w workload) env() []string {
	return []string{
		"SAILRY_TELEMETRY=off", "DO_NOT_TRACK=1", "SAILRY_PPROF=", "SAILRY_MEMORY_STRESS=", "SAILRY_CHILD_TABS=", "SAILRY_CHILD_PASSES=", "SAILRY_CHILD_ROUNDS=",
		"SAILRY_PERF=" + w.Mode, "SAILRY_PERF_DURATION=" + w.Duration,
		fmt.Sprintf("SAILRY_PERF_TURNS=%d", w.Turns), fmt.Sprintf("SAILRY_PERF_SWITCHES=%d", w.Switches),
		fmt.Sprintf("SAILRY_PERF_FRAMES=%d", w.Frames), fmt.Sprintf("SAILRY_PERF_RECORDS=%d", w.Records),
		fmt.Sprintf("SAILRY_PERF_PAYLOAD_BYTES=%d", w.Payload), fmt.Sprintf("SAILRY_PERF_REPEATS=%d", w.Repeats),
		fmt.Sprintf("SAILRY_PERF_FILES=%d", w.Files), fmt.Sprintf("SAILRY_PERF_TREE=%d", w.Tree),
	}
}

type scenario struct {
	Name, Pkg string
	Tests     []string
	Required  map[string]int
}

func (w workload) suite() []scenario {
	lifecycle := scenario{"sessions", live, []string{"TestPerfSessionLifecycle"}, map[string]int{
		"cold_open_ms": 1, "switch_ms": w.Switches, "frame_ms": w.Switches + 1,
		"requests_per_switch": w.Switches, "heap_growth_bytes": 1, "goroutine_growth_count": 1,
		"gc_count": 1, "gc_pause_ms": 1, "idle_alloc_bytes_per_sec": 1,
	}}
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		lifecycle.Required["idle_cpu_percent"] = 1
	}
	if w.Mode == "soak" {
		lifecycle.Required["sampled_heap_peak_bytes"] = 1
		lifecycle.Required["sampled_goroutine_peak_count"] = 1
		lifecycle.Required["switch_ms"] = 1
		lifecycle.Required["requests_per_switch"] = 1
		lifecycle.Required["frame_ms"] = 2
	}
	lifecycle.Required["visible_frame_ms"] = lifecycle.Required["frame_ms"]
	if w.Mode == "soak" {
		return []scenario{lifecycle}
	}
	// Every 30 updates include a scroll, two switches, and a return to the tail.
	cycles := w.Frames / 30
	cases := []scenario{
		lifecycle,
		{"streaming", harness + "desktop/conversation", []string{"TestPerfStreamingFrames"}, map[string]int{
			"stream_frame_ms": w.Frames, "stream_alloc_bytes_per_frame": w.Frames,
			"steady_alloc_bytes": w.Frames - 4*cycles, "steady_update_ms": w.Frames - 4*cycles,
			"switch_alloc_bytes": 2 * cycles, "switch_update_ms": 2 * cycles, "peak_alloc_bytes": 1,
		}},
		{"history", harness + "node/store", []string{"TestPerfAgentHistory"}, map[string]int{"history_load_ms": w.Repeats, "history_alloc_bytes": w.Repeats, "history_snapshot_ms": w.Repeats, "history_extend_ms": w.Repeats}},
		{"git_tree", "./modules/code/git/service", []string{"TestPerfGitWorktree"}, map[string]int{"git_status_ms": w.Repeats, "git_diff_ms": w.Repeats}},
		{"git_review", gitUI, []string{"TestPerfGitReview"}, map[string]int{"git_review_ms": w.Switches}},
		{"git_recovery", gitUI, []string{"TestInspectionFailureEndsBothLoaders", "TestRefreshSupersedesInFlightGitReads", "TestOpenPanelSwitchesToTurnReviewWhileInspecting", "TestTurnReviewWithoutRepository"}, nil},
		{"navigation", live, []string{"TestWorkspaceTurnReview", "TestWorkspaceHunkReads", "TestConversationFeedSlowOpeningHistory"}, nil},
	}
	if w.Mode == "full" {
		cases = append(cases,
			scenario{"restart", live, []string{"TestLiveRealNodeColdRestartPreservesTranscript"}, nil},
			scenario{"child_tabs", live, []string{"TestChildPanelStress"}, nil},
			scenario{"attachments", live, []string{"TestDocumentImageMemoryStress", "TestCrossArtifactReopen"}, nil},
			scenario{"bots", "./internal/assembly/codehost", []string{"TestSimulationMultiBotParallelProjectMention", "TestSimulationRealProviderCancelAndColdRestart", "TestBotWorkflowSimulationPreReviewReworkAcceptAndFailureIsolation", "TestProjectTaskSimulationModelPermissionSwitchSteerAndHandoff"}, nil},
		)
	}
	return cases
}
