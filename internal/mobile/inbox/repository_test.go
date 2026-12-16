package inbox

import (
	"context"
	"errors"
	"testing"

	"github.com/sailry/sailry-code/internal/mobile/local"
)

func openRepo(t *testing.T, dir string) *Repository {
	t.Helper()
	db, err := local.Open(dir, "host/device", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	r := NewRepository(db)
	t.Cleanup(func() { r.Close() })
	return r
}

type seedClient struct {
	script
	seeds int
}

func (s *seedClient) SeedSnapshot(ctx context.Context, v record) error { s.seeds++; return nil }

func TestFirstReadIsOfflineAndRevocationPersists(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	client := &seedClient{}
	snapshot := record{"sessions": []record{{"id": "s", "revision": int64(3), "activity": record{"title": "phone", "run": record{"turn": "t", "status": "done"}}}}}
	r := openRepo(t, dir)
	r.saveDirectory(savedOverview{Snapshot: snapshot, Previews: map[string]preview{"s": {Text: "preview", Turn: "t", Status: "done", Updated: stamp(Chat{}).Updated}}})
	timeline := Timeline{Items: []Message{{Turn: "t", ID: "1", Text: "cached", Running: true, Calls: []record{{"command": "private"}}, Files: []Attachment{{Item: record{"id": "a", "secret": "x"}, Image: record{"private": true}}}}}, Connected: true}
	r.saveMessages(ctx, "s", timeline)
	r.Flush()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = openRepo(t, dir)
	cached := r.Restore(ctx, client)
	if client.seeds != 1 || cached.Connected || len(cached.Chats) != 1 || cached.Chats[0].Revision() != 3 || cached.Chats[0].Preview != "preview" {
		t.Fatalf("bad resume: %+v", cached)
	}
	client.views = []record{{"connected": false, "snapshot": record{"page": record{"session": "s"}}}}
	var pages []Timeline
	if err := r.Follow(ctx, client, cached.Chats[0], func(v Timeline) { pages = append(pages, v) }); err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || len(pages[0].Items) != 1 || pages[0].Connected {
		t.Fatalf("cache was overwritten: %+v", pages)
	}
	m := pages[0].Items[0]
	if m.Running || m.Text != "cached" || m.Calls != nil || m.Files[0].Item["secret"] != nil || m.Files[0].Image != nil || timeline.Items[0].Files[0].Image == nil {
		t.Fatal("unsafe disk projection or modified source")
	}
	client.views = []record{{"error": record{"code": "permission_denied"}}}
	if err := r.Watch(ctx, client, func(Overview) {}); !errors.Is(err, ErrAccessEnded) {
		t.Fatal("retained revoked access", err)
	}
	r.Close()
	r = openRepo(t, dir)
	if len(r.Restore(ctx, client).Chats) != 0 {
		t.Fatal("retained directory")
	}
	if _, ok := r.cached(ctx, "s"); ok {
		t.Fatal("retained message")
	}
}

func TestCacheMergeUsesLiveSuffix(t *testing.T) {
	old := savedTimeline{Items: []Message{{Turn: "old"}, {Turn: "shared", Text: "stale"}, {Turn: "gone"}}}
	live := Timeline{Items: []Message{{Turn: "shared", Text: "current"}}, Older: true}
	got := withEarlier(live, old)
	if len(got.Items) != 2 || got.Items[0].Turn != "old" || got.Items[1].Text != "current" {
		t.Fatal(got.Items)
	}
	live.Older = false
	if len(withEarlier(live, old).Items) != 1 {
		t.Fatal("resurrected removed prefix")
	}
}

// Force the write to pause between collecting its batch and starting SQLite.
// An evicted page must remain visible for the entire checkpoint.
type pauseWrite struct{ started, proceed chan struct{} }

func (b pauseWrite) MarshalJSON() ([]byte, error) {
	close(b.started)
	<-b.proceed
	return []byte("true"), nil
}

func TestEvictedPageAvailableDuringCheckpoint(t *testing.T) {
	r := openRepo(t, t.TempDir())
	ctx := t.Context()
	if err := r.db.Commit(ctx, map[string]any{"chat/one": savedTimeline{Session: "one", Items: []Message{{Text: "old"}}}}); err != nil {
		t.Fatal(err)
	}
	pause := pauseWrite{make(chan struct{}), make(chan struct{})}
	r.mu.Lock()
	r.stage("pause", pause)
	for _, id := range []string{"one", "two", "three", "four", "five", "six", "seven"} {
		page := savedTimeline{Session: id, Items: []Message{{Text: "new"}}}
		r.keep(page)
		r.stage("chat/"+id, page)
	}
	r.mu.Unlock()
	done := make(chan struct{})
	go func() { r.commit(); close(done) }()
	<-pause.started
	page, ok := r.cached(ctx, "one")
	close(pause.proceed)
	<-done
	if !ok || len(page.Items) != 1 || page.Items[0].Text != "new" {
		t.Fatal("restored stale content during checkpoint", page)
	}
	if got, ok := r.cached(ctx, "one"); !ok || got.Items[0].Text != "new" {
		t.Fatal("stale content poisoned the memory cache", got)
	}
}

func TestRestoredSessionOnlyShowsNewContent(t *testing.T) {
	r := openRepo(t, t.TempDir())
	ctx := t.Context()
	ch := Chat{ID: "one"}
	o := Overview{Chats: []Chat{ch}, Connected: true}
	r.saveMessages(ctx, ch.ID, Timeline{Items: []Message{{Text: "old"}}})
	r.commit()
	r.removeAbsent(o, Overview{})
	r.removeAbsent(Overview{}, o)
	if _, ok := r.cached(ctx, ch.ID); ok {
		t.Fatal("a pending deletion exposed the old page")
	}
	r.saveMessages(ctx, ch.ID, Timeline{Items: []Message{{Text: "new"}}})
	if v, ok := r.cached(ctx, ch.ID); !ok || v.Items[0].Text != "new" {
		t.Fatal("restored session no longer cached")
	}
}

func TestDisconnectHasNoLiveControls(t *testing.T) {
	r := openRepo(t, t.TempDir())
	client := &script{views: []record{
		{"connected": true, "loading_older": true, "snapshot": record{"page": record{
			"session": "one", "next_before": 1,
			"queue": record{"items": []record{{"turn": "pending", "kind": "task", "preview": "waiting", "revision": 2}}},
		}}},
		{"connected": false},
	}}
	var views []Timeline
	if err := r.Follow(t.Context(), client, Chat{ID: "one"}, func(v Timeline) { views = append(views, v) }); err != nil {
		t.Fatal(err)
	}
	if len(views) != 2 || len(views[0].Items) != 1 || !views[0].Items[0].Queued || views[0].Items[0].QueueItem == nil {
		t.Fatal("lost original host controls", views)
	}
	off := views[1]
	if off.Connected || off.Loading || off.Older || off.Observer != nil || len(off.Items) != 1 || off.Items[0].Text != "waiting" || off.Items[0].Queued || off.Items[0].QueueItem != nil {
		t.Fatal("stale host controls remained while offline", off)
	}
}

func TestEarlierPrefixRequiresStableTurn(t *testing.T) {
	old := savedTimeline{Items: []Message{{Turn: "private"}, {Text: "standalone"}}}
	live := Timeline{Items: []Message{{Text: "current"}}, Older: true}
	if got := withEarlier(live, old); len(got.Items) != 1 {
		t.Fatal("merged unrelated pages without a turn", got)
	}
}

type blockedReader struct {
	script
	ready chan struct{}
}

func (s *blockedReader) Watch(ctx context.Context, args record, receive func(record)) error {
	close(s.ready)
	<-ctx.Done()
	return ctx.Err()
}

func TestRemovalStopsOnlyOpenReaders(t *testing.T) {
	r := openRepo(t, t.TempDir())
	r.saveMessages(t.Context(), "one", Timeline{Items: []Message{{Text: "old"}}})
	watch := &blockedReader{ready: make(chan struct{})}
	done := make(chan error, 1)
	go func() { done <- r.Follow(t.Context(), watch, Chat{ID: "one"}, func(Timeline) {}) }()
	<-watch.ready
	r.remove("one")
	eventually(t, func() bool { return len(done) == 1 })
	if err := <-done; !errors.Is(err, ErrAccessEnded) {
		t.Fatal(err)
	}
	r.mu.Lock()
	n := len(r.readers)
	r.mu.Unlock()
	if n != 0 {
		t.Fatal("retained an inactive reader")
	}
	r.saveMessages(t.Context(), "one", Timeline{Items: []Message{{Text: "new"}}})
	if v, ok := r.cached(t.Context(), "one"); !ok || v.Items[0].Text != "new" {
		t.Fatal("newly authorized session remained blocked")
	}
}

func TestEarlierDoesNotRestoreRetractedOrReorderedInputs(t *testing.T) {
	r := openRepo(t, t.TempDir())
	page := func(older bool) record {
		p := record{"session": "one", "runs": []record{{"turn": "b", "status": "done"}}}
		if older {
			p["next_before"] = 1
		}
		return record{"connected": true, "snapshot": record{"page": p}, "timeline": []any{"b"}, "segments": record{"b": []record{{"inputs": []record{{"message": record{"text": "kept"}}}}}}}
	}
	r.saveMessages(t.Context(), "one", Timeline{Items: []Message{{Turn: "a", Text: "retracted"}, {Turn: "b", Text: "kept"}}})
	client := &script{views: []record{page(false), {"connected": false}, page(true)}}
	var last Timeline
	if err := r.Follow(t.Context(), client, Chat{ID: "one"}, func(v Timeline) { last = v }); err != nil {
		t.Fatal(err)
	}
	if len(last.Items) != 1 || last.Items[0].Text != "kept" {
		t.Fatal("old history was resurrected", last.Items)
	}
	old := savedTimeline{Items: []Message{{Turn: "a", Text: "first"}, {Turn: "b", Text: "second"}}}
	live := Timeline{Older: true, Items: []Message{{Turn: "b", Text: "second"}, {Turn: "a", Text: "first"}}}
	if got := withEarlier(live, old); len(got.Items) != 2 || got.Items[0].Turn != "b" {
		t.Fatal("reordered inputs were duplicated", got.Items)
	}
}

func TestCloseCancelsDirectoryAndConversation(t *testing.T) {
	r := openRepo(t, t.TempDir())
	host, chat := &blockedReader{ready: make(chan struct{})}, &blockedReader{ready: make(chan struct{})}
	done := make(chan error, 2)
	go func() { done <- r.Watch(t.Context(), host, func(Overview) {}) }()
	go func() { done <- r.Follow(t.Context(), chat, Chat{ID: "one"}, func(Timeline) {}) }()
	<-host.ready
	<-chat.ready
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return len(done) == 2 })
	for range 2 {
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
}

