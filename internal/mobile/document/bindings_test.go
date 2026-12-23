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
			opts = Links{}.Markdown(c)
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

func TestReaderRetainsMarkdownAcrossPaletteUpdates(t *testing.T) {
	content := Content{Format: Markdown, Text: "# Report\n\n[Link](guide.md) and **bold**\n\n|a|b|\n|---|---|\n|1|2|\n\n```go\nfunc main() {}\n```\n\n![Diagram](test.png)"}
	theme := ui.NewSignal(ui.LightTheme())
	var r Reader
	screen := columnTester(t, func(c *ui.Context, _ ui.Element) {
		ui.Watch(theme.Get, func(next, _ *ui.Theme) { c.SetTheme(next) })
		r.View(c, nil, content, Links{})
	}, 390, 660)
	screen.Advance(time.Second)
	before := len(screen.Remakes())
	for range 4 {
		cloned := *theme.Peek()
		cloned.Radius++
		theme.Set(&cloned)
		screen.Frame()
	}
	dark := ui.DarkTheme()
	theme.Set(dark)
	screen.Advance(time.Second)
	for _, change := range screen.Remakes()[before:] {
		if change.Remade() {
			t.Errorf("palette update replaced %d nodes at %s", change.Made, change.At)
		}
	}
	fresh := columnTester(t, func(c *ui.Context, _ ui.Element) {
		c.SetTheme(dark)
		new(Reader).View(c, nil, content, Links{})
	}, 390, 660)
	fresh.Advance(time.Second)
	if !bytes.Equal(screen.Image().Pix, fresh.Image().Pix) {
		t.Fatal("palette update differs from fresh table, image and code preview")
	}
	checkBindings(t, screen)
}

func TestHTMLReloadsOnlyWhenEmbeddedStyleChanges(t *testing.T) {
	const source = "<h1>Report</h1>"
	theme := ui.NewSignal(ui.LightTheme())
	var pages []string
	screen := columnTester(t, func(c *ui.Context, _ ui.Element) {
		ui.Watch(theme.Get, func(next, _ *ui.Theme) { c.SetTheme(next) })
		state := &browser{source: source}
		state.watchHTML(c, func(html string) { pages = append(pages, html) })
	}, 390, 660)
	screen.Frame()
	for range 4 {
		other := *theme.Peek()
		other.Radius++
		other.FontSize++
		theme.Set(&other)
		screen.Frame()
	}
	if len(pages) != 1 {
		t.Fatalf("same CSS loaded the page %d times", len(pages))
	}
	changed := *theme.Peek()
	changed.Accent = ui.DarkTheme().Text
	theme.Set(&changed)
	screen.Frame()
	if len(pages) != 2 || pages[0] == pages[1] {
		t.Fatal("new embedded color did not reload the page exactly once")
	}
	checkBindings(t, screen)
}
