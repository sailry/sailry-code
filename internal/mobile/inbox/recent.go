package inbox

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/wire"
)

// The node observation carries activity, not full messages. Use one transient
// reader on the same connection, never a permanent watch per directory row.
type recentSource interface {
	RecentView(context.Context, string) (wire.Object, error)
}

type pageStamp struct {
	preview
	waiting string
	pending bool
}

// A target lives for one directory stamp. Only the two flags are shared
// with foreground readers; the directory loop owns both retry budgets.
type refreshTarget struct {
	pageStamp
	saved, removed atomic.Bool
	page           retryState
	activity       *retryState
}

type recentSync struct {
	source recentSource
	active *reader
	target *refreshTarget
	done   <-chan struct{}
}

func (s *recentSync) finish() {
	if !s.target.saved.Load() && !s.target.removed.Load() {
		s.target.page.failed()
	}
	s.active, s.target, s.done = nil, nil, nil
}

func (s *recentSync) schedule(ctx context.Context, workers *sync.WaitGroup, r *Repository, o Overview, targets map[string]*refreshTarget, wake *retryWake) {
	if s.source == nil {
		return
	}
	chats := o.Chats[:min(memoryPages, len(o.Chats))]
	if s.active != nil {
		for _, ch := range chats {
			if o.Connected && !ch.ReadOnly && targets[ch.ID] == s.target {
				return
			}
		}
		s.active.stop(context.Canceled)
		return
	}
	if !o.Connected || ctx.Err() != nil {
		return
	}
	for _, ch := range chats {
		t := targets[ch.ID]
		if t == nil || ch.ReadOnly || t.saved.Load() || t.removed.Load() || !t.page.ready(wake) {
			continue
		}
		read, cancel := context.WithCancelCause(ctx)
		f := &reader{session: ch.ID, stop: cancel, warming: true}
		if !r.reserveRecent(f, t) {
			// Foreground release wakes the owner without polling or spending
			// attempts while the conversation is open.
			cancel(nil)
			continue
		}
		done := make(chan struct{})
		s.active, s.target, s.done = f, t, done
		workers.Go(func() {
			defer close(done)
			defer cancel(nil)
			defer func() { r.mu.Lock(); delete(r.readers, f); r.mu.Unlock() }()
			r.warmPage(read, s.source, ch.ID)
		})
		return
	}
}

func (r *Repository) reserveRecent(f *reader, t *refreshTarget) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.revoked || t.saved.Load() || t.removed.Load() {
		return false
	}
	for other := range r.readers {
		if other.session == f.session {
			return false
		}
	}
	r.readers[f] = struct{}{}
	return true
}

func (r *Repository) warmPage(parent context.Context, src recentSource, id string) {
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()
	if ctx.Err() != nil {
		return
	}
	view, err := src.RecentView(ctx, id)
	if refreshDenied(err) || view["removed"] == true || accessEnded(wire.String(object(view, "error"), "code")) {
		r.removeIfActive(ctx, id)
		return
	}
	if err != nil || ctx.Err() != nil || view["connected"] != true || view["error"] != nil {
		return
	}
	snap := object(view, "snapshot")
	page := object(snap, "page")
	if page["session"] != id || view["timeline"] == nil {
		return
	}
	// Keep live controls, drafts and tool payloads out of the offline cache.
	missing, _ := snap["missing"].([]any)
	t := Timeline{Items: transcriptMessages(view), Started: map[string]int64{}, Older: page["next_before"] != nil || len(missing) != 0}
	for _, run := range wire.Objects(page, "runs") {
		if ms := number(run, "started_ms"); ms > 0 {
			t.Started[wire.String(run, "turn")] = ms
		}
	}
	old, _ := r.cached(ctx, id)
	t = withEarlier(t, old)
	t.Items = bridgeClaimedInputs(t.Items, old.Items, view)
	if saved := r.saveMessages(ctx, id, t); saved.Session == id {
		// A warm read can be the only page that contains the submitted input.
		r.observeSubmissions(id, t.Items, true)
	}
}
