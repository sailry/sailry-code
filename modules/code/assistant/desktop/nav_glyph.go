package desktop

import (
	"github.com/egoist/mygo/ui"
)

// navGlyph is a navigation row's mark. A named group chat has no profile, so
// its ID seeds a Bauhaus mark of its own.
func navGlyph(c *ui.Context, entry recipientRow, size float32) {
	renderAvatarAt(c, entry, size)
}
