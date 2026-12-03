package desktop

import (
	"testing"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestFilterBossTaskTimelineIncludesKeyLifecycleMilestones(t *testing.T) {
	records := []service.TaskRecord{
		{ItemID: 20, Revision: 1, At: 100, Kind: service.RecordNodeWork, Status: service.Todo, PreviousStatus: service.Todo, WorkState: protocol.ProjectTaskWorkQueued},
		{ItemID: 20, Revision: 2, At: 200, Kind: service.RecordNodeWork, Status: service.InProgress, PreviousStatus: service.Todo, WorkState: protocol.ProjectTaskWorkInProgress},
		{ItemID: 20, Revision: 3, At: 250, Kind: service.RecordNodeWork, Status: service.InProgress, PreviousStatus: service.InProgress, WorkState: protocol.ProjectTaskWorkInProgress, Text: "routine progress"},
		{ItemID: 20, Revision: 4, At: 300, Kind: service.RecordNodeWork, Status: service.InReview, PreviousStatus: service.InProgress, WorkState: protocol.ProjectTaskWorkSubmitted, Text: "round 1 delivery"},
		{ItemID: 20, Revision: 5, At: 400, Kind: service.RecordReturned, Status: service.InProgress, Text: "please verify"},
		{ItemID: 20, Revision: 6, At: 500, Kind: service.RecordNodeWork, Status: service.InReview, PreviousStatus: service.InProgress, WorkState: protocol.ProjectTaskWorkSubmitted, Text: "round 2 delivery"},
		{ItemID: 20, Revision: 7, At: 600, Kind: service.RecordNeedsInput, Status: service.InProgress, Text: "authorize upstream harness edit?"},
		{ItemID: 20, Revision: 8, At: 700, Kind: service.RecordInputAnswered, Status: service.InProgress, Text: "approved, edit local harness checkout"},
		{ItemID: 20, Revision: 9, At: 800, Kind: service.RecordEdited, Status: service.InProgress, Text: "legacy waiting prompt"},
		{ItemID: 20, Revision: 10, At: 850, Kind: service.RecordEdited, Status: service.InProgress, Text: ""},
	}

	got := filterBossTaskTimeline(records)
	wantRevs := []uint64{9, 8, 7, 6, 5, 4, 2}
	if len(got) != len(wantRevs) {
		t.Fatalf("filtered len = %d (%+v), want %d", len(got), got, len(wantRevs))
	}
	for i, want := range wantRevs {
		if got[i].Revision != want {
			t.Fatalf("got[%d].Revision = %d, want %d (all=%+v)", i, got[i].Revision, want, got)
		}
	}
}

func TestFilterBossTaskTimelineDeduplicatesRedundantConsecutiveMilestones(t *testing.T) {
	records := []service.TaskRecord{
		{ItemID: 20, Revision: 1, At: 100, Kind: service.RecordCreated, Status: service.Todo},
		{ItemID: 20, Revision: 2, At: 200, Kind: service.RecordNodeWork, Status: service.InReview, WorkState: protocol.ProjectTaskWorkSubmitted},
		{ItemID: 20, Revision: 3, At: 201, Kind: service.RecordDelivered, Status: service.InReview},
		{ItemID: 20, Revision: 4, At: 202, Kind: service.RecordMoved, Status: service.InReview},
		{ItemID: 20, Revision: 5, At: 300, Kind: service.RecordNeedsInput, Status: service.InProgress, Text: "confirm?"},
		{ItemID: 20, Revision: 6, At: 301, Kind: service.RecordEdited, Status: service.InProgress, Text: "confirm?"},
		{ItemID: 20, Revision: 7, At: 400, Kind: service.RecordAccepted, Status: service.Done},
		{ItemID: 20, Revision: 8, At: 401, Kind: service.RecordMoved, Status: service.Done},
	}

	got := filterBossTaskTimeline(records)
	if len(got) != 4 {
		t.Fatalf("filtered len = %d (%+v), want 4 (accepted, needs_input, delivered, created)", len(got), got)
	}
	if got[0].Kind != service.RecordAccepted || got[1].Text != "confirm?" || got[3].Kind != service.RecordCreated {
		t.Fatalf("unexpected deduplicated timeline: %+v", got)
	}
}

func TestCleanTimelineNoteStripsMarkdownAndShortensSHAs(t *testing.T) {
	raw := "[#T-20](sailry-task://20) 的候选 `6c9bd051dd8a19906b41b7c0b842556a7f547a2a` 依赖 **本地** `d37cafcf`\n第二行"
	got := cleanTimelineNote(raw)
	want := "#T-20 的候选 6c9bd05 依赖 本地 d37cafcf 第二行"
	if got != want {
		t.Fatalf("cleanTimelineNote = %q, want %q", got, want)
	}
}
