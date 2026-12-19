package viewport

import (
	"sync"

	"github.com/egoist/mygo/ui"
)

type actionColors struct {
	fill, ink viewColor
}

// Links need a light accent on dark backgrounds, while a solid action
// needs enough contrast with its label. Brand themes register both.
var actions sync.Map

func RegisterPrimary(t *ui.Theme, fill, ink viewColor) {
	actions.Store(t, actionColors{fill, ink})
}

func Primary(t *ui.Theme) (fill, ink viewColor) {
	if pair, ok := actions.Load(t); ok {
		p := pair.(actionColors)
		return p.fill, p.ink
	}
	return t.Accent, t.AccentText
}
