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

type batch struct {
	stamps map[string]preview
	rows   map[string]wire.Object
}

// A single background read enriches at most one screen of recent chats.
// Slow previews must not suspend the main observation or write over newer
// turns that arrived while the read was in flight.
func readPreviews(ctx context.Context, client wire.Client, ids []string, stamps map[string]preview) batch {
	read, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	result, err := client.Command(read, command("read_activity", wire.Object{"sessions": ids}))
	b := batch{stamps: stamps}
	if err != nil {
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
	ctx, cancel := r.subscribe(parent, "")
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
	attempted := map[string]preview{}
	var watchErr error
	for frames != nil || pending != nil {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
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
				clear(attempted)
			}
			if snap != nil || live && !last.Connected {
				// A disconnected observer can echo a seeded or stale snapshot.
				// It cannot supersede an already published local directory.
				if live || saved.Snapshot == nil {
					saved.Snapshot, saved.Lanes = reported.Snapshot, reported.Lanes
					next := saved.project()
					if live {
						r.removeAbsent(last, next)
						attempted = retainedPreviews(next, attempted)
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
			if len(b.rows) > 0 {
				previews := maps.Clone(saved.Previews)
				var chats []Chat
				for i, ch := range last.Chats[:min(24, len(last.Chats))] {
					p, asked := b.stamps[ch.ID]
					row := b.rows[ch.ID]
					if !asked || !p.matches(ch) || row == nil || row["turn"] != nil && row["turn"] != ch.turn {
						continue
					}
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
				saved.Previews = previews
				r.saveDirectory(saved)
				if chats != nil {
					last.Chats = chats
					update(last)
				}
			}
		}
		if pending != nil || !last.Connected || ctx.Err() != nil {
			continue
		}
		stamps := map[string]preview{}
		ids := []string{}
		for _, ch := range last.Chats[:min(24, len(last.Chats))] {
			if ch.turn == "" || saved.Previews[ch.ID].matches(ch) || attempted[ch.ID].matches(ch) {
				continue
			}
			stamps[ch.ID] = stamp(ch)
			attempted[ch.ID] = stamps[ch.ID]
			ids = append(ids, ch.ID)
		}
		if len(ids) > 0 {
			out := make(chan batch, 1)
			pending = out
			workers.Go(func() { out <- readPreviews(ctx, client, ids, stamps) })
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
