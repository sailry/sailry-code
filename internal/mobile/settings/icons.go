package settings

import "github.com/egoist/mygo/ui"

func outline(paths string) *ui.SVG {
	return ui.MustParseSVG([]byte("<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='currentColor' stroke-width='1.7' stroke-linecap='round' stroke-linejoin='round'>" + paths + "</svg>"))
}

var (
	backIcon       = outline("<path d='M15 6l-6 6 6 6'/>")
	closeIcon      = outline("<path d='m6 6 12 12M6 18 18 6'/>")
	refreshIcon    = outline("<path d='M20 11a8 8 0 0 0-13.5-5L4 9m0-5v5h5M4 13a8 8 0 0 0 13.5 5l2.5-3m0 5v-5h-5'/>")
	modelIcon      = outline("<rect x='5' y='5' width='14' height='14' rx='2'/><path d='M9 9h6v6H9zM8 2v3m4-3v3m4-3v3M8 19v3m4-3v3m4-3v3M2 8h3m-3 4h3m-3 4h3M19 8h3m-3 4h3m-3 4h3'/>")
	globeIcon      = outline("<circle cx='12' cy='12' r='10'/><ellipse cx='12' cy='12' rx='4' ry='10'/><path d='M2 12h20'/>")
	serverIcon     = outline("<rect x='2' y='3' width='20' height='7' rx='2'/><rect x='2' y='14' width='20' height='7' rx='2'/><path d='M6 6.5h1M6 17.5h1'/>")
	configIcon     = outline("<path d='M4 7h1m6 0h9M4 17h9m6 0h1'/><circle cx='8' cy='7' r='3'/><circle cx='16' cy='17' r='3'/>")
	plusIcon       = outline("<path d='M5 12h14M12 5v14'/>")
	checkIcon      = outline("<path d='m5 12 5 5 9-10'/>")
	unselectedIcon = outline("<circle cx='12' cy='12' r='10'/>")
	selectedIcon   = outline("<circle cx='12' cy='12' r='10'/><path d='m8 12 3 3 5-6'/>")
	chartIcon      = outline("<path d='M5 20v-6m7 6V4m7 16V9'/>")
)
