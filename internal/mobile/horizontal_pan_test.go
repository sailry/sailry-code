//go:build mobileui

// These gestures exercise mygo-horizontal-pan.patch, shared by both mobile builds.
package mobile

import (
	"testing"
	"time"
)

func TestDelayedPressInHorizontalStrip(t *testing.T) {
	v, offset := swipeTester(t, 1000, func() { t.Error("delayed press in horizontal content triggered back") })
	v.Frame()
	for _, start := range []float32{0, 300} {
		offset.ScrollTo(start, 0)
		v.Frame()
		if offset.MaxX() <= start || offset.X() != start {
			t.Fatalf("strip starts at %v of %v, want %v", offset.X(), offset.MaxX(), start)
		}
		// Pause first so the scroll container has already delivered the press.
		testFingerDown(v, 20, 76)
		v.Advance(180 * time.Millisecond)
		testFingerMove(v, 112, 77)
		testFingerUp(v, 216, 79)
		v.Advance(300 * time.Millisecond)
		if start > 0 && offset.X() >= start-20 {
			t.Fatalf("delayed drag did not scroll the strip: %v -> %v", start, offset.X())
		}
	}
}

func TestHorizontalStripLeftDrag(t *testing.T) {
	for _, delay := range []time.Duration{0, 180 * time.Millisecond} {
		v, offset := swipeTester(t, 1000, func() { t.Error("left drag triggered back") })
		v.Frame()
		testFingerDown(v, 260, 76)
		v.Advance(delay)
		testFingerMove(v, 148, 76)
		testFingerUp(v, 64, 76)
		v.Advance(300 * time.Millisecond)
		if offset.X() < 20 {
			t.Fatalf("left drag after %v did not move strip: %v", delay, offset.X())
		}
	}
}

func TestHorizontalStripWithoutOverflowAllowsBack(t *testing.T) {
	var backs int
	v, offset := swipeTester(t, 200, func() { backs++ })
	v.Frame()
	phoneDrag(v, 20, 76, 196, 3, false)
	if backs != 1 || offset.MaxX() != 0 {
		t.Fatalf("non-scrolling strip: backs=%d max=%v", backs, offset.MaxX())
	}
}

func TestSwipeBackRespectsHorizontalContent(t *testing.T) {
	var backs int
	v, offset := swipeTester(t, 1000, func() { backs++ })
	v.Frame()
	phoneDrag(v, 20, 76, 196, 3, false)
	if backs != 0 {
		t.Fatal("horizontal scroll triggered back")
	}
	offset.ScrollTo(300, 0)
	v.Frame()
	if offset.X() != 300 {
		t.Fatalf("strip starts at %v", offset.X())
	}
	phoneDrag(v, 20, 76, 196, 3, false)
	if backs != 0 || offset.X() >= 280 {
		t.Fatalf("strip drag: backs=%d offset=%v", backs, offset.X())
	}
	phoneDrag(v, 20, 416, 196, 3, false)
	if backs != 1 {
		t.Fatalf("got %d back events", backs)
	}
}
