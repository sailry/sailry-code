//go:build mygo1

package codedesktop_test

import "github.com/egoist/mygo/ui"

type accessRole = ui.AccessRole

func clickCenter(t *ui.Tester, bounds ui.Rect, mods ui.Modifiers) {
	if mods != 0 {
		t.HoldModifiers(mods)
		defer t.HoldModifiers(0)
	}
	t.ClickAt(bounds.Center())
}

func codeEditor(t *ui.Tester) (ui.AccessInfo, bool) {
	return t.AccessNamed("Code editor")
}

func clickEditor(t *ui.Tester, p ui.Point) {
	t.ClickAt(p)
}

func dropAttachments(t *ui.Tester, field ui.AccessInfo, paths ...string) bool {
	return t.DropFiles(field.Bounds.Center(), paths...)
}

func movePointer(t *ui.Tester, p ui.Point) {
	t.MoveTo(p)
}

func scrollContacts(t *ui.Tester, p ui.Point, dy float32) {
	t.Scroll(p, 0, dy)
}
