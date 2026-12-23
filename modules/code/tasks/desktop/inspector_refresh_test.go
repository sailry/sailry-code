package desktop

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop/bot"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	sdkproto "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestInspectorRetainsIndependentTaskSections(t *testing.T) {
	b, _ := boardViewFor(nil)
	key := "role:" + protocol.RoleID{1}.String()
	session := protocol.SessionID{1}
	b.state.Items = []service.Item{{ID: 1, Title: "First task", Status: service.Todo, Assignment: session, WorkExecutor: key, Owner: key}}
	b.state.Sources = []service.ProjectSource{{ID: "a", Name: "Feed", SubscriptionContact: key, Kind: service.SourceKindRSSFeed, Enabled: true}}
	pid := protocol.ProjectID{1}
	b.state.TriageItems = []service.TriageItem{{ID: 2, Project: pid, Title: "Original issue", Status: service.TriageOpen, SubscriptionContact: key}}
	snap := &sdkproto.Snapshot{Projects: []protocol.Project{{ID: pid, Name: "Before"}}, Sessions: []protocol.Session{{ID: session}}}
	services := view.Services{Snapshot: func(protocol.NodeID) (*sdkproto.Snapshot, bool) { return snap, true }}
	host := ui.NewSignal(0)
	catalog := i18n.New(Locales)
	write := ui.NewSignal(true)
	var bodies, actions [3]int
	var source *sourcesDialogState
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Light)
		source = sourcesDialogOf(c)
		sections := ui.NewMemoFunc(func() []bot.InspectorSection {
			sc := bot.SlotContext{CanWrite: write.Get(), Contact: bot.ContactView{Key: key}, Services: services,
				ObserveInspector: func() { host.Get() }}
			return b.buildInspectorSections(c, sc)
		}, nil)
		ui.Column().Style(style.Width(style.Fill)).Children(func() {
			for i := range 3 {
				ui.Column().Key(i).Style(style.Width(style.Fill)).Children(func() {
					ui.DynamicOn(func() string { return sections.Get()[i].ActionsKey }, func(key string) {
						if key == "" {
							t.Errorf("missing action key for %d", i)
						}
						section := sections.Peek()[i]
						actions[i]++
						ui.Dynamic(func() { section.Actions(c, nil) })
					})
					ui.DynamicOn(func() string { return sections.Get()[i].BodyKey }, func(key string) {
						if key == "" {
							t.Errorf("missing body key for %d", i)
						}
						section := sections.Peek()[i]
						bodies[i]++
						ui.Dynamic(func() { section.Render(c, nil) })
					})
				})
			}
		})
	}, 440, 900)
	defer tt.Close()
	tt.SetLocale("en")
	tt.Frame()
	button := func(label string) ui.AccessInfo {
		t.Helper()
		v, ok := tt.AccessByRole(ui.RoleButton, label)
		if !ok {
			t.Fatalf("missing %s: %v", label, tt.Texts())
		}
		return v
	}
	publish := func() {
		b.contacts = contactTaskIndex{}
		b.invalidate()
		tt.Frame()
		tt.Frame()
	}
	if !tt.HasText("#T-1  First task") || !tt.HasText("Feed") || !tt.HasText("Original issue") {
		t.Fatal(tt.Texts())
	}
	checkHost := func(n, want int) {
		t.Helper()
		before := len(tt.Remakes())
		host.Set(n)
		tt.Frame()
		rows := 0
		for _, r := range tt.Remakes()[before:] {
			if r.Remade() && strings.Contains(r.At, "inspector_rows.go:") {
				rows++
			}
		}
		if rows != want {
			t.Fatalf("host update replaced %d rows, expected %d: %v", rows, want, tt.Remakes()[before:])
		}
	}
	checkHost(1, 0)
	snap.Sessions[0].Activity.Queued = 1
	checkHost(2, 1)
	checkHost(3, 0)
	snap.Projects[0].Name = "Renamed project"
	checkHost(4, 1)
	tt.Frame()
	if !tt.HasText("Renamed project") || tt.HasText("Before") {
		t.Fatalf("host-only project rename did not reach feedback: %v", tt.Texts())
	}
	pressed := button("Feed").Bounds.Center()
	tt.Press(pressed, 0)
	tt.Frame()
	b.state.Items[0].Status = service.Failed
	b.state.Items[0].Title = "Changed task"
	b.state.TriageItems[0].Title = "Updated issue"
	b.state.Sources[0].Instructions = "Latest instructions"
	b.state.Sources[0].Revision = 5
	publish()
	if !tt.HasText("#T-1  Changed task") || !tt.HasText(catalog.In("en", "tasks_failed")) || !tt.HasText("Updated issue") {
		t.Fatalf("lost same-count task or feedback update: %v", tt.Texts())
	}
	tt.Release(pressed)
	tt.Frame()
	if !source.open || source.expectedRev != 5 || source.instructions != "Latest instructions" {
		t.Fatal("source press was lost or opened an old configuration")
	}
	b.state.Sources[0].Enabled = false
	b.state.Sources[0].Name = "Renamed feed"
	publish()
	if !tt.HasText("Renamed feed") || !tt.HasText(catalog.In("en", "tasks_paused")) {
		t.Fatalf("source label or state is stale: %v", tt.Texts())
	}
	if bodies != [3]int{1, 1, 1} || actions != [3]int{1, 1, 1} {
		t.Fatalf("same-count changes replaced section slots: %v %v", bodies, actions)
	}
	write.Set(false)
	tt.Frame()
	if !button(catalog.In("en", "tasks_subscription_add")).Disabled || actions != [3]int{1, 2, 1} || bodies[2] != 1 {
		t.Fatalf("access update missed Add or remounted unrelated slots: %v %v", bodies, actions)
	}
	b.state.Items[0].Status = service.Done
	publish()
	if !tt.HasText(catalog.In("en", "tasks_empty")) || !tt.HasText(catalog.In("en", "tasks_done")) || actions != [3]int{2, 2, 1} {
		t.Fatalf("active-count hint did not follow completion: %v %v", actions, tt.Texts())
	}
	if len(tt.OwnedWrites())+len(tt.Untracked())+len(tt.StaticEffects())+len(tt.DisposedMemos()) != 0 {
		t.Fatalf("unexpected diagnostics: owned=%v untracked=%v static=%v disposed=%v", tt.OwnedWrites(), tt.Untracked(), tt.StaticEffects(), tt.DisposedMemos())
	}
}

