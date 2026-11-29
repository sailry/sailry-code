package desktop

import (
	"slices"
	"testing"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestDigestDialogPreservesTimezoneAndRoundTripsWeekdays(t *testing.T) {
	f := digestDialogState{
		days:     [7]bool{},
		hour:     9,
		minute:   30,
		timezone: "Asia/Tokyo",
	}
	cfg := f.buildConfig()
	if cfg.Enabled || cfg.Timezone != "Asia/Tokyo" || len(cfg.Weekdays) != 0 {
		t.Fatalf("off digest config mismatch: %+v", cfg)
	}
	f.days = [7]bool{true, false, true, false, true, false, false}
	f.timezone = "  UTC  "
	cfg = f.buildConfig()
	if !cfg.Enabled || !slices.Equal(cfg.Weekdays, []int{1, 3, 5}) || cfg.Timezone != "UTC" {
		t.Fatalf("custom weekday digest config mismatch: %+v", cfg)
	}
	f.days = [7]bool{true, true, true, true, true, true, true}
	cfg = f.buildConfig()
	if !cfg.Enabled || len(cfg.Weekdays) != 7 || cfg.Timezone != "UTC" {
		t.Fatalf("daily digest config mismatch: %+v", cfg)
	}
}

func TestMinutesUIStateClearEntryPrunesMaps(t *testing.T) {
	st := minutesUIState{}
	entry := service.MeetingMinutes{
		ID:      7,
		Session: protocol.SessionID{1},
		Todos:   []service.ProposedTodo{{ID: 1, Title: "First"}, {ID: 2, Title: "Second"}},
	}
	picked := st.ensureInitialized(entry)
	if !picked[1] || !picked[2] {
		t.Fatalf("expected all todos selected by default: %+v", picked)
	}
	st.defaultProject[entry.ID] = "proj-1"
	st.clearEntry(entry.ID)
	if st.initialized[entry.ID] || len(st.selectedTodos) != 0 || len(st.defaultProject) != 0 {
		t.Fatalf("clearEntry did not prune maps: init=%v sel=%v proj=%v", st.initialized, st.selectedTodos, st.defaultProject)
	}
}
