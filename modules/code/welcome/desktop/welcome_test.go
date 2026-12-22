package desktop

import (
	"bytes"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func TestWordmarkSweep(t *testing.T) {
	for _, tc := range []struct{ effects, reduced bool }{{true, false}, {true, true}, {false, false}} {
		var c *ui.Context
		tt := ui.NewTester(func() {
			c = ui.Current()
			theme.Apply(c, "", theme.Dark)
			heading(c, 500, tc.effects)
		}, 500, 48)
		t.Cleanup(tt.Close)
		tt.SetPreferences(ui.Preferences{ReduceMotion: tc.reduced})
		tt.Frame()
		now := c.Now()
		// Advance ends with a frame, which also moves the clock by 16 ms.
		const frame = 16 * time.Millisecond
		tt.Advance(now.Truncate(sweepPeriod).Add(sweepPeriod+time.Second).Sub(now) - frame)
		start := bytes.Clone(tt.Image().Pix)
		tt.Advance(sweepPeriod/2 - frame)
		if bytes.Equal(start, tt.Image().Pix) != (tc.reduced || !tc.effects) {
			t.Fatalf("unexpected sweep motion with %+v", tc)
		}
		tt.Advance(sweepPeriod/2 - frame)
		if !bytes.Equal(start, tt.Image().Pix) {
			t.Fatal("wordmark did not repeat after one cycle")
		}
	}
}

func TestWordmarkPixelGrid(t *testing.T) {
	// An odd window width puts the centered mark at a fractional origin.
	for _, scale := range []float32{1, 1.5, 2} {
		window := ui.NewTester(func() {
			c := ui.Current()
			theme.Apply(c, "", theme.Dark)
			ui.Box().Style(style.Size(style.Fill), style.Background(func() style.Color { return theme.Of(c).Background })).Children(func() { heading(c, 501, false) })
		}, 501, 54)
		t.Cleanup(window.Close)
		window.SetScale(scale)
		window.Frame()
		img := window.Image()
		// The upper bar of the S starts with ten dots, two rows deep.
		x0, y0 := 0, 0
		found := false
		for y := 0; y < img.Bounds().Dy() && !found; y++ {
			for x := 0; x < img.Bounds().Dx(); x++ {
				if img.RGBAAt(x, y).R > 128 {
					x0, y0, found = x, y, true
					break
				}
			}
		}
		if !found {
			t.Fatalf("scale %g: missing wordmark", scale)
		}
		pitch := int(3 * scale)
		for y := range 2 * pitch {
			for x := range 10 * pitch {
				want := x%pitch != pitch-1 && y%pitch != pitch-1
				if got := img.RGBAAt(x0+x, y0+y).R > 128; got != want {
					t.Fatalf("scale %g: inconsistent dot or gap at (%d, %d)", scale, x, y)
				}
			}
		}
	}
}
