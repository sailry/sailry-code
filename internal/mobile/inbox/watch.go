package inbox

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/wire"
	sdk "github.com/sailry/sailry-harness/sdk/mobile"
)

var ErrAccessEnded = errors.New("access to the computer ended")

func accessEnded(code string) bool {
	switch code {
	case "permission_denied", "expired", "wrong_target", "not_found":
		return true
	}
	return false
}

func denied(err error) bool {
	var fault *sdk.Fault
	return errors.As(err, &fault) && accessEnded(string(fault.Code))
}

type preview struct {
	Turn, Status, Text string
	Updated            int64
}

func stamp(ch Chat) preview {
	return preview{Turn: ch.turn, Status: ch.status, Updated: ch.Updated.UnixMilli()}
}

func (p preview) matches(ch Chat) bool {
	return p.Turn == ch.turn && p.Status == ch.status && p.Updated == ch.Updated.UnixMilli()
}

// One initial read and two delayed retries per stamp. The loop arms only
// the earliest deadline, so a quiet directory needs neither frames nor polling.
type retryState struct {
	failures int
	after    time.Time
}

const maxFailures = 3

func (s *retryState) failed() {
	s.failures++
	s.after = time.Now().Add(time.Second << (s.failures - 1))
}

type retryWake struct {
	next time.Time
}

func (s retryState) ready(w *retryWake) bool {
	if s.failures >= maxFailures {
		return false
	}
	if !time.Now().Before(s.after) {
		return true
	}
	if w.next.IsZero() || s.after.Before(w.next) {
		w.next = s.after
	}
	return false
}

func (s *recentSync) refreshTargets(r *Repository, observer *reader, o Overview, reset bool) map[string]*refreshTarget {
	next := make(map[string]*refreshTarget)
	for _, ch := range o.Chats[:min(24, len(o.Chats))] {
		if ch.turn == "" {
			continue
		}
		key := pageStamp{stamp(ch), ch.Waiting, ch.Pending}
		prev := observer.targets[ch.ID]
		if !reset && prev != nil && prev.pageStamp == key {
			next[ch.ID] = prev
		} else {
			t := &refreshTarget{pageStamp: key, activity: new(retryState)}
			if !reset && prev != nil && prev.preview == key.preview {
				// Waiting state changes the page, not the preview stamp.
				t.activity = prev.activity
			}
			next[ch.ID] = t
		}
	}
	r.mu.Lock()
	// Invalidate the old page before exposing the new stamp to saveMessages.
	// The UI callback that follows may block while a late read completes.
	if s.active != nil && next[s.active.session] != s.target {
		s.active.stop(context.Canceled)
	}
	observer.targets = next
	r.mu.Unlock()
	return next
}

func refreshDenied(err error) bool {
	var fault *wire.CommandError
	return denied(err) || errors.Is(err, ErrAccessEnded) || errors.As(err, &fault) && accessEnded(string(fault.Fault.Code))
}

type batch struct {
	asked  map[string]*refreshTarget
	rows   map[string]wire.Object
	denied bool
}

// A single background read enriches at most one screen of recent chats.
// Slow previews must not suspend the main observation or write over newer
// turns that arrived while the read was in flight.
func readPreviews(ctx context.Context, client wire.Client, ids []string, asked map[string]*refreshTarget) batch {
	read, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	b := batch{asked: asked}
	if read.Err() != nil {
		return b
	}
	result, err := client.Command(read, command("read_activity", wire.Object{"sessions": ids}))
	if err != nil || read.Err() != nil {
		b.denied = refreshDenied(err)
		return b
	}
	b.rows = make(map[string]wire.Object)
	for _, row := range wire.Objects(result, "data") {
		b.rows[wire.String(row, "session")] = row
	}
	return b
}

func Watch(ctx context.Context, client wire.Client, update func(Overview)) error {
	return NewRepository(nil).Watch(ctx, client, update)
}

