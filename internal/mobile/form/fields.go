// Package form coordinates text input with native mobile keyboards.
package form

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

// Fields belongs to one form in one view pass. An IME can display a word
// before it reaches its binding. Never submit the preceding prefix alone.
type Fields struct {
	Composing bool
}

// Input also serves live filters and numeric fields that never submit a form.
func Input(c *ui.Context, value *string) ui.Element {
	return editor(c, value, false)
}

func editor(c *ui.Context, value *string, multiline bool) ui.Element {
	var input ui.Element
	if multiline {
		// Inset the ends around rounded corners, keeping the thumb at
		// the field edge independently of the text padding.
		input = ui.TextArea(c, value).ScrollbarInsets(9, 3)
	} else {
		input = ui.TextInput(c, value)
	}
	// Avoid speculative replacements of names, code and the last word on
	// Android. Input methods such as Pinyin can still choose candidates.
	input.Autocorrect(false).Capitalize(ui.CapitalizeNone)
	// KeepFocus holds the old focus through the click. Request one fresh
	// layout once the system stops sending input to the removed field.
	if input.Focused() {
		input.OnUnmount(c.Services().Invalidate)
	} else {
		input.OnUnmount(nil)
	}
	return input
}

func (f *Fields) Editor(c *ui.Context, value *string, multiline bool) ui.Element {
	input := editor(c, value, multiline)
	if input.Composing() {
		f.Composing = true
	}
	return input
}

// Guard also works for a header action built before its fields. OnClick runs
// after the view has been constructed and its bound inputs applied.
func (f *Fields) Guard(c *ui.Context, submit func()) func() {
	return func() {
		if f.Composing {
			c.Toast(i18n.T("form_finish_composing"))
			return
		}
		submit()
	}
}
