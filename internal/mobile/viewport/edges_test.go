package viewport

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestChatFadeTracksPartialFirstRow(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{"light", false},
		{"dark", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var list ui.ListState
			v := ui.NewTester(func(c *ui.Context) {
				theme := ui.LightTheme()
				if tc.dark {
					theme = ui.DarkTheme()
				}
				c.SetTheme(theme)
				ChatFade(c, ui.List(c, &list, 2, func(int) {
					ui.Box(c).Height(420).FillWidth().Background(ui.Hex("#6d74d9"))
				})).Fill()
			}, 160, 120)

			v.Frame()
			initial := v.Image()
			unscrolled := initial.RGBAAt(80, 1)
			if unscrolled != initial.RGBAAt(80, 10) || unscrolled == initial.RGBAAt(80, 118) {
				t.Fatal("expected no top fade and a bottom fade at the start")
			}
			v.Move(80, 60)
			v.Scroll(80, 60, 0, 6)
			if first, last := list.Visible(); first != 0 || last != 0 {
				t.Fatalf("expected only the first long row to remain visible, got %d–%d", first, last)
			}
			scrolled := v.Image()
			if scrolled.RGBAAt(80, 1) == unscrolled || scrolled.RGBAAt(80, 10) != unscrolled {
				t.Fatal("expected a short top fade after scrolling within the first row")
			}
			list.ScrollTo(0, ui.Start)
			v.Frame()
			if got := v.Image().RGBAAt(80, 1); got != unscrolled {
				t.Fatalf("top edge remained faded at scroll origin: got %v want %v", got, unscrolled)
			}
			list.ScrollToEnd()
			v.Frame()
			if got := v.Image().RGBAAt(80, 118); got != unscrolled {
				t.Fatalf("bottom edge remained faded at the end: got %v want %v", got, unscrolled)
			}
		})
	}
}

func TestChatFadeTopEdgeDoesNotCreateFlatBand(t *testing.T) {
	v := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(ui.LightTheme())
		ChatFade(c, ui.Scroll(c).Fill().Children(func() {
			ui.Box(c).Height(420).FillWidth().Background(ui.Hex("#6d74d9"))
		}))
	}, 160, 120)
	v.Move(80, 60)
	v.Scroll(80, 60, 0, 40)
	frame := v.Image()
	if frame.RGBAAt(80, 2) == frame.RGBAAt(80, 10) {
		t.Fatalf("top fade is a flat band: %v", frame.RGBAAt(80, 2))
	}
}

func TestFadeTracksTypedNilWithoutLightTopFade(t *testing.T) {
	var scroll *ui.ScrollState
	v := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(ui.LightTheme())
		Fade(c, ui.Scroll(c).Fill().Children(func() {
			ui.Box(c).Height(420).FillWidth().Background(ui.Hex("#6d74d9"))
		}), scroll, 0)
	}, 160, 120)
	v.Move(80, 60)
	v.Scroll(80, 60, 0, 40)
	frame := v.Image()
	if ink := frame.RGBAAt(80, 40); ink != frame.RGBAAt(80, 1) || ink == frame.RGBAAt(80, 118) {
		t.Fatal("expected typed nil to track the bottom fade without adding a light page top fade")
	}
}
