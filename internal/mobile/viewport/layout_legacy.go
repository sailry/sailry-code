//go:build !mygo1

package viewport

import "github.com/egoist/mygo/ui"

type viewColor = ui.Color

func windowSize(c *ui.Context) (float32, float32)                 { return c.Size() }
func safeArea(c *ui.Context) (float32, float32, float32, float32) { return c.SafeArea() }
func verticalScroll(c *ui.Context) ui.Element                     { return ui.Scroll(c) }
func horizontalScroll(c *ui.Context) ui.Element                   { return ui.ScrollHorizontal(c) }
func verticalOffset(s *ui.ScrollState) (float32, float32)         { return s.Y, s.MaxY }
func horizontalOffset(s *ui.ScrollState) (float32, float32)       { return s.X, s.MaxX }

func edgeState(e ui.Element, key string) *ui.ScrollState {
	return ui.Local(e, key, func() ui.ScrollState { return ui.ScrollState{} })
}

func trackEdges(_ *ui.Context, e ui.Element, state *ui.ScrollState) ui.Element {
	return e.TrackScroll(state).Scrollbars(false)
}

func clipInbox(e ui.Element, header float32) { e.ClipInset(header, 10, 0, 10, 23) }

func cardRow(c *ui.Context, top, bottom float32) ui.Element {
	return ui.Column(c).FillWidth().Background(c.Theme().Surface).Radius(top, top, bottom, bottom)
}

func List(c *ui.Context, s *ui.ListState, n int, row ...func(int)) ui.Element {
	return Surface(c, ui.List(c, s, n, row...), nil, 0)
}

func CardList(c *ui.Context, state *ui.ListState, n int, row ...func(int)) ui.Element {
	return Fade(c, ui.List(c, state, n, row...), nil, 0).Fill().MinHeight(0).ClipInset(0, 0, 0, 0, 22)
}

// Sections keeps the clipping boundary still while finite cards scroll.
func Sections(c *ui.Context) ui.Element {
	return Scroll(c).FillWidth().Grow(1).Basis(0).MinHeight(0).ClipInset(0, 0, 0, 0, 22)
}

// Frame clips the moving rows, never the stationary background or controls.
func Frame(c *ui.Context) ui.Element {
	return Card(c).Grow(1).Basis(0).MinHeight(0).ClipInset(0, 0, 0, 0, 22)
}