func TestShortLiveHistoryAdvancesAcrossPartialTurns(t *testing.T) {
	var p historyPrimer
	live := Timeline{Items: []Message{{Turn: "latest", User: true}, {Turn: "latest"}}, Older: true, Connected: true}
	old := savedTimeline{Items: []Message{{Turn: "disjoint"}}}
	page := record{"next_before": "latest"}
	missing := []any{"latest"}
	if len(withEarlier(live, old).Items) != 2 || !p.advance(live, page, missing) || p.advance(live, page, missing) {
		t.Fatal("must request one continuation without splicing stale turns")
	}
	page["entries"] = []any{record{"turn": "latest", "sequence": 12}}
	if !p.advance(live, page, missing) || !p.advance(live, page, nil) {
		t.Fatal("partial turn made no progress")
	}
	page["next_before"] = "older"
	live.Loading = true
	if p.advance(live, page, nil) {
		t.Fatal("overlapping reads")
	}
	live.Loading = false
	if !p.advance(live, page, nil) {
		t.Fatal("cursor did not advance")
	}
	page["next_before"] = "earlier"
	if p.advance(live, page, nil) {
		t.Fatal("unbounded auto paging")
	}
	for _, v := range []Timeline{{Connected: true, Older: true, Failed: true}, {Connected: true}, {Connected: true, Older: true, Items: make([]Message, 8)}, {Older: true}} {
		var primer historyPrimer
		if primer.advance(v, page, nil) {
			t.Fatalf("unexpected history request: %+v", v)
		}
	}
}

func TestThinkingDraftOnlyReportsItsTurn(t *testing.T) {
	view := func(kind string) record {
		return record{"connected": true, "snapshot": record{
			"page":   record{"session": "s", "runs": []record{{"kind": "task", "turn": "t", "sequence": 1, "status": "running"}}},
			"drafts": []record{{"turn": "t", "author": "assistant", "parts": []record{{"kind": "thinking", "data": "private"}, {"kind": kind, "data": "private"}}}},
		}}
	}
	client := &script{views: []record{view("thinking"), view("text"), {"connected": false}}}
	var got []string
	err := Follow(t.Context(), client, Chat{ID: "s"}, func(v Timeline) {
		got = append(got, v.ThinkingTurn)
		for _, m := range v.Items {
			if m.Text == "private" {
				t.Fatal("raw reasoning reached transcript")
			}
		}
	})
	if err != nil || len(got) != 3 || got[0] != "t" || got[1] != "" || got[2] != "" {
		t.Fatalf("phase: %q %v", got, err)
	}
}
