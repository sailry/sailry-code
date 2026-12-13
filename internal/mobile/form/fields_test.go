package form

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSubmitUsesCommittedMultilineText(t *testing.T) {
	var name, body string
	var saved []string
	view := ui.NewTester(func(c *ui.Context) {
		var fields Fields
		ui.Column(c).Fill().Children(func() {
			// Header is built first in the contact editor.
			ui.Button(c, "Save").KeepFocus().OnClick(fields.Guard(c, func() { saved = append(saved, name+":"+body) }))
			fields.Editor(c, &name, false).Label("Name").FillWidth().Height(44)
			fields.Editor(c, &body, true).Label("Instructions").FillWidth().Height(98)
		})
	}, 386, 780)
	tap := func(title string) {
		t.Helper()
		if err := view.Click(title); err != nil {
			t.Fatal(err)
		}
	}
	tap("Name")
	view.Type("Chen")
	tap("Instructions")
	view.Type("First line")
	view.Key(0, ui.KeyEnter)
	view.Compose("jixu", 4)
	tap("Save")
	if len(saved) != 0 {
		t.Fatalf("submitted partial composition: %q", saved)
	}
	view.Type("Continue")
	tap("Save")
	if len(saved) != 1 || saved[0] != "Chen:First line\nContinue" {
		t.Fatalf("saved %q instead of complete instructions", saved)
	}
}
