package attention

import "github.com/egoist/mygo/ui"

func outline(body string) *ui.SVG {
	return ui.MustParseSVG([]byte("<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='currentColor' stroke-width='1.75' stroke-linecap='round' stroke-linejoin='round'>" + body + "</svg>"))
}

var (
	backIcon    = outline("<path d='m15 6-6 6 6 6'/>")
	refreshIcon = outline("<path d='M20 11a8 8 0 0 0-13.5-5L4 9m0-5v5h5M4 13a8 8 0 0 0 13.5 5l2.5-3m0 5v-5h-5'/>")
	taskIcon    = outline("<path d='m3 6 2 2 4-4m3 2h9M3 13l2 2 4-4m3 2h9M3 20h6m3 0h9'/>")
	errorIcon   = outline("<circle cx='12' cy='12' r='9'/><path d='M12 7v6m0 3v.2'/>")
	alertIcon   = outline("<path d='M12 2 4 5v7c0 5 4 8 8 10 4-2 8-5 8-10V5zM12 7v5m0 3v.1'/>")
	waitIcon    = outline("<path d='M2 12h5l3-9 4 18 3-9h5'/>")
	chatIcon    = outline("<path d='M5 18a9 9 0 1 1 3 2.2L3 21zM8 12h.1M12 12h.1M16 12h.1'/>")
	checkIcon   = outline("<circle cx='12' cy='12' r='9'/><path d='m8 12 3 3 5-6'/>")
	offIcon     = outline("<circle cx='12' cy='12' r='9'/>")
)
