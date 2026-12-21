package desktop

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func TestFeedbackMetaLayout(t *testing.T) {
	for _, dark := range []bool{false, true} {
		tt := ui.NewTester(func() {
			c := ui.Current()
			mode := theme.Light
			if dark {
				mode = theme.Dark
			}
			theme.Apply(c, "", mode)
			ui.Dynamic(func() {
				ui.Row().Style(style.Width(style.Fill)).Children(func() { feedbackMetaRow(c, feedbackMeta("project", "", "CODE-1", "3 events"), true) })
			})
		}, 380, 90)
		t.Cleanup(tt.Close)
		tt.Frame()
		tt.Frame()
		a, ok1 := tt.Find("project")
		b, ok2 := tt.Find("CODE-1")
		d, ok3 := tt.Find("3 events")
		if !ok1 || !ok2 || !ok3 || b.X-a.X-a.W != 21 || d.X-b.X-b.W != 21 || tt.HasText("|") {
			t.Fatalf("expected 10 + 1 + 10 between visible fields: %v %v %v", a, b, d)
		}
	}
}

func TestFeedbackMeta(t *testing.T) {
	if got := feedbackMeta(" ", "project", "CODE-1", "", "3 events", ""); !slices.Equal(got, []string{"project", "CODE-1", "3 events"}) {
		t.Fatal(got)
	}
	zone := time.FixedZone("UTC+8", 8*60*60)
	if got := feedbackMeta("sailry", "", feedbackTime("2026-12-18 10:39 UTC", zone, "15:04"), "", "× 2"); !slices.Equal(got, []string{"sailry", "18:39", "× 2"}) {
		t.Fatal(got)
	}
	for raw, want := range map[string]string{
		"2026-12-18T18:39:40.000Z":  "2026-12-19 02:39",
		"2026-12-18T18:39:40+08:00": "2026-12-18 18:39",
		"2026-12-18 12:45:00 UTC":   "2026-12-18 20:45",
		"2026-12-18 10:39":          "2026-12-18 10:39",
		"unknown":                   "unknown",
	} {
		if got := feedbackTime(raw, zone, "2006-01-02 15:04"); got != want {
			t.Errorf("%q: got %q, want %q", raw, got, want)
		}
	}
}
