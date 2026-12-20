package connectionselection

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSelectionDesktopGestures(t *testing.T) {
	order := []string{"d", "c", "b", "a"}
	var selection Selection[string]
	for _, step := range []struct {
		name, key string
		mods      ui.Modifiers
		activate  bool
		want      []string
	}{
		{"plain", "a", 0, true, []string{"a"}},
		{"add", "b", ui.Cmd, false, []string{"b", "a"}},
		{"toggle off", "b", ui.Cmd, false, []string{"a"}},
		{"backward range in display order", "d", ui.Shift, false, []string{"d", "c", "b"}},
		{"range shrinks with the same anchor", "c", ui.Shift, false, []string{"c", "b"}},
		{"add a range", "a", ui.Cmd | ui.Shift, false, []string{"c", "b", "a"}},
		{"plain replaces", "d", 0, true, []string{"d"}},
	} {
		t.Run(step.name, func(t *testing.T) {
			if activate := selection.Click(step.key, order, step.mods); activate != step.activate {
				t.Errorf("plain action = %t, want %t", activate, step.activate)
			}
			if got := selection.Visible(order); !slices.Equal(got, step.want) {
				t.Fatalf("selection = %v, want %v", got, step.want)
			}
		})
	}
}

func TestSelectionUsesOnlyVisibleRows(t *testing.T) {
	var selection Selection[string]
	selection.Click("b", []string{"a", "b", "c", "d"}, 0)
	selection.Click("d", []string{"a", "b", "d"}, ui.Shift)
	if got := selection.Visible([]string{"a", "b", "c", "d", "b"}); !slices.Equal(got, []string{"b", "d"}) {
		t.Fatalf("range through visible rows = %v, want [b d]", got)
	}
	filtered := []string{"a", "d"}
	if got := selection.Visible(filtered); !slices.Equal(got, []string{"d"}) {
		t.Fatalf("visible selection = %v, want [d]", got)
	}
	selection.Click("a", filtered, ui.Shift)
	if got := selection.Visible(filtered); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("range with hidden anchor = %v, want [a]", got)
	}
	selection.Remove("a")
	if selection.Has("a") {
		t.Fatal("removed row remains selected")
	}
	selection.Click("d", filtered, ui.Shift)
	if got := selection.Visible(filtered); !slices.Equal(got, []string{"d"}) {
		t.Fatalf("range with removed anchor = %v, want [d]", got)
	}
}

func TestSelectionIgnoresOtherModifiers(t *testing.T) {
	order := []int{1, 2}
	var selection Selection[int]
	selection.Click(1, order, 0)
	otherPrimary := ui.Ctrl | ui.Super
	otherPrimary &^= ui.Cmd
	for _, mods := range []ui.Modifiers{ui.Alt, otherPrimary} {
		if selection.Click(2, order, mods) || selection.Has(2) || !selection.Has(1) {
			t.Errorf("unsupported modifier %v changed the selection or triggered a plain action", mods)
		}
	}
	if selection.Click(3, order, 0) || selection.Has(3) {
		t.Fatal("non-visible row was clicked")
	}
	selection.Clear()
	if len(selection.Visible(order)) != 0 {
		t.Fatal("selection not cleared")
	}
}

func TestSelectionContextMenuPreservesMultiSelection(t *testing.T) {
	order := []string{"a", "b", "c", "d"}
	var selection Selection[string]
	selection.Click("a", order, 0)
	selection.Click("c", order, ui.Shift)
	if got := selection.MenuTargets("d", order); !slices.Equal(got, []string{"d"}) || selection.Has("d") {
		t.Fatalf("keyboard menu changed selection or targeted %v", got)
	}
	if got := selection.Context("b", order); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Fatalf("context on selected row = %v, want [a b c]", got)
	}
	if got := selection.Context("d", order); !slices.Equal(got, []string{"d"}) {
		t.Fatalf("context on unselected row = %v, want [d]", got)
	}
	if got := selection.Visible(order); !slices.Equal(got, []string{"d"}) {
		t.Fatalf("selection after unselected context click = %v, want [d]", got)
	}
}
