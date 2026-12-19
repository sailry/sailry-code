//go:build mygo1

package form

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Fields belongs to one mounted form. Its actions may outlive individual
// editors, for example when a section of the form is replaced.
type Fields struct {
	marked *ui.Signal[int]
}

// Input binds the native editor directly to the committed text. Keep the
// signal and editor mounted across edits to preserve selection and undo.
func Input(value *ui.Signal[string]) *ui.TextInputElement {
	return ui.TextInput(value).Autocorrect(false).Capitalize(ui.CapitalizeNone)
}

func (f *Fields) Input(value *ui.Signal[string]) *ui.TextInputElement {
	input := Input(value)
	f.track(input.Composing)
	return input
}

func (f *Fields) TextArea(value *ui.Signal[string]) *ui.TextAreaElement {
	area := ui.TextArea(value).Autocorrect(false).Capitalize(ui.CapitalizeNone)
	area.ScrollbarInsets(s.Pad(9, 3))
	f.track(area.Composing)
	return area
}

func (f *Fields) count() *ui.Signal[int] {
	if f.marked == nil {
		f.marked = ui.NewSignal(0)
	}
	return f.marked
}

// IsComposing is tracked, including when the action mounts before the fields.
func (f *Fields) IsComposing() bool { return f.count().Get() != 0 }

func (f *Fields) track(composing func() bool) {
	count := f.count()
	ui.Watch(composing, func(marked, _ bool) {
		if marked {
			count.Set(count.Peek() + 1)
			// The watch's previous application is cleaned up both when the
			// IME finishes and when the field disappears mid-composition.
			ui.OnCleanup(func() { count.Set(count.Peek() - 1) })
		}
	})
}
