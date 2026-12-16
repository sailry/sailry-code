package inbox

import (
	"context"
	"errors"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/mobile"
)

type Message = mobile.Message
type Step = mobile.Step
type Activity = mobile.Activity
type Attachment = mobile.Attachment
type TurnResult = mobile.TurnResult
type Retry = mobile.Retry
type Publication = mobile.Delivery

// Timeline is a complete view. Older pages arrive through the same observer,
// keeping stream updates, queue order and guidance at their canonical positions.
type Timeline struct {
	ThinkingTurn                      string
	LastTask                          TaskMode
	Items                             []Message
	Question                          QuestionPreview
	Started                           map[string]int64
	Older, Loading, Failed, Connected bool
	Observer                          *wire.Observation
}

func Conversation(ctx context.Context, client wire.Client, chat Chat, update func([]Message)) error {
	return Follow(ctx, client, chat, func(v Timeline) { update(v.Items) })
}

func Follow(ctx context.Context, client wire.Client, chat Chat, update func(Timeline)) error {
	return NewRepository(nil).Follow(ctx, client, chat, update)
}

// Follow publishes an offline snapshot first. A live page becomes the source
// of truth for the entire overlapping suffix, including retracted content.
func (r *Repository) Follow(ctx context.Context, client wire.Client, chat Chat, update func(Timeline)) error {
	if chat.ID == "" {
		return errors.New("missing session")
	}
	watch, release := r.subscribe(ctx, chat.ID)
	defer release()
	offline, found := r.cached(watch, chat.ID)
	if watch.Err() != nil {
		return context.Cause(watch)
	}
	last := Timeline{Items: offline.Items, Started: offline.Started}
	if found {
		update(last)
	}
	var obs *wire.Observation
	var primer historyPrimer
	args := wire.Object{"session": chat.ID, "recent": true}
	handle := func(view wire.Object) {
		if watch.Err() != nil {
			return
		}
		if view["removed"] == true || accessEnded(wire.String(object(view, "error"), "code")) {
			r.remove(chat.ID)
			return
		}
		live := view["connected"] == true
		if !live {
			primer = historyPrimer{}
		}
		if !live && found {
			if last.Connected {
				last = Timeline{Items: offline.Items, Started: offline.Started}
				update(last)
			}
			return
		}
		snapshot := object(view, "snapshot")
		page := object(snapshot, "page")
		if page["session"] != chat.ID {
			return
		}
		missing, _ := snapshot["missing"].([]any)
		started := make(map[string]int64)
		var latest TaskMode
		for _, run := range wire.Objects(page, "runs") {
			if task := taskMode(run); task.Turn != "" && (latest.Turn == "" || task.Sequence > latest.Sequence) {
				latest = task
			}
			if ms := number(run, "started_ms"); ms > 0 {
				started[wire.String(run, "turn")] = ms
			}
		}
		// Merge against the last accepted page, never the original seed.
		// Reconnecting with a shorter page must not restore deleted text.
		last = withEarlier(Timeline{
			ThinkingTurn: thinkingTurn(snapshot), LastTask: latest, Items: mobile.ConciseMessages(view), Started: started,
			Question: pendingQuestion(view, page, chat.ID),
			Older:    page["next_before"] != nil || len(missing) > 0,
			Loading:  view["loading_older"] == true, Failed: view["older_error"] != nil,
			Observer: obs, Connected: live,
		}, offline)
		if live {
			if obs != nil && primer.advance(last, page, missing) {
				// The control queues work on the same watch. Never issue a
				// parallel read against a separately changing history.
				if err := obs.LoadOlder(watch); err != nil {
					last.Failed = true
				} else {
					last.Loading = true
				}
			}
			offline = r.saveMessages(watch, chat.ID, last)
		} else {
			offline = offlinePage(chat.ID, last)
			last = Timeline{Items: offline.Items, Started: offline.Started}
		}
		found = true
		if watch.Err() == nil {
			update(last)
		}
	}
	var err error
	if provider, ok := client.(interface {
		Observe(context.Context, wire.Object) (*wire.Observation, error)
	}); ok {
		obs, err = provider.Observe(watch, args)
		if err != nil {
			if watch.Err() != nil {
				return context.Cause(watch)
			}
			if denied(err) {
				r.remove(chat.ID)
				return ErrAccessEnded
			}
			return err
		}
		defer obs.Close()
		for watch.Err() == nil {
			var view wire.Object
			view, err = obs.Next(watch)
			if err != nil {
				break
			}
			if watch.Err() == nil {
				handle(view)
			}
		}
	} else {
		err = client.Watch(watch, args, handle)
	}
	if watch.Err() != nil {
		return context.Cause(watch)
	}
	if denied(err) {
		r.remove(chat.ID)
		return ErrAccessEnded
	}
	if err == nil {
		err = ctx.Err()
	} else if last.Connected {
		// A failed observer need not emit a final disconnect frame.
		update(Timeline{Items: offline.Items, Started: offline.Started})
	}
	return err
}

// Only project the phase of the current draft. The reasoning itself
// never enters the message list, notifications or disk cache.
func thinkingTurn(snapshot wire.Object) string {
	var turn string
	for _, draft := range wire.Objects(snapshot, "drafts") {
		if draft["author"] == "user" {
			continue
		}
		parts := wire.Objects(draft, "parts")
		if len(parts) == 0 {
			continue
		}
		turn = ""
		if parts[len(parts)-1]["kind"] == "thinking" {
			turn = wire.String(draft, "turn")
		}
	}
	return turn
}

// A fitted snapshot can contain only one exchange, or just tool
// records. A short list may not even scroll. Fill its first screen from
// authenticated continuations, never by joining disjoint cached turns.
type historyPrimer struct {
	requests        int
	before, missing string
	entries         int
	done            bool
}

func (p *historyPrimer) advance(t Timeline, page wire.Object, missing []any) bool {
	if p.done || !t.Connected || t.Loading {
		return false
	}
	if !t.Older || t.Failed || len(t.Items) >= 8 || p.requests >= 4 {
		p.done = true
		return false
	}
	before := wire.String(page, "next_before")
	gaps := wire.Encode(missing)
	entries, _ := page["entries"].([]any)
	// Partial turns may advance without changing the page cursor.
	if p.requests > 0 && before == p.before && gaps == p.missing && len(entries) <= p.entries {
		return false
	}
	p.before, p.missing, p.entries = before, gaps, len(entries)
	p.requests++
	return true
}

// MarkRead acknowledges a specific attention revision. A new event that
// arrives while the command is in flight must keep its unread state.
func MarkRead(ctx context.Context, client wire.Client, chat Chat) error {
	if !chat.Unread || chat.attention < 1 || chat.ID == "" {
		return nil
	}
	read, release := context.WithTimeout(ctx, 2*time.Second)
	defer release()
	_, err := client.Command(read, command("set_session_read", wire.Object{"session": chat.ID, "expected_revision": chat.attention, "read": true}))
	return err
}

func (ch Chat) ReadRevision() int64 { return ch.attention }
