//go:build mygo1

package contacts

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func tap(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("%v: %v", err, tt.Texts())
	}
}

func checkBindings(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if len(tt.Untracked()) != 0 || len(tt.OwnedWrites()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Errorf("untracked reads %v, owned writes %v, static effects %v", tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects())
	}
}

func TestNativeEditorKeepsMarkedTextAndFocus(t *testing.T) {
	exits := 0
	scope := obj{"kind": "role"}
	v := New(t.Context(), nil, scope, nil, func() { exits++ })
	defer v.Close()
	avatars := 0
	v.Avatar = func(_ *ui.Context, _ string, _ bool, _ float32) { avatars++ }
	recovering := ui.NewSignal(false)
	v.Recovering = recovering.Get
	tt := newTester(t, v, 390, 820)
	tap(t, tt, "Star")
	if a, ok := tt.AccessByRole(ui.RoleButton, "Star"); !ok || !a.Selected {
		t.Fatal("portrait selection did not update")
	}
	tap(t, tt, "Enter name")
	tap(t, tt, "Save")
	if !tt.Focused("Enter name") || !tt.HasText("Enter a name") {
		t.Fatalf("validation took focus: %v", tt.Texts())
	}
	tt.Type("A")
	tt.Compose("zhong", 5)
	recovering.Set(true)
	tt.Resize(320, 760)
	tap(t, tt, "Save")
	if exits != 0 || !tt.Focused("Enter name") || v.name != "A" || avatars != 5 {
		t.Fatalf("name composition lost: %q, exits=%d avatars=%d", v.name, exits, avatars)
	}
	tt.Type("★")
	tap(t, tt, "Short introduction")
	tt.Type("description")
	tap(t, tt, "Role and responsibilities")
	tt.Type("line 1\n")
	tt.Compose("hao", 3)
	tap(t, tt, "Save")
	if exits != 0 || !tt.Focused("Role and responsibilities") {
		t.Fatal("submitted or blurred the marked multiline field")
	}
	tt.Type("☀")
	tap(t, tt, "Choose model")
	if !tt.HasText("Choose model") || !v.Back() {
		t.Fatal("external back did not consume model selection")
	}
	tt.Frame()
	if !tt.HasText("New assistant") || v.NavigationDepth() != 0 {
		t.Fatal("editor not restored after back")
	}
	tap(t, tt, "Save")
	p := child(child(scope, "demo"), "role:"+v.id)
	if exits != 1 || p["name"] != "A★" || p["description"] != "description" || p["instructions"] != "line 1\n☀" || child(p, "appearance")["icon"] != icons[1] {
		t.Fatalf("submitted %v, exits=%d", p, exits)
	}
	checkBindings(t, tt)
}

func TestNativePendingResultAndUnavailable(t *testing.T) {
	c := &client{result: obj{"kind": "role", "data": obj{"id": "wrong", "revision": 1}}}
	callbacks := make(chan func(), 1)
	v := New(t.Context(), c, obj{"kind": "role"}, func(fn func()) { callbacks <- fn }, func() { t.Fatal("unexpected exit") })
	defer v.Close()
	tt := newTester(t, v, 380, 800)
	finish := func() {
		t.Helper()
		select {
		case fn := <-callbacks:
			fn()
			tt.Frame()
		case <-time.After(time.Second):
			t.Fatal("missing completion")
		}
	}
	tap(t, tt, "Enter name")
	tt.Type("Draft")
	tap(t, tt, "Save")
	if active, _ := tt.TextInputActive(); active || !tt.HasText("Saving") || !v.Back() {
		t.Fatalf("saving retained focus or allowed back: %v", tt.Texts())
	}
	finish()
	if !tt.HasText("Result not yet confirmed") || tt.HasExactText("Save") {
		t.Fatal(tt.Texts())
	}
	tap(t, tt, "Check result")
	if !tt.HasText("Checking") || !v.Back() {
		t.Fatal(tt.Texts())
	}
	finish()
	if !tt.HasText("Result unconfirmed") || tt.HasText("Check result") || c.calls != 1 || c.checks != 1 || v.Back() {
		t.Fatalf("wrong pending outcome: %v", tt.Texts())
	}
	checkBindings(t, tt)
}

func TestNativeRosterKeepsDraftAcrossLayoutAndSelection(t *testing.T) {
	bots := []inbox.Bot{{ID: "role:" + first, Name: "One"}, {ID: "role:" + second, Name: "Two"}, {ID: "team:" + third, Group: true, Name: "Group", Members: []string{"role:missing", "role:" + first}}}
	v := New(t.Context(), nil, obj{"bot": "team:" + third, "bots": bots}, nil, nil)
	defer v.Close()
	tt := newTester(t, v, 390, 860)
	tap(t, tt, "Short introduction")
	tt.Type("draft")
	tt.Compose("xin", 3)
	tt.Resize(320, 860)
	tap(t, tt, "Remove unavailable member")
	if !tt.Focused("Short introduction") || v.lead != first || tt.HasText("Remove unavailable member") {
		t.Fatalf("draft or selection lost after removing missing coordinator: %v", tt.Texts())
	}
	tt.Type("☁")
	tap(t, tt, "Two")
	tap(t, tt, "Set lead")
	tt.Resize(390, 860)
	if v.description != "draft☁" || v.lead != second || !tt.HasText("Choose model, Two, Follow assistant") {
		t.Fatalf("missing selected member or draft: %q %v", v.description, tt.Texts())
	}
	checkBindings(t, tt)
}

func TestNativeRemovalAndBack(t *testing.T) {
	id := "role:" + first
	scope := obj{"bot": id, "bots": []inbox.Bot{{ID: id, Name: "One"}}, "demo": obj{id: obj{"id": first, "name": "One", "revision": 1}}}
	exits := 0
	v := New(t.Context(), nil, scope, nil, func() { exits++ })
	defer v.Close()
	tt := newTester(t, v, 380, 820)
	tap(t, tt, "Remove")
	tt.Advance(350 * time.Millisecond)
	if !tt.HasText("Removing One") || !v.Back() {
		t.Fatal(tt.Texts())
	}
	tt.Advance(350 * time.Millisecond)
	if tt.HasText("Confirm removal") || !tt.HasExactText("Save") {
		t.Fatal(tt.Texts())
	}
	tap(t, tt, "Remove")
	tt.Advance(350 * time.Millisecond)
	tap(t, tt, "Confirm removal")
	if exits != 1 || child(child(scope, "demo"), id) != nil {
		t.Fatal("contact was not removed")
	}
}
