package desktop

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestTimelineLateSubmissionAfterOwnerDecision(t *testing.T) {
	for _, status := range []service.Status{service.InProgress, service.Todo} {
		t.Run(string(status), func(t *testing.T) {
			store := service.NewStore(t.TempDir())
			node := protocol.NodeID{1}
			work := protocol.ProjectTaskWork{
				ID: protocol.RequestID{1}, Project: protocol.ProjectID{2}, Session: new(protocol.SessionID{3}),
				Role: &protocol.RoleReference{ID: [16]byte{4}, Revision: 1}, Title: "Verify results", Message: "Check the tests",
				State: protocol.ProjectTaskWorkInProgress, Revision: 1, CreatedAt: 100, UpdatedAt: 110,
			}
			if _, _, _, err := store.ImportNodeWorkDetailed(node, work); err != nil {
				t.Fatal(err)
			}
			work.Revision++
			work.UpdatedAt++
			work.State, work.Detail = protocol.ProjectTaskWorkSubmitted, "Initial delivery"
			_, item, effect, err := store.ImportNodeWorkDetailed(node, work)
			if err != nil || !effect.AppliedDelivery || item.Status != service.InReview {
				t.Fatalf("initial submission: status=%s effect=%+v err=%v", item.Status, effect, err)
			}
			if status == service.Todo {
				if item, err = store.Accept(item.ID, item.Revision, "Verified"); err == nil {
					item, err = store.Move(item.ID, item.Revision, status)
				}
			} else {
				item, err = store.Return(item.ID, item.Revision, "Revise the tests")
			}
			if err != nil {
				t.Fatal(err)
			}
			work.Revision++
			work.UpdatedAt++
			work.Detail = "Late report from prior run"
			_, after, effect, err := store.ImportNodeWorkDetailed(node, work)
			if err != nil || after.Status != status || after.Delivery != item.Delivery || effect.AppliedDelivery || effect.AppliedLateDelivery {
				t.Fatalf("late submission: status=%s delivery=%q effect=%+v err=%v", after.Status, after.Delivery, effect, err)
			}
			records, err := store.History(item.ID)
			if err != nil || len(records) < 3 {
				t.Fatalf("history: %v, %v", records, err)
			}
			cat := i18n.New(Locales)
			tt := ui.NewTester(func(c *ui.Context) {
				i18n.Bind(c, cat)
				theme.Apply(c, "", theme.Dark)
				pal := theme.Of(c)
				for _, rec := range records {
					if rec.WorkState != protocol.ProjectTaskWorkSubmitted {
						continue
					}
					icon, tone := taskRecordVisual(pal, rec)
					if rec.Text == work.Detail && (icon != icons.Terminal || tone != pal.MutedForeground) {
						t.Error("late report must have a neutral execution marker")
					}
					if rec.Text == "Initial delivery" && (icon != icons.Check || tone != pal.Success) {
						t.Error("applied delivery lost its success marker")
					}
				}
				renderTaskActivity(c, nil, records)
			}, 460, 900)
			tt.SetLocale("en")
			tt.Frame()
			texts := tt.Texts()
			last := -1
			for _, want := range []string{"Moved to In review", "Initial delivery", "Submission received", work.Detail} {
				idx := slices.Index(texts, want)
				if idx <= last {
					t.Fatalf("missing or out of order %q: %v", want, texts)
				}
				last = idx
			}
			if !tt.HasText(kit.FormatTimestampMs(work.UpdatedAt)) || tt.HasText("Delivered") {
				t.Fatalf("unexpected submission timestamp or delivery claim: %v", texts)
			}
		})
	}
}

func TestTimelineStartIntentAndOwnerLabels(t *testing.T) {
	store := service.NewStore(t.TempDir())
	draft := service.Draft{Node: protocol.NodeID{1}, Project: protocol.ProjectID{2}, Title: "Check start", Owner: "role:first"}
	item, err := store.Create(draft)
	if err != nil {
		t.Fatal(err)
	}
	if item, err = store.MoveOwned(item.ID, item.Revision, service.Todo, "role:second"); err != nil {
		t.Fatal(err)
	}
	if item, err = store.MoveOwned(item.ID, item.Revision, service.Todo, ""); err != nil {
		t.Fatal(err)
	}
	work := protocol.RequestID{5}
	role := &protocol.RoleReference{ID: [16]byte{6}, Revision: 1}
	draft.Owner = "role:" + role.ID.String()
	req := protocol.NewRequest(draft.Node, protocol.Command{Kind: "start_project_task", Data: &protocol.StartProjectTaskInput{
		Task: &work, Project: draft.Project, Message: "Check the tests", Role: role,
	}})
	if _, err := store.BeginStart(item.ID, item.Revision, draft, work, req); err != nil {
		t.Fatal(err)
	}
	records, err := store.History(item.ID)
	if err != nil || len(records) != 4 {
		t.Fatalf("history: %v, %v", records, err)
	}
	cat := i18n.New(Locales)
	for _, tc := range []struct {
		locale, assigned, cleared, requested, started, moved string
	}{
		{"en", "Assigned to role:second", "Assignee cleared", "Run requested", "Run started", "Moved to To do"},
		{"zh-CN", "负责人变更为 role:second", "已清除负责人", "已请求启动", "开始执行", "移至「待办」"},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			var confirmedStart string
			tt := ui.NewTester(func(c *ui.Context) {
				i18n.Bind(c, cat)
				theme.Apply(c, "", theme.Dark)
				renderTaskActivity(c, nil, records)
				confirmedStart = taskRecordTitle(c, service.TaskRecord{Kind: service.RecordExecutionEvent, State: service.ExecutionStarted}, nil)
			}, 460, 800)
			tt.SetLocale(tc.locale)
			tt.Frame()
			if confirmedStart != tc.started {
				t.Errorf("confirmed start = %q, want %q", confirmedStart, tc.started)
			}
			for _, want := range []string{tc.assigned, tc.cleared, tc.requested} {
				if !tt.HasText(want) {
					t.Errorf("missing %q: %v", want, tt.Texts())
				}
			}
			if tt.HasText(tc.started) || tt.HasText(tc.moved) {
				t.Errorf("timeline claims a start or column move: %v", tt.Texts())
			}
		})
	}
}
