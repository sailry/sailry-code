package form

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSubmitUsesCommittedMultilineText(t *testing.T) {
	var saved []string
	view := submitTester(t, func(name, body string) { saved = append(saved, name+":"+body) })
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
