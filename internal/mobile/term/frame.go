package term

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

var consoleIcon = ui.MustParseSVG([]byte("<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='currentColor' stroke-width='1.75' stroke-linejoin='round' stroke-linecap='round'><rect x='2' y='3' width='20' height='18' rx='4'/><path d='m6 8 3 3-3 3m6 2h5'/></svg>"))
var hostIcon = ui.MustParseSVG([]byte("<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='currentColor' stroke-width='1.75' stroke-linecap='round'><rect x='2' y='3' width='20' height='14' rx='3'/><path d='M12 17v4m-4 0h8'/></svg>"))
var keyboardIcon = ui.MustParseSVG([]byte("<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='currentColor' stroke-width='1.8' stroke-linecap='round'><rect x='2' y='5' width='20' height='14' rx='3'/><path d='M6 9h.1M10 9h.1M14 9h.1M18 9h.1M6 12h.1M10 12h.1M14 12h.1M18 12h.1M9 15h6'/></svg>"))

func terminalIcon(d string) *ui.SVG {
	return ui.MustParseSVG([]byte("<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='currentColor' stroke-width='1.8' stroke-linecap='round' stroke-linejoin='round'><path d='" + d + "'/></svg>"))
}

var (
	copyIcon         = viewport.CopyIcon
	promptIcon       = terminalIcon("M4 5l7 7-7 7m9 0h7")
	shieldIcon       = terminalIcon("M12 3l8 3v6c0 4-3 7-8 9-5-2-8-5-8-9V6L12 3ZM9 12l2 2 4-4")
	disconnectedIcon = terminalIcon("M3 3l18 18M2 8l3-2m4-1c5-1 9 0 13 3M5 12q2-2 4-2m4 0q4 .5 6 2M8 16q4-3 8 0m-4 4h.2")
)
