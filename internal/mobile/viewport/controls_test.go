package viewport

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSegmentsUseTheEntireHitArea(t *testing.T) {
	labels := []string{"Changes", "History", "Branches", "Trees"}
	selected, disabled := 0, false
	v := ui.NewTester(func(c *ui.Context) {
		Segments(c, labels, selected, disabled, func(i int) { selected = i })
	}, 288, 60)
	v.Frame()
	for i, label := range labels {
		tab, ok := v.AccessByRole(ui.RoleTab, label)
		r := tab.Bounds
		if !ok || r.W < 44 || r.H < 44 || r.X < 0 || r.X+r.W > 288 {
			t.Fatalf("invalid tab bounds for %q: %+v", label, r)
		}
		v.ClickAt(r.X+r.W/2, r.Y+1)
		if tab, ok := v.AccessByRole(ui.RoleTab, label); !ok || !tab.Selected || selected != i {
			t.Fatalf("top edge did not select %q", label)
		}
	}
	disabled = true
	v.Frame()
	first, _ := v.AccessByRole(ui.RoleTab, labels[0])
	v.ClickAt(first.Bounds.X+10, first.Bounds.Y+20)
	if !first.Disabled || selected != len(labels)-1 {
		t.Fatal("busy tab list accepted a new selection")
	}
}

func TestLabelValueWrapsOnNarrowRows(t *testing.T) {
	const title, value = "Channel protocol", "OpenAI compatible"
	v := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).FillWidth().Children(func() { LabelValue(c, title, value) })
	}, 180, 100)
	for _, width := range []int{180, 360, 180} {
		v.SetSize(width, 100)
		v.Frame()
		a, left := v.Find(title)
		b, right := v.Find(value)
		if !left || !right || a.X < 0 || b.X+b.W > float32(width) {
			t.Fatalf("missing or clipped text at width %d: %v %v", width, a, b)
		}
		if width == 180 && b.Y < a.Y+a.H || width == 360 && b.X < a.X+a.W {
			t.Fatalf("unexpected text layout at width %d: %v %v", width, a, b)
		}
	}
}
