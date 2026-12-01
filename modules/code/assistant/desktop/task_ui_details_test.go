package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func TestAssistantReadOnlyKeepsContentPosition(t *testing.T) {
	cat := i18n.New(Locales)
	task := boardTask{item: service.Item{ID: 1, Title: "Review", Status: service.Cancelled}}
	for _, tc := range []struct {
		name, group string
		render      func(*ui.Context, screen)
	}{
		{"page", "Conversation", func(c *ui.Context, s screen) {
			renderBody(c, s, screenActions{}, func(c *ui.Context) {
				ui.Box(c.Key("content")).Role(ui.RoleGroup).Label("Conversation").Fill()
			})
		}},
		{"task", cat.In("en", "assistant_status_cancelled"), func(c *ui.Context, s screen) {
			renderTaskMain(c, taskUIOf(c), task, s, taskActions{}, paneState{connected: true}, nil, 0)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := screen{CanWrite: true}
			tester := ui.NewTester(func(c *ui.Context) {
				i18n.Bind(c, cat)
				theme.Apply(c, "", theme.Light)
				ui.Column(c).Fill().Children(func() { tc.render(c, s) })
			}, 480, 600)
			tester.SetLocale("en")
			contentTop := func() float32 {
				t.Helper()
				tester.Frame()
				group, ok := tester.AccessByRole(ui.RoleGroup, tc.group)
				if !ok || group.Bounds.H <= 0 {
					t.Fatalf("missing %q in %q", tc.group, tester.Texts())
				}
				return group.Bounds.Y
			}
			writable := contentTop()
			s.ReadOnly, s.CanWrite = true, false
			if got := contentTop(); got != writable {
				t.Fatalf("read-only content starts at %v, writable at %v", got, writable)
			}
		})
	}
}

func TestTaskCanDeliverManually(t *testing.T) {
	cases := []struct {
		name  string
		owner string
		want  bool
	}{
		{name: "unassigned", owner: "", want: true},
		{name: "human", owner: taskOwnerHuman, want: true},
		{name: "role", owner: "role:coder", want: false},
		{name: "team", owner: "team:eng", want: false},
		{name: "model", owner: service.OwnerModel, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := taskCanDeliverManually(service.Item{Owner: tc.owner})
			if got != tc.want {
				t.Fatalf("taskCanDeliverManually(owner=%q) = %v, want %v", tc.owner, got, tc.want)
			}
		})
	}
}
