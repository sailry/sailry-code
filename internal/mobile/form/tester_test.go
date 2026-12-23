package form

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func submitTester(t *testing.T, save func(string, string)) *ui.Tester {
	v := ui.NewTester(func() {
		name, body := ui.NewSignal(""), ui.NewSignal("")
		var fields Fields
		ui.Column().Style(s.Size(s.Fill)).Children(func() {
			// Header is built first in the contact editor.
			ui.Button("Save").KeepFocus().OnClick(fields.Guard(ui.Current(), func() { save(name.Peek(), body.Peek()) }))
			fields.Input(name).Label("Name").Style(s.Width(s.Fill), s.Height(44))
			fields.TextArea(body).Label("Instructions").Style(s.Width(s.Fill), s.Height(98))
		})
	}, 386, 780)
	t.Cleanup(v.Close)
	return v
}

func modelTester(t *testing.T, build func(*ui.Context)) *ui.Tester {
	v := ui.NewTester(func() {
		ui.Column().Style(s.Size(s.Fill)).Children(func() { build(ui.Current()) })
	}, 320, 440)
	t.Cleanup(v.Close)
	return v
}

func modelLabel(_ *ui.Context, title string) ui.Element { return ui.Text(title).Style(s.Height(58)) }

func checkBindings(t *testing.T, v *ui.Tester) {
	t.Helper()
	if len(v.Untracked()) != 0 || len(v.OwnedWrites()) != 0 || len(v.StaticEffects()) != 0 {
		t.Errorf("untracked reads %v, owned writes %v, static effects %v", v.Untracked(), v.OwnedWrites(), v.StaticEffects())
	}
}

func TestCompositionFollowsMountedFields(t *testing.T) {
	var fields Fields
	var name *ui.TextInputElement
	var body *ui.TextAreaElement
	var saved []string
	a, b := ui.NewSignal(""), ui.NewSignal("")
	show := ui.NewSignal(true)
	v := ui.NewTester(func() {
		ui.Column().Style(s.Size(s.Fill)).Children(func() {
			ui.Button("Save").KeepFocus().OnClick(fields.Guard(ui.Current(), func() { saved = append(saved, a.Peek()+":"+b.Peek()) }))
			ui.Show(fields.IsComposing, func() { ui.Text("Composing") })
			name = fields.Input(a)
			name.Label("Name").Style(s.Width(s.Fill), s.Height(44))
			ui.Show(show, func() {
				body = fields.TextArea(b)
				body.Label("Body").Style(s.Width(s.Fill), s.Height(98))
			})
		})
	}, 386, 780)
	t.Cleanup(v.Close)
	tap := func(title string) {
		t.Helper()
		if err := v.Click(title); err != nil {
			t.Fatal(err)
		}
	}
	tap("Name")
	v.Type("A☆B")
	name.SetTextSelection(1, 2)
	v.Compose("zhong", 5)
	tap("Save")
	// MyGo removes the selection before committing the candidate. The
	// intervening text must not be submitted as a complete value.
	if len(saved) != 0 || !v.Focused("Name") || !v.HasText("Composing") || a.Peek() != "AB" {
		t.Fatalf("submit lost the marked selection: %q, saved %q", a.Peek(), saved)
	}
	v.Type("★")
	if a.Peek() != "A★B" || v.HasText("Composing") {
		t.Fatalf("candidate did not replace the selection: %q", a.Peek())
	}
	v.Compose("ni", 2)
	tap("Body")
	// MyGo commits marked text on focus transfer, but discards it when the field is removed.
	if !v.Focused("Body") || v.HasText("Composing") || a.Peek() != "A★niB" {
		t.Fatal("composition followed focus to a different field")
	}
	v.Type("text")
	v.Compose("hao", 3)
	if !v.HasText("Composing") {
		t.Fatal("second field did not register composition")
	}
	show.Set(false)
	v.Frame()
	if active, _ := v.TextInputActive(); active || body.Valid() || v.HasText("Composing") {
		t.Fatal("removed editor retained native focus or blocked submission")
	}
	tap("Save")
	if len(saved) != 1 || saved[0] != "A★niB:text" {
		t.Fatalf("save after removal: %q", saved)
	}
	show.Set(true)
	v.Frame()
	tap("Body")
	body.SetTextSelection(0, 4)
	v.Compose("xin", 3)
	tap("Save")
	if len(saved) != 1 || !v.Focused("Body") {
		t.Fatalf("remounted field lost its guard: %q", saved)
	}
	v.Type("☁")
	tap("Save")
	if len(saved) != 2 || saved[1] != "A★niB:☁" {
		t.Fatalf("save after replacing multiline selection: %q", saved)
	}
	checkBindings(t, v)
}

func TestModelSearchKeepsCompositionAcrossSplit(t *testing.T) {
	models := []inbox.ModelOption{{Provider: wire.Object{"id": "channel"}, Model: wire.Object{"id": "a★"}}}
	v := modelTester(t, func(c *ui.Context) {
		ModelList(c, models, nil, func(c *ui.Context, m inbox.ModelOption) { modelLabel(c, "matched "+wire.String(m.Model, "id")) })
	})
	if err := v.Click("Search models"); err != nil {
		t.Fatal(err)
	}
	v.Type("a")
	if _, ok := v.Find("Clear search"); !ok {
		t.Fatal("missing clear action")
	}
	v.Compose("zhong", 5)
	v.Resize(640, 235)
	if _, ok := v.Find("Clear search"); ok || !v.Focused("Search models") || !v.HasText("matched a★") {
		t.Fatal("split layout lost composition, focus or committed results")
	}
	v.Type("★")
	v.Resize(320, 440)
	if _, ok := v.Find("Clear search"); !ok || !v.Focused("Search models") || !v.HasText("matched a★") {
		t.Fatal("search did not retain the committed candidate")
	}
	checkBindings(t, v)
}
