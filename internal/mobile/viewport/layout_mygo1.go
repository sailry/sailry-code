//go:build mygo1

package viewport

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type viewColor = s.Color

func windowSize(c *ui.Context) (float32, float32) {
	size := c.Size().Get()
	return size.Width, size.Height
}

func safeArea(c *ui.Context) (float32, float32, float32, float32) {
	in := c.SafeArea().Get()
	return in.Top, in.Right, in.Bottom, in.Left
}

func verticalScroll(*ui.Context) ui.Element { return ui.ScrollView() }
func horizontalScroll(*ui.Context) ui.Element {
	return ui.Row().Style(s.Overflow(s.ScrollX))
}
func verticalOffset(st *ui.ScrollState) (float32, float32)   { return st.Y(), st.MaxY() }
func horizontalOffset(st *ui.ScrollState) (float32, float32) { return st.X(), st.MaxX() }
func edgeState(ui.Element, string) *ui.ScrollState           { return ui.NewScrollState() }

func trackEdges(c *ui.Context, e ui.Element, state *ui.ScrollState) ui.Element {
	// MyGo publishes a container's offsets after presenting its frame. Draw
	// callbacks are not bindings: repaint this container when its data lands.
	ui.Effect(func() {
		state.X()
		state.Y()
		state.MaxX()
		state.MaxY()
		c.SafeArea().Get()
		c.Size().Get()
		e.Repaint()
	})
	return e.TrackScroll(state).Scrollbars(false)
}

func clipInbox(e ui.Element, header float32) {
	e.Style(s.ClipInset(s.Inset{Top: header, Left: 10, Right: 10, Radius: 23}))
}

func cardRow(_ *ui.Context, top, bottom float32) ui.Element {
	return ui.Column().Style(s.Width(s.Fill), s.Background(s.Palette.Surface), s.Radius(top, top, bottom, bottom))
}

func indexedList(n int, row func(int)) ui.Element {
	items := make([]int, n)
	for i := range items {
		items[i] = i
	}
	return ui.List(items, func(i int) int { return i }, func(i int, _ ui.ListRow) { row(i) }).Element
}

// List tracks the native virtual list's scroll position across mounts. For
// keyed items or row navigation, apply Surface to ui.List(...).Element.
func List(c *ui.Context, state *ui.ScrollState, n int, row func(int)) ui.Element {
	return Surface(c, indexedList(n, row), state, 0)
}

var cardClip = s.Of(s.MinHeight(0), s.ClipInset(s.Inset{Radius: 22}))

func CardList(c *ui.Context, state *ui.ScrollState, n int, row func(int)) ui.Element {
	return Fade(c, indexedList(n, row), state, 0).Style(s.Size(s.Fill), cardClip)
}

func Sections(c *ui.Context) ui.Element {
	return Scroll(c).Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), cardClip)
}

func Frame(c *ui.Context) ui.Element {
	return Card(c).Style(s.Grow(1), s.Basis(0), cardClip)
}
