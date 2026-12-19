//go:build mygo1

package settings

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func newScreen(t *testing.T, page *View, w, h float32, reduced bool) *ui.Tester {
	v := ui.NewTesterWith(func() {
		ui.Column().Style(s.Size(s.Fill)).Children(func() { page.Draw(ui.Current()) })
	}, w, h, ui.TesterOptions{ReduceMotion: reduced})
	t.Cleanup(v.Close)
	return v
}

func hasAccess(v *ui.Tester, name string) bool { _, ok := v.AccessNamed(name); return ok }
func scroll(v *ui.Tester, x, y, dy float32)    { v.Scroll(ui.Point{X: x, Y: y}, 0, dy) }

func tap(t *testing.T, v *ui.Tester, labels ...string) {
	t.Helper()
	for _, label := range labels {
		if err := v.Click(label); err != nil {
			t.Fatalf("%v: %v", err, v.Texts())
		}
	}
}

func expireWarning(v *ui.Tester) {
	// A pointer over the composition warning pauses its dismissal timer.
	v.MoveTo(ui.Point{})
	v.Advance(5 * time.Second)
}

func checkBindings(t *testing.T, v *ui.Tester) {
	t.Helper()
	if len(v.Untracked()) != 0 {
		t.Errorf("untracked reads %v", v.Untracked())
	}
	checkEffects(t, v)
}

// The viewport drawer reads motion preferences at overlay mount. Check the
// page's reads before opening it, and effect lifetimes across the whole flow.
func checkEffects(t *testing.T, v *ui.Tester) {
	t.Helper()
	if len(v.OwnedWrites()) != 0 || len(v.StaticEffects()) != 0 {
		t.Errorf("owned writes %v, static effects %v", v.OwnedWrites(), v.StaticEffects())
	}
}

func TestConnectionEditorsKeepCompositionAndDraft(t *testing.T) {
	page := New(t.Context(), nil, "models", nil, func() {})
	defer page.Close()
	v := newScreen(t, page, 390, 960, true)
	tap(t, v, "Add channel", "Channel name")
	v.Type("My ")
	v.Compose("zhong", 5)
	tap(t, v, "Save")
	if page.notice != "" || !v.Focused("Channel name") || page.page != "connection" {
		t.Fatal("save submitted an incomplete name or lost focus")
	}
	v.Type("中")
	expireWarning(v)
	tap(t, v, "Save")
	if page.notice == "" || !v.HasText(page.notice) || !v.Focused("Channel name") {
		t.Fatal("validation replaced the editor or failed to update the warning")
	}
	v.Type("!")
	checkBindings(t, v)
	tap(t, v, "Protocol", "Anthropic Messages", "Endpoint")
	v.Type("https://example.test")
	tap(t, v, "Request headers")
	v.Type("X-Test: ")
	v.Compose("wen", 3)
	tap(t, v, "Save")
	if page.page != "connection" || !v.Focused("Request headers") {
		t.Fatal("save submitted incomplete headers or lost focus")
	}
	v.Type("文")
	expireWarning(v)
	tap(t, v, "Save")
	if page.page != "channel" || page.provider["name"] != "My 中!" || page.provider["api"] != "anthropic" || child(page.provider, "headers")["X-Test"] != "文" {
		t.Fatalf("draft not committed: %s %s", page.page, page.notice)
	}
	checkEffects(t, v)
}

func TestModelEditorsAndDiscovery(t *testing.T) {
	page := New(t.Context(), nil, "models", nil, func() {})
	defer page.Close()
	v := newScreen(t, page, 390, 1080, true)
	tap(t, v, sampleProvider, "Add model", "Model ID")
	v.Type("example")
	v.Compose("yi", 2)
	tap(t, v, "Save")
	if page.page != "model" || !v.Focused("Model ID") {
		t.Fatal("the header submitted during composition")
	}
	v.Type("一")
	expireWarning(v)
	tap(t, v, "Reasoning")
	checkBindings(t, v)
	tap(t, v, "Default reasoning", "Level or token budget")
	v.Type("409")
	v.Resize(430, 980)
	if !v.Focused("Level or token budget") {
		t.Fatal("resize replaced the effort editor")
	}
	v.Compose("6", 1)
	tap(t, v, "Add level")
	if len(choices(page.model.draft, "efforts")) != 0 || !v.Focused("Level or token budget") {
		t.Fatal("a partial effort budget was accepted")
	}
	v.Type("6")
	expireWarning(v)
	tap(t, v, "Add level", "4096", "Save")
	if page.page != "channel" || !v.HasText("example一") {
		t.Fatalf("missing saved model: %v", v.Texts())
	}
	tap(t, v, "Discover models", "gpt-4.1", "Search models")
	v.Type("5.4")
	if v.HasText("gpt-4.1") || !v.Focused("Search models") {
		t.Fatal("discovery did not filter in place")
	}
	tap(t, v, "gpt-5.4", "Add selected")
	if page.page != "channel" || !v.HasText("gpt-4.1") || !v.HasText("gpt-5.4") {
		t.Fatalf("selection lost across filtering: %v", v.Texts())
	}
	checkEffects(t, v)
}

func TestMountedSettingsReceivesHostChanges(t *testing.T) {
	client := &fixture{make(chan obj, 3), make(chan obj, 3), make(chan struct{}, 3)}
	updates := make(chan func(), 3)
	post := func(fn func()) { updates <- fn }
	await := func(v *ui.Tester) {
		t.Helper()
		select {
		case fn := <-updates:
			fn()
			v.Frame()
		case <-time.After(2 * time.Second):
			t.Fatal("missing host update")
		}
	}
	page := New(t.Context(), client, "models", post, func() {})
	defer page.Close()
	v := newScreen(t, page, 390, 844, true)
	client.reply <- obj{"kind": "providers", "data": []obj{SampleChannel()}}
	await(v)
	tap(t, v, sampleProvider)
	if !page.Back() {
		t.Fatal("host back did not pop the channel")
	}
	v.Frame()
	tap(t, v, "Refresh")
	client.reply <- obj{"kind": "providers", "data": []obj{}}
	await(v)
	if v.HasText(sampleProvider) || !v.HasText("No model channels") {
		t.Fatalf("refresh retained the old list: %v", v.Texts())
	}
	checkBindings(t, v)

	usage := New(t.Context(), client, "usage", post, func() {})
	defer usage.Close()
	u := newScreen(t, usage, 390, 844, true)
	if !u.HasText("Loading usage") {
		t.Fatal("missing initial usage state")
	}
	await(u)
	if u.HasText("Loading usage") || !u.HasText("Total tokens") {
		t.Fatalf("missing usage report: %v", u.Texts())
	}
	checkBindings(t, u)
}