func TestGroupInspectorOpensSentrySource(t *testing.T) {
	b, _ := boardViewFor(nil)
	b.fetching = true
	b.services = storeBackedTestServices(service.NewStore(t.TempDir()))
	b.services.Async = nil
	key := "team:" + protocol.TeamID{1}.String()
	const name = "sailry/sailry-harness"
	b.state.Sources = []service.ProjectSource{{ID: "sentry", Kind: service.SourceKindSentryProject, Name: name, SubscriptionContact: key, SentryOrg: "sailry", SentryProject: "sailry-harness", Enabled: true}}
	cat := i18n.New(Locales)
	var draft *sourcesDialogState
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		sc := bot.SlotContext{CanWrite: true, Contact: bot.ContactView{Key: key, Kind: "group"}}
		ui.Dynamic(func() {
			for _, section := range b.buildInspectorSections(c, sc) {
				if section.ID == "subscriptions" {
					section.Render(c, nil)
				}
			}
		})
		renderSourcesDialog(c, b)
		draft = sourcesDialogOf(c)
	}, 920, 820)
	defer tt.Close()
	tt.SetLocale("zh-CN")
	tt.Frame()
	if err := tt.Click(name); err != nil {
		t.Fatalf("source: %v %q", err, tt.Texts())
	}
	tt.Frame()
	if !draft.open || draft.kind != service.SourceKindSentryProject || !tt.HasText(cat.In("zh-CN", "tasks_handling")) {
		t.Fatalf("missing Sentry editor: %q", tt.Texts())
	}
	if reads := tt.Untracked(); len(reads) > 0 {
		t.Fatalf("untracked reads: %v", reads)
	}
}
