// Package connectionselection handles desktop selection in the saved connection sidebars.
package connectionselection

import (
	"slices"

	"github.com/egoist/mygo/ui"
)

// Selection tracks the chosen rows and the starting point of a Shift range.
// Its zero value is ready to use. Callers supply the current visible row order.
type Selection[K comparable] struct {
	selected *ui.Set[K]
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
	rows := s.rows()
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
		span := order[min(start, end) : max(start, end)+1]
		if add {
			for _, row := range span {
				rows.Add(row)
			}
		} else {
			rows.Replace(span...)
		}
		return false
	}

	s.anchor, s.anchored = key, true
	if add {
		rows.Toggle(key)
	} else {
		rows.Replace(key)
	}
	return !add
}

func (s *Selection[K]) rows() *ui.Set[K] {
	if s.selected == nil {
		s.selected = ui.NewSet[K]()
	}
	return s.selected
}

// Has follows only this row's membership, even before the first gesture.
func (s *Selection[K]) Has(key K) bool { return s.rows().Has(key) }

// Visible returns the selected rows in visible order, without duplicates.
func (s *Selection[K]) Visible(order []K) []K {
	if s.rows().Len() == 0 {
		return nil
	}
	var rows []K
	seen := make(map[K]struct{}, s.rows().Len())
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

// MenuTargets resolves menu actions without changing selection while MyGo
// builds the menu. A keyboard menu can target a focused, unselected row.
func (s *Selection[K]) MenuTargets(key K, order []K) []K {
	if s.Has(key) {
		return s.Visible(order)
	}
	if slices.Contains(order, key) {
		return []K{key}
	}
	return nil
}

// Clear resets the selection and its range anchor.
func (s *Selection[K]) Clear() { var zero K; s.anchor, s.anchored = zero, false; s.rows().Clear() }

// Remove discards a row that is no longer available.
func (s *Selection[K]) Remove(key K) {
	s.rows().Delete(key)
	if s.anchored && s.anchor == key {
		s.anchored = false
	}
}
