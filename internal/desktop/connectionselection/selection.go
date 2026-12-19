//go:build !mygo1

// Package connectionselection handles desktop selection in the saved connection sidebars.
package connectionselection

import (
	"slices"

	"github.com/egoist/mygo/ui"
)

// Selection tracks the chosen rows and the starting point of a Shift range.
// Its zero value is ready to use. Callers supply the current visible row order.
type Selection[K comparable] struct {
	selected map[K]bool
	anchor   K
	anchored bool
}

// Click applies a row gesture and reports whether to also run the usual
// plain-click action (such as focusing an existing connection).
func (s *Selection[K]) Click(key K, order []K, mods ui.Modifiers) bool {
	end := slices.Index(order, key)
	if end < 0 || mods&^(ui.Cmd|ui.Shift) != 0 {
		return false
	}
	if s.selected == nil {
		s.selected = make(map[K]bool)
	}
	add := mods&ui.Cmd != 0
	if mods&ui.Shift != 0 {
		start := -1
		if s.anchored {
			start = slices.Index(order, s.anchor)
		}
		if start < 0 {
			start = end
			s.anchor, s.anchored = key, true
		}
		if !add {
			clear(s.selected)
		}
		for _, row := range order[min(start, end) : max(start, end)+1] {
			s.selected[row] = true
		}
		return false
	}

	s.anchor, s.anchored = key, true
	if !add {
		clear(s.selected)
	}
	if add && s.selected[key] {
		delete(s.selected, key)
	} else {
		s.selected[key] = true
	}
	return !add
}

// Has reports whether the row is selected.
func (s *Selection[K]) Has(key K) bool { return s.selected[key] }

// Visible returns the selected rows in visible order, without duplicates.
func (s *Selection[K]) Visible(order []K) []K {
	if len(s.selected) == 0 {
		return nil
	}
	var rows []K
	seen := make(map[K]struct{}, len(s.selected))
	for _, key := range order {
		if _, exists := seen[key]; !exists && s.Has(key) {
			rows = append(rows, key)
			seen[key] = struct{}{}
		}
	}
	return rows
}

// Context resolves the visible selected rows for a context menu opened on key.
// Right-clicking a row already in the selection preserves the multi-selection;
// right-clicking an unselected row replaces the selection with only that row.
func (s *Selection[K]) Context(key K, order []K) []K {
	if !s.Has(key) {
		s.Click(key, order, 0)
	}
	return s.Visible(order)
}

// Clear resets the selection and its range anchor.
func (s *Selection[K]) Clear() { *s = Selection[K]{} }

// Remove discards a row that is no longer available.
func (s *Selection[K]) Remove(key K) {
	delete(s.selected, key)
	if s.anchored && s.anchor == key {
		s.anchored = false
	}
}
