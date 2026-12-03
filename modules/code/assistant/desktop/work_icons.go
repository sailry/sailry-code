package desktop

import (
	"github.com/egoist/mygo/ui"
)

// The Work page's own marks, drawn like the SDK icons: a 24 grid, 1.7
// stroke in the current color. The SDK has no inbox kind or source icons.
func workIcon(body string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`))
}

var iconArrowLeft = workIcon(`<path d="M19 12H5"/><path d="m12 19-7-7 7-7"/>`)
