//go:build !mygo1

package resources

import "github.com/egoist/mygo/ui"

type viewSignals struct{}
type listState = ui.ListState
type viewColor = ui.Color

const centerLine = ui.Center

func (*View) publish()                              {}
func colorSpan(text string, color ui.Color) ui.Span { return ui.Span{Text: text, Color: color} }
func highlightSpan(text string, color ui.Color) ui.Span {
	return ui.Span{Text: text, Background: color, Radius: 3}
}
