//go:build !mygo1

package codedesktop_test

import "github.com/egoist/mygo/ui"

type accessRole = ui.Role

func clickCenter(t *ui.Tester, bounds ui.Rect, mods ui.Modifiers) {
	x, y := bounds.X+bounds.W/2, bounds.Y+bounds.H/2
	if mods == 0 {
		t.ClickAt(x, y)
		return
	}
	t.ClickAtWith(mods, x, y)
}

func codeEditor(t *ui.Tester) (ui.AccessInfo, bool) {
	return t.Access("Code editor")
}

func clickEditor(t *ui.Tester, p ui.Point) {
	t.ClickAt(p.X, p.Y)
}

func dropAttachments(t *ui.Tester, field ui.AccessInfo, paths ...string) bool {
	b := field.Bounds
	return t.DropFiles(b.X+b.W/2, b.Y+b.H/2, paths...)
}

func movePointer(t *ui.Tester, p ui.Point) {
	t.Move(p.X, p.Y)
}

func scrollContacts(t *ui.Tester, p ui.Point, dy float32) {
	t.Scroll(p.X, p.Y, 0, dy)
}
