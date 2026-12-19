//go:build mygo1

package updates

import (
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func newScreen(t *testing.T, v *View, w, h float32) *ui.Tester {
	screen := ui.NewTester(func() {
		ui.Column().Style(s.Size(s.Fill)).Children(func() { v.Draw(ui.Current()) })
	}, w, h)
	t.Cleanup(screen.Close)
	return screen
}

func TestCheckCompletesWhilePageIsHidden(t *testing.T) {
	replies := make(chan func(), 1)
	visible := ui.NewSignal(true)
	v := New(t.Context(), false, func(f func()) { replies <- f }, func() { visible.Set(false) })
	defer v.Close()
	var calls atomic.Int32
	v.transport = transportFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return response(200, stable), nil
	})
	screen := ui.NewTester(func() {
		ui.Column().Style(s.Size(s.Fill)).Children(func() {
			ui.Show(visible, func() { v.Draw(ui.Current()) })
		})
	}, 375, 800)
	defer screen.Close()
	for _, label := range []string{"Check for updates", "Back"} {
		if err := screen.Click(label); err != nil {
			t.Fatalf("%v %v", err, screen.Texts())
		}
	}
	select {
	case apply := <-replies:
		apply()
		screen.Frame()
	case <-time.After(time.Second):
		t.Fatal("missing result")
	}
	if screen.HasText("v0.6.1") || screen.HasText("Checking") {
		t.Fatal(screen.Texts())
	}
	visible.Set(true)
	screen.Frame()
	if !screen.HasText("v0.6.1") || v.checking || calls.Load() != 1 {
		t.Fatalf("results after remount: %v, requests: %d", screen.Texts(), calls.Load())
	}
}
