package codedesktop_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
)

func assistantColumns(w *support.Window) (main, details ui.Rect) {
	return assistantColumnsWithLabels(w, support.Label)
}

func assistantColumnsWithLabels(w *support.Window, label func(string) string) (main, details ui.Rect) {
	var nav, side ui.Rect
	for _, entry := range w.Tester.AccessAll() {
		if b := entry.Bounds; entry.Offscreen || b.W <= 0 || b.H <= b.W {
			continue
		}
		switch entry.Name {
		case label("sidebar_toggle"):
			nav = entry.Bounds
		case label("details"):
			side = entry.Bounds
		}
	}
	window := w.Bounds()
	left, top := nav.X+nav.W/2, nav.Y
	if nav.W <= 0 || left >= window.W || top >= window.H {
		return ui.Rect{}, ui.Rect{}
	}
	right := window.W
	if split := side.X + side.W/2; side.W > 0 && split > left && split < right {
		right = split
		details = ui.Rect{X: right, Y: side.Y, W: window.W - right, H: window.H - side.Y}
	}
	return ui.Rect{X: left, Y: top, W: right - left, H: window.H - top}, details
}

func inAssistantColumn(column, b ui.Rect) bool {
	return b.W > 0 && b.H > 0 && b.X >= column.X && b.Y >= column.Y &&
		b.X+b.W <= column.X+column.W && b.Y+b.H <= column.Y+column.H
}

func assistantColumnControl(w *support.Window, column ui.Rect, role accessRole, name string) (ui.AccessInfo, bool) {
	for _, entry := range w.Tester.AccessAll() {
		if entry.Role == role && (name == "" || entry.Name == name) && !entry.Offscreen && inAssistantColumn(column, entry.Bounds) {
			return entry, true
		}
	}
	return ui.AccessInfo{}, false
}

func assistantSidebar(main ui.Rect) ui.Rect {
	return ui.Rect{X: native.RailWidth, Y: main.Y, W: main.X - native.RailWidth, H: main.H}
}

func assistantMain(w *support.Window) ui.Rect {
	main, _ := assistantColumns(w)
	return main
}

func awaitAssistantTaskControl(w *support.Window, column func() ui.Rect, role accessRole, label string) ui.AccessInfo {
	w.T.Helper()
	var control ui.AccessInfo
	w.Await("no enabled task control "+label, func() bool {
		entry, shown := assistantColumnControl(w, column(), role, label)
		stable := entry.Bounds == control.Bounds
		control = entry
		return shown && stable && !entry.ReadOnly && !entry.Disabled
	})
	return control
}

func awaitAssistantRecipientButton(w *support.Window, name string) ui.AccessInfo {
	w.T.Helper()
	return awaitAssistantTaskControl(w, func() ui.Rect { return assistantMain(w) }, ui.RoleButton, name)
}

func awaitAssistantButton(w *support.Window, name string, sidebar bool) ui.AccessInfo {
	w.T.Helper()
	return awaitAssistantTaskControl(w, func() ui.Rect {
		if sidebar {
			return assistantSidebar(assistantMain(w))
		}
		return assistantMain(w)
	}, ui.RoleButton, name)
}

func assistantColumnText(w *support.Window, column ui.Rect, text string) bool {
	_, ok := assistantTextBounds(w, column, text)
	return ok
}

func assistantTextBounds(w *support.Window, column ui.Rect, text string) (ui.Rect, bool) {
	for _, entry := range w.Tester.AccessAll() {
		if (entry.Name == text || entry.Value == text) && !entry.Offscreen && inAssistantColumn(column, entry.Bounds) {
			return entry.Bounds, true
		}
	}
	if bounds, ok := w.Tester.Find(text); ok && inAssistantColumn(column, bounds) {
		return bounds, true
	}
	return ui.Rect{}, false
}

type assistantResourceProbe struct {
	t *testing.T
	w *support.Window
}

func (p *assistantResourceProbe) awaitLinkBounds(label string) ui.Rect {
	p.t.Helper()
	var bounds ui.Rect
	var found bool
	p.w.Await("transcript link "+label+" did not appear", func() bool {
		main, _ := assistantColumns(p.w)
		transcript, ok := assistantColumnControl(p.w, main, ui.RoleLog, "")
		if !ok {
			found = false
			return false
		}
		// A streaming Markdown label can be stable plain text before its URL arrives.
		link, ok := assistantColumnControl(p.w, transcript.Bounds, ui.RoleLink, label)
		ready := ok && !link.Disabled
		stable := ready && found && link.Bounds == bounds
		bounds, found = link.Bounds, ready
		return stable
	})
	return bounds
}

func (p *assistantResourceProbe) clickTranscriptLink(label string, mods ui.Modifiers) {
	p.t.Helper()
	clickCenter(p.w.Tester, p.awaitLinkBounds(label), mods)
}

func (p *assistantResourceProbe) clickTranscriptFileOpen(fileName string) {
	p.t.Helper()
	var open ui.AccessInfo
	var found bool
	openLabel := support.Label("artifact_open")
	p.w.Await("transcript file card open button for "+fileName+" did not appear", func() bool {
		main, _ := assistantColumns(p.w)
		transcript, ok := assistantColumnControl(p.w, main, ui.RoleLog, "")
		if !ok {
			return false
		}
		nameBounds, hasName := assistantTextBounds(p.w, transcript.Bounds, fileName)
		if !hasName {
			return false
		}
		nameMidY := nameBounds.Y + nameBounds.H/2
		var best ui.AccessInfo
		var bestDist float32 = 1e9
		var hit bool
		for _, entry := range p.w.Tester.AccessAll() {
			if entry.Offscreen || entry.Disabled || entry.Role != ui.RoleButton || entry.Name != openLabel {
				continue
			}
			if !inAssistantColumn(transcript.Bounds, entry.Bounds) {
				continue
			}
			midY := entry.Bounds.Y + entry.Bounds.H/2
			dist := midY - nameMidY
			if dist < 0 {
				dist = -dist
			}
			if dist < 48 && dist < bestDist {
				best, bestDist, hit = entry, dist, true
			}
		}
		stable := hit && found && best.Bounds == open.Bounds
		open, found = best, hit
		return stable
	})
	p.w.Click(open)
}

func writeProbeMarkdownFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
