package contacts

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestMemberModelPickerAndRemovalDrawer(t *testing.T) {
	bots := []inbox.Bot{
		{ID: "role:" + first, Name: "One"},
		{ID: "role:" + second, Name: "Two"},
		{ID: "role:" + third, Name: "Three"},
		{ID: "team:group", Name: "Group", Group: true, Members: []string{"role:" + first, "role:" + second, "role:" + third}},
	}
	providers := []obj{
		{"id": "disabled", "enabled": false, "models": []obj{{"id": "hidden"}}},
		{"id": "active", "name": "Active", "enabled": true, "models": []obj{
			{"id": "off", "enabled": false},
			{"id": "m", "display_name": "Studio", "efforts": []any{"high", obj{"budget": 4096}}},
		}},
	}
	v := New(t.Context(), nil, obj{"bot": "team:group", "bots": bots, "providers": providers}, nil, func() { t.Fatal("unexpected dismissal") })
	defer v.Close()
	tt := ui.NewTester(func(c *ui.Context) { ui.Column(c).Fill().Children(func() { v.Draw(c) }) }, 320, 580)
	tap := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("%v: %v", err, tt.Texts())
		}
		tt.Advance(350 * time.Millisecond)
	}
	tt.Scroll(155, 435, 0, 460)
	tt.Advance(350 * time.Millisecond)
	before := v.scroll.Y
	if before <= 0 || v.lead != first {
		t.Fatal("missing scroll range or initial coordinator")
	}
	picker := "Choose model, Three, Follow assistant"
	if action, ok := tt.AccessByRole(ui.RoleButton, picker); !ok || action.Offscreen || action.Bounds.H < 44 {
		t.Fatalf("member model is not fully tappable after scrolling: %+v", action)
	}
	tap(picker)
	if v.NavigationDepth() != 1 || len(v.models) != 1 {
		t.Fatal("model picker did not filter unavailable models")
	}
	tap("4096")
	model := child(v.overrides, third)
	if model["provider"] != "active" || model["model"] != "m" || child(model, "effort")["budget"] != 4096 || v.scroll.Y != before || v.NavigationDepth() != 0 {
		t.Fatalf("selection or scroll position lost: %v, %v -> %v", model, before, v.scroll.Y)
	}
	tap("Choose model, Three, Studio, 4096")
	tap("Back")
	if child(v.overrides, third)["model"] != "m" || v.scroll.Y != before {
		t.Fatal("back reset the member model or the form position")
	}
	tap("Remove")
	if !v.confirm {
		t.Fatal("no confirmation drawer")
	}
	tap("Cancel")
	if v.confirm || v.scroll.Y != before {
		t.Fatal("cancel did not return to the same member")
	}
	tap("Choose model, Three, Studio, 4096")
	tap("Follow assistant")
	if len(v.overrides) != 0 {
		t.Fatal("follow assistant did not clear the override")
	}
}

func TestRemovingCoordinatorKeepsOtherMembers(t *testing.T) {
	v := New(t.Context(), nil, obj{"kind": "team"}, nil, nil)
	defer v.Close()
	v.toggle(first)
	v.toggle(second)
	v.toggle(third)
	v.overrides[third] = obj{"model": "keep"}
	v.toggle(first)
	if v.lead != second || child(v.overrides, third)["model"] != "keep" {
		t.Fatal("removing the coordinator lost a member setting or left the group without a coordinator")
	}
	v.toggle(second)
	v.toggle(third)
	if v.lead != "" || len(v.overrides) != 0 {
		t.Fatal("empty group retained a coordinator or override")
	}
}

func TestReleasedContactWriteCannotBeSentAgain(t *testing.T) {
	v := New(t.Context(), &client{}, obj{"kind": "role"}, nil, nil)
	defer v.Close()
	v.name = "Assistant"
	v.request = "prepared"
	v.fail(&wire.CommandError{Released: true, Request: "prepared", Fault: protocol.Fault{Code: "outcome_unknown"}})
	if v.request != "" || v.command() != nil || !v.unavailable || v.notice == "" {
		t.Fatal("released outcome should require checking the directory, not another write")
	}
}

func TestModelGroupsUseChannelIdentityAndKeepTheSelection(t *testing.T) {
	providers := []obj{
		{"id": "first", "name": "Studio", "enabled": true, "models": []any{
			obj{"id": "one", "efforts": []any{"low", "high", "high", "persistent"}},
			obj{"id": "two"},
		}},
		{"id": "empty", "name": "Empty", "enabled": true},
		{"id": "other", "name": "Studio", "enabled": true, "models": []obj{{"id": "one", "display_name": "Other channel"}}},
	}
	v := New(t.Context(), nil, obj{"kind": "role", "providers": providers}, nil, nil)
	defer v.Close()
	v.picking = "role"
	s := ui.NewTester(func(c *ui.Context) { ui.Column(c).Fill().Children(func() { v.Draw(c) }) }, 320, 650)
	s.SetInsets(48, 0, 34, 0)
	s.Frame()
	count := 0
	for _, text := range s.Texts() {
		if text == "Studio" {
			count++
		}
	}
	if count != 2 || s.HasText("Empty") || s.HasText("persistent") {
		t.Fatalf("expected one heading per populated channel: %v", s.Texts())
	}
	tap := func(name string) {
		t.Helper()
		if err := s.Click(name); err != nil {
			t.Fatalf("%v: %v", err, s.Texts())
		}
		s.Advance(350 * time.Millisecond)
	}
	tap("high")
	if v.model["model"] != "one" || v.model["provider"] != "first" || v.model["effort"] != "high" {
		t.Fatalf("wrong option: %v", v.model)
	}
	tap("Choose model")
	for _, name := range []string{"high", "one", "Other channel", "Follow default"} {
		a, ok := s.AccessByRole(ui.RoleButton, name)
		if !ok || a.Offscreen || a.Bounds.H < 44 || a.Checked != (name == "high" || name == "one") {
			t.Fatalf("selection or hit target lost: %s %+v", name, a)
		}
	}
	tap("Follow default")
	if v.model != nil {
		t.Fatal("default retained an override")
	}
	v.models = nil
	tap("Choose model")
	if !s.HasText("No enabled models") || !s.HasText("Follow default") {
		t.Fatal(s.Texts())
	}
}
