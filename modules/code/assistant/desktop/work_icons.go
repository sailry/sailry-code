package desktop

import (
	"github.com/egoist/mygo/ui"
)

// The Work page's own marks, drawn like the SDK icons: a 24 grid, 1.7
// stroke in the current color. The SDK has no inbox kind or source icons.
func workIcon(body string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`))
}

var (
	iconReports   = workIcon(`<path d="M4 20V10M10 20V4M16 20v-7M22 20H2"/>`)
	iconExternal  = workIcon(`<path d="M14 4h6v6"/><path d="M20 4 11 13"/><path d="M18 14v4a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h4"/>`)
	iconArrowUp   = workIcon(`<path d="M12 19V5"/><path d="m5 12 7-7 7 7"/>`)
	iconArrowDown = workIcon(`<path d="M12 5v14"/><path d="m19 12-7 7-7-7"/>`)
	iconArrowLeft = workIcon(`<path d="M19 12H5"/><path d="m12 19-7-7 7-7"/>`)
	iconChat      = workIcon(`<path d="M21 12a8 8 0 0 1-11.9 7L3 21l2-6.1A8 8 0 1 1 21 12Z"/>`)
	iconAt        = workIcon(`<circle cx="12" cy="12" r="4"/><path d="M16 8v5a3 3 0 0 0 6 0v-1a10 10 0 1 0-4 8"/>`)
	iconSend      = workIcon(`<path d="m22 2-7 20-4-9-9-4Z"/><path d="M22 2 11 13"/>`)
)
