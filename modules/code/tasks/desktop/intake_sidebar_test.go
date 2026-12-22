package desktop

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestInboxSidebarRetainsActionsAcrossBoardUpdates(t *testing.T) {
	b, _ := boardViewFor(nil)
	app := &native.App{Page: intakePageID}
	node := protocol.NodeID{1}
	ctx := view.WithServices(t.Context(), view.Services{Node: node})
	binding := intakePage(b).BindWindow(native.WindowContext{Context: ctx, App: app})
	defer binding.Close()
	catalog := i18n.New(Locales)
	var w *taskWindow
	var actions, badges int
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Light)
		w = mountTaskWindow(c)
		section := ui.NewMemoFunc(func() native.SidebarSection { return binding.SidebarSections(c)[0] }, nil)
		ui.Column().Style(style.Width(style.Fill)).Children(func() {
			ui.DynamicOn(func() string { return section.Get().HeaderActionsKey }, func(key string) {
				if key == "" {
					t.Error("missing header key")
				}
				actions++
				s := section.Peek()
				ui.Dynamic(func() { s.HeaderActions(c, style.Color{}) })
			})
			ui.DynamicOn(func() string { return section.Get().Rows[0].TrailingKey }, func(key string) {
				if key == "" {
					t.Error("missing badge key")
				}
				badges++
				row := section.Peek().Rows[0]
				ui.Dynamic(func() { row.Trailing(c) })
			})
		})
	}, 720, 600)
	defer tt.Close()
	tt.SetLocale("en")
	tt.Frame()
	publish := func() {
		b.intake = nil
		b.invalidate()
		tt.Frame()
		tt.Frame()
	}
	button, ok := tt.AccessByRole(ui.RoleButton, catalog.In("en", sourcesTab))
	if !ok {
		t.Fatal(tt.Texts())
	}
	at := button.Bounds.Center()
	tt.Press(at, 0)
	tt.Frame()
	b.state.TriageItems = []service.TriageItem{{ID: 1, Title: "First issue", Status: service.TriageOpen}}
	publish()
	b.state.TriageItems[0].Title = "Updated issue"
	publish()
	if actions != 1 || badges != 2 || !tt.HasText("1") {
		t.Fatalf("unrelated refresh or stale badge: actions=%d badges=%d text=%v", actions, badges, tt.Texts())
	}
	tt.Release(at)
	tt.Frame()
	tt.Frame()
	if binding.Slots().DetailsLabel != "tasks_queue_settings" || actions != 2 || badges != 2 {
		t.Fatalf("lost click or stale sources selection: actions=%d badges=%d", actions, badges)
	}
	app.Page = ""
	publish()
	if actions != 3 || badges != 2 {
		t.Fatalf("stale page selection: actions=%d badges=%d", actions, badges)
	}
	binding = intakePage(b).BindWindow(native.WindowContext{Context: ctx, App: app})
	defer binding.Close()
	publish()
	tt.ClickAt(at)
	tt.Frame()
	if binding.Slots().DetailsLabel != "tasks_queue_settings" || actions != 4 || badges != 2 {
		t.Fatalf("stale callbacks after window rebind: actions=%d badges=%d", actions, badges)
	}
	w.checks = deliveryChecks{node: node, binding: b.bindingID(), project: service.Charter{Project: protocol.ProjectID{1}}, name: "Selected project", commands: "go test ./..."}
	w.deliveryEditor.bump()
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if !tt.HasText("Selected project") || actions != 4 {
		t.Fatalf("delivery editor did not update independently: actions=%d text=%v", actions, tt.Texts())
	}
	checkSave := func(disabled bool) {
		t.Helper()
		save, ok := tt.AccessByRole(ui.RoleButton, catalog.In("en", "tasks_charter_save"))
		if !ok || save.Disabled != disabled || actions != 4 {
			t.Fatalf("save access: found=%t disabled=%t want=%t actions=%d", ok, save.Disabled, disabled, actions)
		}
	}
	checkSave(true)
	b.fetching = true
	b.attachSlotContext(view.Services{Node: node,
		Prepare: func(cmd protocol.Command) protocol.Request { return protocol.NewRequest(node, cmd) },
		Execute: func(context.Context, protocol.Request) (protocol.Output, error) { return protocol.Output{}, nil },
	}, nil)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	checkSave(false)
	if len(tt.OwnedWrites())+len(tt.Untracked())+len(tt.StaticEffects())+len(tt.DisposedMemos()) != 0 {
		t.Fatalf("unexpected diagnostics: owned=%v untracked=%v static=%v disposed=%v", tt.OwnedWrites(), tt.Untracked(), tt.StaticEffects(), tt.DisposedMemos())
	}
}
