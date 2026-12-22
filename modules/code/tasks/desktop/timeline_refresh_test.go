package desktop

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	sdkproto "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestTimelineRetainsGroupsAcrossUnrelatedPublications(t *testing.T) {
	b, router := boardViewFor(nil)
	key, other := "role:"+protocol.RoleID{1}.String(), "role:"+protocol.RoleID{2}.String()
	for i := range 20 {
		b.state.Items = append(b.state.Items, service.Item{ID: uint64(i + 1), Title: fmt.Sprintf("Visible %d", i+1), WorkExecutor: key, Owner: key, Status: service.Todo})
	}
	b.state.Items = append(b.state.Items, service.Item{ID: 21, Title: "Hidden", WorkExecutor: other, Owner: other, Status: service.Todo})
	project := protocol.ProjectID{1}
	b.state.Items[19].Project = project
	snapshot := &sdkproto.Snapshot{Projects: []protocol.Project{{ID: project, Name: "Initial project"}}}
	b.services.Snapshot = func(protocol.NodeID) (*sdkproto.Snapshot, bool) { return snapshot, true }
	catalog := i18n.New(Locales)
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Light)
		ui.Dynamic(func() { renderTimelinePanel(c, b, router, key, timelineFilterAll) })
	}, 440, 900)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.Frame()
	tt.Frame()
	publish := func() {
		b.contacts = contactTaskIndex{}
		b.invalidate()
		tt.Frame()
		tt.Frame()
	}
	if !tt.HasText("Visible 20") || tt.HasText("Hidden") {
		t.Fatalf("wrong contact tasks: %v", tt.Texts())
	}
	before := tt.Stats().Made
	b.state.Items[20].Title = "Other task changed"
	publish()
	if made := tt.Stats().Made - before; made != 0 {
		t.Errorf("unrelated contact rebuilt %d nodes", made)
	}
	snapshot.Projects[0].Name = "Renamed project"
	publish()
	if !tt.HasText("Renamed project") || tt.HasText("Initial project") {
		t.Fatal("host-only project rename did not reach the timeline")
	}
	b.state.Items[19].Title = "New title"
	publish()
	if !tt.HasText("New title") {
		t.Fatalf("timeline did not update: %v", tt.Texts())
	}
}
