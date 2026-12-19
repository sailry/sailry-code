package resources

import (
	"github.com/egoist/mygo/ui"
)

var folderIcon = ui.MustParseSVG([]byte("<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='currentColor' stroke-width='1.8' stroke-linejoin='round'><path d='M3 7V6a2 2 0 0 1 2-2h5l3 3h6a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2Z'/></svg>"))

var (
	pageShape = ui.MustParseSVG([]byte(`<svg viewBox="0 0 36 40" xmlns="http://www.w3.org/2000/svg"><path fill="currentColor" d="M7 0H23L35 12V33Q35 40 28 40H7Q0 40 0 33V7Q0 0 7 0Z"/></svg>`))
	pageFold  = ui.MustParseSVG([]byte(`<svg viewBox="0 0 36 40" xmlns="http://www.w3.org/2000/svg"><path fill="currentColor" d="M23 0L35 12H27Q23 12 23 8Z"/></svg>`))
)
