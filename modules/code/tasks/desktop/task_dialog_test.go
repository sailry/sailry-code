package desktop

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	sdkproto "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestTaskDialogProperties(t *testing.T) {
	for _, width := range []int{960, 640, 320} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			b, _ := boardViewFor(nil)
			project, role := protocol.ProjectID{1}, protocol.RoleID{2}
			b.services = view.Services{Node: protocol.NodeID{1}, Snapshot: func(protocol.NodeID) (*sdkproto.Snapshot, bool) {
				return &sdkproto.Snapshot{Projects: []protocol.Project{{ID: project, Name: "Harbor"}}, Roles: []protocol.RoleProfile{{ID: role, Name: "Alex"}}}, true
			}}
			item := service.Item{ID: 3, Title: "Limit booking requests by client", Description: "Limit writes only", AcceptanceCriteria: service.Criteria("Keep reads unchanged\nAllow plan limits\nKeep latency low"), Status: service.Todo, Owner: "role:" + role.String(), Project: project, UpdatedAt: time.Now().UnixMilli()}
			var err error
			item.ExternalRefs, err = item.ExternalRefs.Upsert(protocol.ExternalRef{Provider: "github", Kind: "issue", ID: "142", Key: "harbor-api#142", URL: "https://example.invalid/harbor-api/issues/142"})
			if err != nil {
				t.Fatal(err)
			}
			b.state.Items = []service.Item{item}
			b.records[3] = &taskRecordCache{loaded: true}
			v := &intakeWindow{b: b, modal: 3}
			cat := i18n.New(Locales)
			tt := ui.NewTesterWith(func() { c := ui.Current(); i18n.Bind(c, cat); theme.Apply(c, "", theme.Dark); v.renderTaskDialog(c) }, float32(width), float32(820), ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
			t.Cleanup(tt.Close)
			tt.SetLocale("en")
			frame := func() { tt.Frame(); tt.Advance(time.Second); tt.Frame(); tt.Frame() }
			frame()
			bounds := func(role ui.AccessRole, name string) ui.Rect {
				t.Helper()
				n, ok := tt.AccessByRole(role, name)
				if !ok || n.Offscreen || n.Bounds.W <= 0 || n.Bounds.H <= 0 {
					t.Fatalf("missing or clipped %q: %+v", name, n)
				}
				return n.Bounds
			}
			dialog := bounds(ui.RoleDialog, "Task details")
			title := bounds(ui.RoleText, item.Title)
			owner := bounds(ui.RoleText, "Owner")
			link := bounds(ui.RoleButton, "harbor-api#142")
			description := bounds(ui.RoleText, item.Description)
			criteria := bounds(ui.RoleList, "Acceptance criteria 3")
			for _, label := range []string{"Alex", "Harbor", "Updated", "#T-3"} {
				bounds(ui.RoleText, label)
			}
			if title.Y >= description.Y || description.Y >= criteria.Y || link.Y+link.H > dialog.Y+dialog.H-12 || criteria.Y+criteria.H > dialog.Y+dialog.H-12 {
				t.Fatalf("wrong reading order or bottom padding: %v %v %v %v %v", dialog, title, description, criteria, link)
			}
			if width == 960 {
				if owner.X < title.X+title.W || owner.Y != title.Y || dialog.W != taskDialogWidth || dialog.H >= 340 {
					t.Fatalf("expected compact split layout: %v %v %v", dialog, title, owner)
				}
			} else if owner.Y < criteria.Y+criteria.H || dialog.X < 23 {
				t.Fatalf("expected stacked layout: %v %v %v", dialog, owner, criteria)
			}
			if width == 640 {
				// Resize the same mounted dialog across both property layouts.
				tt.Resize(960, 820)
				frame()
				wideTitle := bounds(ui.RoleText, item.Title)
				if wideOwner := bounds(ui.RoleText, "Owner"); wideOwner.X < wideTitle.X+wideTitle.W || wideOwner.Y != wideTitle.Y {
					t.Fatalf("resize did not split the properties: %v %v", wideTitle, wideOwner)
				}
				tt.Resize(320, 820)
				frame()
				if bounds(ui.RoleText, "Project").Y <= bounds(ui.RoleText, "Owner").Y {
					t.Fatal("narrow resize did not stack property fields")
				}
			}
			if width != 960 {
				return
			}
			b.records[3].records = []service.TaskRecord{{ItemID: 3, Kind: service.RecordCreated}}
			b.changed(boardChange{kind: "history", item: 3})
			frame()
			if activity, ok := tt.AccessByRole(ui.RoleButton, "Activity"); !ok || activity.Expanded {
				t.Fatal("activity should start collapsed")
			}
			if err := tt.Click("Activity"); err != nil {
				t.Fatal(err)
			}
			frame()
			bounds(ui.RoleList, "Activity")
			item.Title = strings.Repeat("Verify the limits on booking requests ", 8) + "again"
			item.Description = "Original request"
			item.Delivery = "Updated the per-client limiter"
			item.Branch = "feature/booking-limits"
			item.Status = service.InReview
			item.ExternalRefs, err = item.ExternalRefs.Upsert(protocol.ExternalRef{Provider: "github", Kind: "issue", ID: "143", Key: "harbor-api#143", URL: "https://example.invalid/harbor-api/issues/143"})
			if err != nil {
				t.Fatal(err)
			}
			b.state.Items[0] = item
			b.invalidate()
			frame()
			longTitle := bounds(ui.RoleText, item.Title)
			if longTitle.H <= title.H || longTitle.H > title.H*2+1 {
				t.Fatalf("unexpected title wrap: %v", longTitle)
			}
			bounds(ui.RoleText, item.Branch)
			bounds(ui.RoleButton, "harbor-api#143")
			bounds(ui.RoleText, item.Delivery)
			if tt.HasText(item.Description) {
				t.Fatal("background should start closed")
			}
			if err := tt.Click("Task background"); err != nil {
				t.Fatal(err)
			}
			frame()
			bounds(ui.RoleText, item.Description)
		})
	}
}
