package settings

import (
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

func newScreen(t *testing.T, page *View, w, h float32, reduced bool) *ui.Tester {
	v := ui.NewTesterWith(func() {
		ui.Column().Style(s.Size(s.Fill)).Children(func() { page.Draw(ui.Current()) })
	}, w, h, ui.TesterOptions{ReduceMotion: reduced})
	t.Cleanup(func() {
		v.Close()
		checkBindings(t, v)
	})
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
	for kind, sites := range map[string][]string{
		"untracked read": v.Untracked(), "owned write": v.OwnedWrites(),
		"static effect": v.StaticEffects(), "store write": v.StoreWrites(),
		"disposed memo": v.DisposedMemos(),
	} {
		if len(sites) != 0 {
			t.Errorf("%s (%d), first at %s", kind, len(sites), sites[0])
		}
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
	v.Type("★")
	expireWarning(v)
	tap(t, v, "Save")
	if page.notice == "" || !v.HasText(page.notice) || !v.Focused("Channel name") {
		t.Fatal("validation replaced the editor or failed to update the warning")
	}
	v.Type("!")
	tap(t, v, "Protocol", "Anthropic Messages", "Endpoint")
	v.Type("https://example.test")
	tap(t, v, "Request headers")
	v.Type("X-Test: ")
	v.Compose("wen", 3)
	tap(t, v, "Save")
	if page.page != "connection" || !v.Focused("Request headers") {
		t.Fatal("save submitted incomplete headers or lost focus")
	}
	v.Type("♫")
	expireWarning(v)
	tap(t, v, "Save")
	if page.page != "channel" || page.provider["name"] != "My ★!" || page.provider["api"] != "anthropic" || child(page.provider, "headers")["X-Test"] != "♫" {
		t.Fatalf("draft not committed: %s %s", page.page, page.notice)
	}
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
	v.Type("♪")
	expireWarning(v)
	tap(t, v, "Reasoning")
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
	if page.page != "channel" || !v.HasText("example♪") {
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
}

func TestUsageReportRefreshPreservesScroll(t *testing.T) {
	page := New(t.Context(), nil, "usage", nil, func() {})
	defer page.Close()
	v := newScreen(t, page, 390, 740, true)
	publish := func(n int) {
		page.usage.groups = make([]obj, 50)
		for i := range page.usage.groups {
			page.usage.groups[i] = obj{"name": fmt.Sprintf("Group %02d (%d)", i, n), "metrics": obj{"tokens": obj{"input": n}}}
		}
		page.publishUsage()
		v.Frame()
		v.Advance(time.Second)
	}
	publish(1)
	scroll(v, 190, 540, 720)
	v.Advance(time.Second)
	before, ok := v.Find("Group 12 (1)")
	if !ok || before.Y < 100 || before.Y > 700 {
		t.Fatalf("did not reach ranking: %v %v", before, v.Texts())
	}
	publish(2)
	after, ok := v.Find("Group 12 (2)")
	if !ok || before.Y != after.Y {
		t.Fatalf("report update moved group: %v -> %v", before, after)
	}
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
}

func TestUsageReportReplaysKeepRowsMounted(t *testing.T) {
	page := New(t.Context(), nil, "usage", nil, func() {})
	defer page.Close()
	v := newScreen(t, page, 390, 1360, true)
	v.Frame()
	if !v.HasText("Total tokens") || !v.HasText("GPT-6.3") {
		t.Fatalf("usage rows not visible: %v", v.Texts())
	}
	q := page.usage.query(time.Now())
	before := len(v.Remakes())
	bindings := v.Stats().Bindings
	for range 4 {
		page.usage.accept(sample(q, page.usage.days), q)
		page.publishUsage()
		v.Frame()
	}
	if v.Stats().Bindings != bindings {
		t.Errorf("equal report reran %d bindings", v.Stats().Bindings-bindings)
	}
	for _, run := range v.Remakes()[before:] {
		if run.Remade() {
			t.Errorf("equal usage publication replaced %d elements at %s", run.Made, run.At)
		}
	}

	before = len(v.Remakes())
	report := sample(q, page.usage.days)
	items(report, "groups")[0]["name"] = "Changed"
	child(report, "totals")["responses"] = int64(919)
	child(child(items(report, "days")[0], "metrics"), "tokens")["input"] = int64(23191)
	page.usage.accept(report, q)
	page.publishUsage()
	v.Frame()
	if !v.HasText("GPT-6.3") || !v.HasText("Changed") || !v.HasText("919") {
		t.Fatalf("changed ranking missing: %q", v.Texts())
	}
	for _, run := range v.Remakes()[before:] {
		if run.Remade() {
			t.Fatalf("one ranking row replaced %d elements at %s", run.Made, run.At)
		}
	}
}

func TestProviderRefreshPreservesRowsAndOpensLatestRevision(t *testing.T) {
	page := New(t.Context(), nil, "models", nil, func() {})
	defer page.Close()
	refresh := func(revision int) {
		channels := make([]obj, 20)
		for i := range channels {
			channel := SampleChannel()
			channel["id"], channel["name"], channel["revision"] = fmt.Sprint(i), fmt.Sprintf("Provider %02d", i), revision
			channels[i] = channel
		}
		page.loaded(obj{"kind": "providers", "data": channels})
		page.publish()
	}
	refresh(1)
	v := newScreen(t, page, 390, 844, true)
	scroll(v, 190, 540, 580)
	v.Advance(time.Second)
	const target = "Provider 12"
	before, ok := v.Find(target)
	if !ok {
		t.Fatalf("did not reach %s: %v", target, v.Texts())
	}
	start := len(v.Remakes())
	for rev := 2; rev <= 5; rev++ {
		refresh(rev)
		v.Frame()
	}
	for _, run := range v.Remakes()[start:] {
		if run.Remade() {
			t.Errorf("provider refresh replaced %d elements at %s", run.Made, run.At)
		}
	}
	if after, ok := v.Find(target); !ok || after.Y != before.Y {
		t.Fatalf("provider refresh changed scroll offset: %v -> %v", before, after)
	}
	tap(t, v, target)
	if page.provider["revision"] != 5 || page.provider["name"] != target {
		t.Fatal("opened a stale provider after refresh")
	}
}

func TestUsagePeriodAndGroupSwitchKeepControls(t *testing.T) {
	page := New(t.Context(), nil, "usage", nil, func() {})
	defer page.Close()
	v := newScreen(t, page, 390, 1360, true)
	v.Advance(time.Second)
	for _, period := range []string{"24h", "30d", "1y", "7d"} {
		before := v.Stats().Made
		tap(t, v, period)
		v.Advance(time.Second)
		if made := v.Stats().Made - before; made != 0 || !v.HasText("Token trend") {
			t.Fatalf("period %s rebuilt %d nodes or lost chart", period, made)
		}
	}
	for _, group := range []string{"Projects", "Models"} {
		before := v.Stats().Made
		tap(t, v, group)
		v.Advance(time.Second)
		if made := v.Stats().Made - before; made != 0 {
			t.Fatalf("equal-length group switch rebuilt %d nodes", made)
		}
	}
}

func TestUsageNarrowPartialEstimate(t *testing.T) {
	defer i18n.Set(i18n.Language())
	for _, lang := range []string{"en", "zh-CN"} {
		i18n.Set(lang)
		page := New(t.Context(), nil, "usage", nil, func() {})
		defer page.Close()
		totals := child(page.usage.report, "totals")
		totals["responses"] = 44322
		totals["cost"] = obj{"usd_micros": int64(7772800000), "responses": 40000}
		totals["tokens"] = obj{"input": int64(4970000000), "output": 40000000, "reasoning": 500000}
		totals["throughput"] = obj{"elapsed_us": 100000000, "output_tokens": 3681, "responses": 1}
		page.usage.groups[0]["name"] = "team@example.com"
		v := newScreen(t, page, 320, 940, true)
		v.Advance(time.Second)
		for _, label := range []string{i18n.T("usage_partial_cost"), "$7772.80", "44,322", "36.81 tok/s", "<1%", "team@example.com"} {
			r, ok := v.Find(label)
			if !ok || r.H > 33 || r.X < 16 || r.X+r.W > 304 {
				t.Fatalf("%s: missing or clipped %q at %+v", lang, label, r)
			}
		}
	}
}
