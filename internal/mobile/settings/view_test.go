package settings

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestDemoSettings(t *testing.T) {
	closed := false
	v := New(t.Context(), nil, "models", nil, func() { closed = true })
	defer v.Close()
	uiTest := ui.NewTester(func(c *ui.Context) { ui.Column(c).Fill().Children(func() { v.Draw(c) }) }, 375, 860)
	tap := func(title string) {
		t.Helper()
		if err := uiTest.Click(title); err != nil {
			t.Fatalf("%v in %s: %v", err, v.page, uiTest.Texts())
		}
	}
	tap(sampleProvider)
	tap(sampleModel)
	if v.page != "model" {
		t.Fatalf("model did not open: %v", uiTest.Texts())
	}
	if a, ok := uiTest.AccessByRole(ui.RoleButton, "Text"); !ok || a.Offscreen || a.Bounds.H < 44 {
		t.Fatalf("input capability target: %+v", a)
	}
	tap("Back")
	tap("Add model")
	tap("Back")
	tap("Channel settings")
	tap("Back")
	tap("Discover models")
	if a, ok := uiTest.AccessByRole(ui.RoleTextField, "Search models"); !ok || a.Offscreen || a.Bounds.H < 44 {
		t.Fatalf("catalog search target: %+v", a)
	}
	if len(v.catalog) != 2 {
		t.Fatal("missing demo catalog")
	}
	tap("Back")
	tap("Remove channel")
	tap("Cancel")
	tap("Back")
	tap("Add channel")
	tap("Back")
	tap("Back")
	if !closed {
		t.Fatal("back did not leave the settings page")
	}
	v = New(t.Context(), nil, "usage", nil, func() {})
	defer v.Close()
	uiTest.Frame()
	if a, ok := uiTest.AccessByRole(ui.RoleTab, "24h"); !ok || a.Offscreen || a.Bounds.H < 44 || a.Bounds.W < 44 {
		t.Fatalf("usage tab target: %+v", a)
	}
	tap("24h")
	if v.usage.days != 1 || cacheRate(child(v.usage.report, "totals")) != "80.0%" {
		t.Fatal("incorrect offline sample")
	}
}

func TestModelDraftAndMetadata(t *testing.T) {
	v := New(t.Context(), nil, "models", nil, func() {})
	defer v.Close()
	v.provider = v.providers[0]
	caps := obj{"persistent": obj{"budget_seconds": 90}, "efforts": []any{"default", "low", "high"}, "default_effort": "high"}
	m := configure(obj{"id": "native", "display_name": "Remote", "capabilities": caps, "context": 400000})
	if m["default_effort"] != "high" || len(choices(m, "efforts")) != 2 || len(choices(caps, "efforts")) != 3 {
		t.Fatalf("efforts = %v", m)
	}
	v.provider = replace(v.provider, "", m)
	v.openModel(m)
	setFlag(v.model.draft, "tools", false)
	if caps["tools"] != nil || child(child(v.model.draft, "capabilities"), "persistent") == nil {
		t.Fatal("mutated discovery or lost metadata")
	}
	v.model.preferred = true
	v.saveModel()
	if str(v.provider, "default_model") != "native" {
		t.Fatal("lost default")
	}
	v.openModel(m)
	v.model.id = "gpt-5.4-mini"
	v.saveModel()
	if v.notice == "" || v.page != "model" {
		t.Fatal("duplicate identifier accepted")
	}
	v.model.id = "renamed"
	v.saveModel()
	next := items(v.provider, "models")[2]
	if str(v.provider, "default_model") != "renamed" || next["display_name"] != nil || next["capabilities"] != nil {
		t.Fatal("renamed model retained stale metadata")
	}
	p := replace(v.provider, "renamed", nil)
	if p["default_model"] != sampleModel {
		t.Fatal("removed default did not fall back")
	}
	var decoded protocol.ConversationProvider
	if err := json.Unmarshal([]byte(wire.Encode(p)), &decoded); err != nil {
		t.Fatal(err)
	}
}

func TestNewChannel(t *testing.T) {
	v := New(t.Context(), nil, "models", nil, func() {})
	defer v.Close()
	v.provider = newChannel()
	v.openConnection()
	v.edit.name = "Azure"
	v.edit.endpoint = "https://demo.example"
	v.edit.key = "test-secret"
	v.edit.api = "azure_open_ai"
	v.edit.version = "2025-01-01"
	v.edit.headers = "invalid"
	v.saveConnection()
	if v.notice == "" || v.edit.key == "" {
		t.Fatal("lost draft after invalid input")
	}
	v.edit.headers = "X-Client: demo"
	v.saveConnection()
	if v.edit.key != "" || v.provider["credential"] == nil || v.page != "channel" {
		t.Fatal("failed to save channel")
	}
	p := maps.Clone(v.provider)
	delete(p, "credential")
	var decoded protocol.ConversationProvider
	if err := json.Unmarshal([]byte(wire.Encode(p)), &decoded); err != nil {
		t.Fatal(err)
	}
}

