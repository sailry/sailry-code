//go:build mobileui

// These gestures exercise mygo-horizontal-pan.patch, shared by both mobile builds.
package mobile

import (
	"testing"
	"time"
)

func TestDelayedPressInHorizontalStrip(t *testing.T) {
	v := swipeTester(t, func() { t.Error("delayed press in horizontal content triggered back") })
	// Pause first so the scroll container has already delivered the press.
	testFingerDown(v, 20, 76)
	v.Advance(180 * time.Millisecond)
	testFingerMove(v, 112, 77)
	testFingerUp(v, 216, 79)
	v.Advance(300 * time.Millisecond)
}

func TestSwipeBackRespectsHorizontalContent(t *testing.T) {
	var backs int
	v := swipeTester(t, func() { backs++ })
	v.Frame()
	phoneDrag(v, 20, 76, 196, 3, false)
	if backs != 0 {
		t.Fatal("horizontal scroll triggered back")
	}
	phoneDrag(v, 20, 416, 196, 3, false)
	if backs != 1 {
		t.Fatalf("got %d back events", backs)
	}
}
