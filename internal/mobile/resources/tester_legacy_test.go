//go:build !mygo1

package resources

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

type testRole = ui.Role
type resourceTester = ui.Tester

const startLine = ui.Start

func newTester(t testing.TB, v *View, w, h int) *resourceTester { return ui.NewTester(v.Draw, w, h) }
func detailTester(t testing.TB, v *View, w, h int) *resourceTester {
	return ui.NewTester(func(c *ui.Context) { ui.Column(c).Fill().Children(func() { v.drawDetail(c) }) }, w, h)
}
func highlightedSpan(span ui.Span) bool       { return span.Background.A > 0 }
func visibleRows(state *listState) (int, int) { return state.Visible() }
