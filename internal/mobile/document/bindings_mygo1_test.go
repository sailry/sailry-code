//go:build mygo1

package document

import (
	"bytes"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

func checkBindings(t testing.TB, screen *ui.Tester) {
	t.Helper()
	if len(screen.Untracked()) != 0 || len(screen.OwnedWrites()) != 0 || len(screen.StaticEffects()) != 0 {
		t.Errorf("untracked reads %v, owned writes %v, static effects %v", screen.Untracked(), screen.OwnedWrites(), screen.StaticEffects())
	}
}

func TestReaderModeOnMountAndReturn(t *testing.T) {
	for _, body := range []Content{{Format: Markdown, Text: "# Heading"}, {Format: HTML, Text: "<h1>Heading</h1>"}} {
		t.Run(body.Text, func(t *testing.T) {
			r := Reader{ShowSource: true}
			mounted := ui.NewSignal(true)
			screen := columnTester(t, func(c *ui.Context, _ ui.Element) {
				ui.Show(mounted, func() {
					r.Toggle(c)
					r.View(c, nil, body, Links{})
				})
			}, 390, 640)
			preview := "Heading"
			if body.Format == HTML {
				preview = "Couldn't load preview"
			}
			check := func(source bool) {
				t.Helper()
				screen.Frame()
				if r.ShowSource != source || screen.HasExactText(body.Text) != source || screen.HasExactText(preview) == source || !screen.HasExactText(toggleTitle(source)) {
					t.Fatalf("source=%v, got %v", source, screen.Texts())
				}
				checkBindings(t, screen)
			}
			check(true)
			mounted.Set(false)
			screen.Frame()
			r.ShowSource = false
			mounted.Set(true)
			check(false)
			screen.SetDark(true)
			check(false)
			if err := screen.Click("Source"); err != nil {
				t.Fatal(err)
			}
			check(true)
			mounted.Set(false)
			screen.Frame()
			mounted.Set(true)
			check(true)
			if err := screen.Click("Preview"); err != nil {
				t.Fatal(err)
			}
			check(false)
		})
	}
}

func TestStandaloneMarkdownThemeLifetime(t *testing.T) {
	light, dark := ui.LightTheme(), ui.DarkTheme()
	dark.Radius = light.Radius + 5
	var opts *markdown.Options
	mounted := ui.NewSignal(true)
	v := columnTester(t, func(c *ui.Context, col ui.Element) {
		c.SetThemes(light, dark)
		ui.Show(mounted, func() {
			opts = Links{}.Markdown(c, col)
			markdown.View("Paragraph", opts)
		})
	}, 320, 480)
	v.SetDark(false)
	v.Frame()
	initial := opts.Theme
	if initial.CodeBlockRadius != markdown.DefaultTheme(light).CodeBlockRadius {
		t.Fatal("missing initial theme")
	}
	v.SetDark(true)
	v.Frame()
	if opts.Theme != initial || initial.CodeBlockRadius != markdown.DefaultTheme(dark).CodeBlockRadius {
		t.Fatal("mounted Markdown options did not follow the theme")
	}
	mounted.Set(false)
	v.Frame()
	v.SetDark(false)
	v.Frame()
	if initial.CodeBlockRadius != markdown.DefaultTheme(dark).CodeBlockRadius {
		t.Fatal("removed Markdown still follows the theme")
	}
	checkBindings(t, v)
}

func TestReaderThemeChangesInPlace(t *testing.T) {
	light, dark := ui.LightTheme(), ui.DarkTheme()
	for _, body := range []Content{{Format: Markdown, Text: "# Heading\n\nParagraph"}, {Format: HTML, Text: "<p>Preview</p>"}} {
		t.Run(body.Text, func(t *testing.T) {
			var r Reader
			mounts := 0
			v := columnTester(t, func(c *ui.Context, _ ui.Element) {
				c.SetThemes(light, dark)
				mounts++
				r.View(c, nil, body, Links{})
			}, 320, 480)
			v.SetDark(false)
			v.Advance(time.Second)
			before := bytes.Clone(v.Image().Pix)
			v.SetDark(true)
			v.Advance(time.Second)
			if mounts != 1 || bytes.Equal(before, v.Image().Pix) {
				t.Fatal("theme change did not update the mounted preview")
			}
			fresh := columnTester(t, func(c *ui.Context, _ ui.Element) {
				c.SetTheme(dark)
				new(Reader).View(c, nil, body, Links{})
			}, 320, 480)
			fresh.Advance(time.Second)
			if !bytes.Equal(v.Image().Pix, fresh.Image().Pix) {
				t.Fatal("theme switch differs from a fresh dark preview")
			}
			checkBindings(t, v)
		})
	}
}
