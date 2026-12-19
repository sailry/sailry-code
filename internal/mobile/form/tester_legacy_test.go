//go:build !mygo1

package form

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func submitTester(t *testing.T, save func(string, string)) *ui.Tester {
	var name, body string
	return ui.NewTester(func(c *ui.Context) {
		var fields Fields
		ui.Column(c).Fill().Children(func() {
			// Header is built first in the contact editor.
			ui.Button(c, "Save").KeepFocus().OnClick(fields.Guard(c, func() { save(name, body) }))
			fields.Editor(c, &name, false).Label("Name").FillWidth().Height(44)
			fields.Editor(c, &body, true).Label("Instructions").FillWidth().Height(98)
		})
	}, 386, 780)
}

func modelTester(t *testing.T, build func(*ui.Context)) *ui.Tester {
	return ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { build(c) })
	}, 320, 440)
}

func modelLabel(c *ui.Context, title string) ui.Element { return ui.Text(c, title).Height(58) }