func TestUsageCacheAndRanges(t *testing.T) {
	m := obj{"responses": 2, "tokens": obj{"input": 100, "cached_input": 75}}
	if cacheRate(m) != "—" {
		t.Fatal("cache coverage assumed")
	}
	m["cache_read_responses"] = 2
	if cacheRate(m) != "75.0%" {
		t.Fatal("wrong rate")
	}
	m["incomplete_token_responses"] = 1
	if cacheRate(m) != "—" {
		t.Fatal("partial coverage reported")
	}
	now := time.Date(2026, 1, 4, 23, 50, 0, 0, time.FixedZone("local", 8*3600))
	for _, days := range []int{1, 7, 30, 90, 365} {
		q := usage{days: days, mode: "model"}.query(now)
		if q.EndMs != now.Add(time.Minute*10).UnixMilli() || q.EndMs-q.StartMs != int64(days)*86400000 || q.UtcOffsetMinutes != 480 {
			t.Fatalf("range = %+v", q)
		}
	}
}

type fixture struct {
	calls   chan obj
	reply   chan obj
	stopped chan struct{}
}

func (f *fixture) Command(ctx context.Context, data obj) (obj, error) {
	f.calls <- data
	select {
	case res := <-f.reply:
		if res == nil {
			return nil, errors.New("network")
		}
		return res, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (f *fixture) Watch(ctx context.Context, args obj, update func(obj)) error {
	f.calls <- args
	update(obj{"report": obj{"totals": obj{"responses": 1}}})
	<-ctx.Done()
	f.stopped <- struct{}{}
	return ctx.Err()
}

func TestSettingsLifecycle(t *testing.T) {
	f := &fixture{make(chan obj, 3), make(chan obj, 3), make(chan struct{}, 3)}
	updates := make(chan func(), 3)
	post := func(fn func()) { updates <- fn }
	await := func() {
		t.Helper()
		select {
		case fn := <-updates:
			fn()
		case <-time.After(2 * time.Second):
			t.Fatal("missing update")
		}
	}
	v := New(t.Context(), f, "models", post, func() {})
	defer v.Close()
	p := newChannel()
	p["name"], p["revision"], p["endpoint"] = "Demo", 5, "https://example.test"
	f.reply <- obj{"kind": "providers", "data": []obj{p}}
	await()
	if (<-f.calls)["kind"] != "list_providers" {
		t.Fatal("wrong list operation")
	}
	v.provider = v.providers[0]
	v.openConnection()
	v.edit.name = "Updated"
	v.saveConnection()
	v.saveConnection()
	f.reply <- nil
	await()
	req := child(<-f.calls, "data")
	if integer(req["expected_revision"]) != 5 || req["secret"] != nil || len(f.calls) > 0 || v.notice == "" || v.edit.name != "Updated" || p["name"] != "Demo" {
		t.Fatal("incorrect revision, duplicate submission or dropped draft")
	}
	v.saveConnection()
	saved := maps.Clone(p)
	saved["name"], saved["revision"] = "Canonical", 6
	f.reply <- obj{"kind": "provider", "data": saved}
	await()
	<-f.calls
	if v.provider["name"] != "Canonical" || v.provider["revision"] != 6 {
		t.Fatal("did not adopt host revision")
	}
	u := New(t.Context(), f, "usage", post, func() {})
	defer u.Close()
	var q protocol.UsageQuery
	if err := json.Unmarshal([]byte(str(<-f.calls, "query")), &q); err != nil {
		t.Fatal(err)
	}
	u.Close()
	await()
	if u.usage.report != nil {
		t.Fatal("stale update after close")
	}
	select {
	case <-f.stopped:
	case <-time.After(time.Second):
		t.Fatal("observer still running")
	}
}

func TestProviderCatalogRetainsHostDataAndDropsSecrets(t *testing.T) {
	v := New(t.Context(), nil, "models", nil, func() {})
	defer v.Close()
	budget := obj{"budget": json.Number("4096")}
	m := configure(obj{"id": "studio", "capabilities": obj{"efforts": []any{"low", budget}, "default_effort": obj{"budget": 4096}}})
	p := obj{"id": "local", "revision": 1, "name": "Studio", "models": []any{m}}
	expected := wire.Encode(p)
	p["secret"] = "discard"
	v.loaded(obj{"kind": "providers", "data": []any{p}})
	if got, ok := p["models"].([]obj); !ok || len(got) != 1 || wire.EffortLabel(got[0]["default_effort"]) != "4096" || wire.Encode(p) != expected {
		t.Fatal("loading the channel changed the stored model or exposed a secret")
	}
}
