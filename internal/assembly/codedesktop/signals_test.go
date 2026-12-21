package codedesktop_test

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

// A working click or transcript does not guarantee that its bindings survive
// the next change. Check the complete window, including its initial mount.
func checkWindowSignals(t *testing.T, tt *ui.Tester) {
	t.Helper()
	for kind, sites := range map[string][]string{
		"untracked read": tt.Untracked(),
		"owned write":    tt.OwnedWrites(),
		"store write":    tt.StoreWrites(),
		"static effect":  tt.StaticEffects(),
		"disposed memo":  tt.DisposedMemos(),
	} {
		if len(sites) > 0 {
			locations := slices.Clone(sites)
			slices.Sort(locations)
			t.Errorf("%s (%d): %v", kind, len(sites), slices.Compact(locations))
		}
	}
}
