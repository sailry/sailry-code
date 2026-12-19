//go:build !mygo1

package form

import "github.com/egoist/mygo/ui"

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

func (f *Fields) IsComposing() bool { return f.Composing }