// Watch merges observations and previews in arrival order on one owner.
// The same immutable materialized view feeds both the UI and the disk cache.
func (r *Repository) Watch(parent context.Context, client wire.Client, update func(Overview)) error {
	observer := &reader{released: make(chan struct{}, 1)}
	ctx, cancel := r.register(parent, observer)
	var workers sync.WaitGroup
	defer func() { cancel(); workers.Wait() }()
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	frames := make(chan wire.Object, 1)
	done := make(chan error, 1)
	workers.Go(func() {
		done <- client.Watch(ctx, wire.Object{}, func(view wire.Object) {
			select {
			case frames <- view:
			case <-ctx.Done():
			}
		})
		close(frames)
	})
	r.mu.Lock()
	saved := r.directory
	r.mu.Unlock()
	if saved.Previews == nil {
		saved.Previews = map[string]preview{}
	}
	last := saved.project()
	var reported savedOverview
	var pending <-chan batch
	var targets map[string]*refreshTarget
	var stopRetry context.CancelFunc
	var retry <-chan time.Time
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	var watchErr error
	source, _ := client.(recentSource)
	recent := recentSync{source: source}
	for frames != nil || pending != nil {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-retry:
		case <-observer.released:
		case <-recent.done:
			recent.finish()
		case view, ok := <-frames:
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			if !ok {
				frames = nil
				watchErr = <-done
				if denied(watchErr) {
					r.revoke()
					return ErrAccessEnded
				}
				if watchErr != nil {
					return watchErr
				}
				continue
			}
			if accessEnded(wire.String(object(view, "error"), "code")) {
				r.revoke()
				return ErrAccessEnded
			}
			// A transport can connect before the first directory arrives.
			// Only the observer's own last full snapshot can be reused by
			// snapshot_unchanged. Never treat a disk seed as authorization.
			snap := object(view, "snapshot")
			unchanged := view["snapshot_unchanged"] == true
			switch snap["sessions"].(type) {
			case []any, []wire.Object:
				reported.Snapshot, reported.Lanes = snap, object(view, "session_lanes")
			default:
				if _, supplied := view["snapshot"]; supplied && !unchanged {
					reported = savedOverview{}
				}
				snap = nil
			}
			live := view["connected"] == true && (snap != nil || unchanged && reported.Snapshot != nil)
			if !live {
				if stopRetry != nil {
					stopRetry()
				}
				if recent.active != nil {
					recent.active.stop(context.Canceled)
				}
			}
			if snap != nil || live && !last.Connected {
				// A disconnected observer can echo a seeded or stale snapshot.
				// It cannot supersede an already published local directory.
				if live || saved.Snapshot == nil {
					saved.Snapshot, saved.Lanes = reported.Snapshot, reported.Lanes
					next := saved.project()
					if live {
						r.removeAbsent(last, next)
						targets = recent.refreshTargets(r, observer, next, !last.Connected)
						saved.Previews = retainedPreviews(next, saved.Previews)
						r.saveDirectory(saved)
					}
					last = next
				}
				last.Connected = live
				update(last)
			} else if live != last.Connected {
				last.Connected = live
				update(last)
			} else {
				continue
			}
		case b := <-pending:
			pending = nil
			if stopRetry != nil {
				stopRetry = nil
				if !last.Connected {
					continue
				}
			}
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			var previews map[string]preview
			var chats []Chat
			for i, ch := range last.Chats[:min(24, len(last.Chats))] {
				t, asked := targets[ch.ID], b.asked[ch.ID]
				if t == nil || asked == nil || t.activity != asked.activity || t.removed.Load() {
					continue
				}
				row := b.rows[ch.ID]
				if b.denied || accessEnded(wire.String(object(row, "error"), "code")) {
					t.activity.failures = maxFailures
					continue
				}
				if row == nil || row["error"] != nil || row["turn"] != nil && row["turn"] != ch.turn {
					t.activity.failed()
					continue
				}
				if previews == nil {
					previews = maps.Clone(saved.Previews)
				}
				p := t.preview
				p.Text = wire.String(row, "text")
				if p.Text == "" {
					p.Text = ch.Preview
				}
				previews[ch.ID] = p
				if p.Text != ch.Preview {
					if chats == nil {
						chats = slices.Clone(last.Chats)
					}
					chats[i].Preview = p.Text
				}
			}
			if previews != nil {
				saved.Previews = previews
				r.saveDirectory(saved)
				if chats != nil {
					last.Chats = chats
					update(last)
				}
			}
		}
		timer.Stop()
		retry = nil
		if frames == nil || ctx.Err() != nil {
			continue
		}
		var wake retryWake
		recent.schedule(ctx, &workers, r, last, targets, &wake)
		if pending == nil && last.Connected {
			asked := map[string]*refreshTarget{}
			var ids []string
			var retrying bool
			for _, ch := range last.Chats[:min(24, len(last.Chats))] {
				t := targets[ch.ID]
				if t == nil || t.removed.Load() || saved.Previews[ch.ID].matches(ch) || !t.activity.ready(&wake) {
					continue
				}
				asked[ch.ID] = t
				ids = append(ids, ch.ID)
				retrying = retrying || t.activity.failures > 0
			}
			if len(ids) > 0 {
				out := make(chan batch, 1)
				pending = out
				read, stop := context.WithCancel(ctx)
				if retrying {
					// An initial batch may finish enriching the last offline
					// directory. Never carry a retry across a disconnect.
					stopRetry = stop
				}
				workers.Go(func() {
					defer stop()
					out <- readPreviews(read, client, ids, asked)
				})
			}
		}
		if !wake.next.IsZero() {
			timer.Reset(time.Until(wake.next))
			retry = timer.C
		}
	}
	return watchErr
}

func retainedPreviews(o Overview, previous map[string]preview) map[string]preview {
	next := map[string]preview{}
	for _, ch := range o.Chats[:min(24, len(o.Chats))] {
		if p, ok := previous[ch.ID]; ok && p.matches(ch) {
			next[ch.ID] = p
		}
	}
	return next
}

func (r *Repository) removeAbsent(old, next Overview) {
	if len(old.Chats)+len(old.Archived) == 0 {
		return
	}
	keep := make(map[string]bool, len(next.Chats)+len(next.Archived))
	for _, group := range [][]Chat{next.Chats, next.Archived} {
		for _, ch := range group {
			keep[ch.ID] = true
		}
	}
	for _, group := range [][]Chat{old.Chats, old.Archived} {
		for _, ch := range group {
			if !keep[ch.ID] {
				r.remove(ch.ID)
			}
		}
	}
}
