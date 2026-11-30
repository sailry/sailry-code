package desktop

import (
	"slices"
	"testing"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestParseTaskBlockIDs(t *testing.T) {
	got := parseTaskBlockIDs("T-2\n#T-5, 8\nt-2\ninvalid\n0\n#12")
	want := []uint64{2, 5, 8, 12}
	if !slices.Equal(got, want) {
		t.Fatalf("parseTaskBlockIDs = %v, want %v", got, want)
	}
}

func TestParseTaskSchemeID(t *testing.T) {
	cases := []struct {
		url  string
		want uint64
		ok   bool
	}{
		{"sailry-task://2", 2, true},
		{"sailry-task://T-12", 12, true},
		{"sailry-task://#T-7", 7, true},
		{"https://example.com/2", 0, false},
		{"sailry-task://abc", 0, false},
		{"sailry-task://0", 0, false},
	}
	for _, tc := range cases {
		got, ok := parseTaskSchemeID(tc.url)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("parseTaskSchemeID(%q) = (%d, %v), want (%d, %v)", tc.url, got, ok, tc.want, tc.ok)
		}
	}
}

func TestTaskEntityReferenceItemsOrderAndPayload(t *testing.T) {
	node := protocol.NodeID{1}
	proj := protocol.ProjectID{2}
	items := []service.Item{
		{ID: 1, Node: node, Project: proj, Title: "Done item", Status: service.Done, UpdatedAt: 100},
		{ID: 2, Node: node, Project: proj, Title: "Needs reply item", Status: service.InProgress, NeedsInput: "Choose A or B", UpdatedAt: 50},
		{ID: 3, Node: node, Project: proj, Title: "Active item", Status: service.InProgress, UpdatedAt: 80},
		{ID: 4, Node: node, Project: proj, Title: "Cancelled item", Status: service.Cancelled, UpdatedAt: 200},
		{ID: 5, Node: node, Project: proj, Title: "Review item", Status: service.InReview, UpdatedAt: 90},
	}
	got := taskEntityReferenceItems(items, node, func(protocol.ProjectID) string { return "Harbor API" })
	wantIDs := []string{"2", "3", "5", "1", "4"}
	if len(got) != len(wantIDs) {
		t.Fatalf("len(got) = %d, want %d", len(got), len(wantIDs))
	}
	for i, id := range wantIDs {
		if got[i].ID != id || got[i].Type != "task" || got[i].Badge != "Harbor API" {
			t.Fatalf("item[%d] = %+v, want ID=%s", i, got[i], id)
		}
	}
}
