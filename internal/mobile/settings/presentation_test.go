package settings

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestProviderSheetsPreserveEditsAndRespectManagedChannels(t *testing.T) {
	state := obj{}
	v := New(t.Context(), nil, "models", nil, func() {})
	defer v.Close()
	v.UseSample(state)
	tester := ui.NewTesterWith(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { v.Draw(c) })
	}, 390, 844, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tester.SetInsets(48, 0, 34, 0)
	tap := func(title string) {
		t.Helper()
		if err := tester.Click(title); err != nil {
			t.Fatalf("%v on %s/%s: %v", err, v.page, v.sheet, tester.Texts())
		}
		tester.Frame()
	}
	tap("ChatGPT OAuth")
	for _, name := range []string{"Channel settings", "Add model", "Remove channel", "Discover models"} {
		if _, ok := tester.Access(name); ok {
			t.Fatalf("managed channel offers %s", name)
		}
	}
	tap("Back")
	tap("Studio API")
	tap("Channel settings")
	v.edit.name = "Draft name"
	tap("Protocol")
	tap("Anthropic Messages")
	if v.edit.api != "anthropic" || v.edit.name != "Draft name" || v.sheet != "" {
		t.Fatal("selecting a protocol lost the draft")
	}
	tap("Back")
	tap("GPT-6.3-Astra")
	tester.Scroll(150, 460, 0, 540)
	tester.Advance(300 * time.Millisecond)
	tap("Default reasoning")
	tap("high")
	if v.model.draft["default_effort"] != "high" || v.sheet != "" {
		t.Fatal("reasoning selection not applied to the draft")
	}
	tap("Remove model")
	tap("Cancel")
	if v.sheet != "" || v.page != "model" || v.model.draft["default_effort"] != "high" {
		t.Fatal("cancel discarded the model draft")
	}
	v.model.display = "My Astra"
	tap("Save")
	if v.page != "channel" || v.notice != "" {
		t.Fatalf("model save failed: %s", v.notice)
	}
	reopened := New(t.Context(), nil, "models", nil, func() {})
	defer reopened.Close()
	reopened.UseSample(state)
	m := items(reopened.providers[1], "models")[1]
	if m["display_name"] != "My Astra" || m["default_effort"] != "high" {
		t.Fatal("sample settings did not survive navigation")
	}
}

func TestUsageGroupsAndTokenBreakdown(t *testing.T) {
	metrics := obj{"tokens": obj{"input": 70, "output": 30, "reasoning": 8}}
	if got := tokenParts(metrics); got != [3]int64{70, 22, 8} || tokenTotal(metrics) != 100 {
		t.Fatalf("reasoning counted twice: %v", got)
	}
	u := usage{days: 7, mode: "model"}
	q := u.query(time.Now())
	report := sample(q, 7)
	u.accept(report, q)
	if len(u.groups) != 3 || len(u.trend) != 7 || u.peak == 0 {
		t.Fatal("missing model ranking or trend")
	}
	var sum int64
	for _, g := range u.groups {
		sum += tokenTotal(child(g, "metrics"))
	}
	if sum != tokenTotal(child(report, "totals")) {
		t.Fatalf("sample groups total %d differs from summary", sum)
	}
	u.accept(obj{"totals": obj{}}, q)
	if len(u.trend) != 0 || len(u.groups) != 0 || u.peak != 0 || u.from != "" || u.to != "" {
		t.Fatal("empty report kept the previous chart")
	}
}
