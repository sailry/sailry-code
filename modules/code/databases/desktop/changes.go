package desktop

import (
	"context"
	"strconv"
	"strings"
	"sync"

	"github.com/sailry/sailry-harness/sdk/desktop/view"
)

// The window retains the SQL and connection drafts. Only the visible page
// observes Node changes; reentering refreshes its catalogs without executing SQL.
type visibility struct {
	mu      sync.Mutex
	changed chan struct{}
	ctx     context.Context
	cancel  context.CancelFunc
	entry   uint64
}

func newVisibility() visibility {
	return visibility{changed: make(chan struct{})}
}

func (v *visibility) set(parent context.Context, shown bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if shown == (v.ctx != nil) {
		return
	}
	if shown {
		v.ctx, v.cancel = context.WithCancel(parent)
		v.entry++
	} else {
		v.cancel()
		v.ctx, v.cancel = nil, nil
	}
	close(v.changed)
	v.changed = make(chan struct{})
}

func (v *visibility) current() (context.Context, string, <-chan struct{}) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.ctx, strconv.FormatUint(v.entry, 10), v.changed
}

type changeEvent struct {
	Cursor    string
	Entry     string
	Connected bool
}

func (v *visibility) nextChange(ctx context.Context, services view.Services, seen string) (changeEvent, error) {
	if services.Next == nil {
		return changeEvent{}, fault("change observation is unavailable")
	}
	priorEntry, cursor, _ := strings.Cut(seen, "/")
	for ctx.Err() == nil {
		active, entry, changed := v.current()
		if active == nil {
			select {
			case <-ctx.Done():
			case <-changed:
			}
			continue
		}
		if entry != priorEntry {
			cursor = ""
		}
		read, cancel := context.WithCancel(ctx)
		stop := context.AfterFunc(active, cancel)
		value, err := services.Next(read, cursor)
		stop()
		cancel()
		if active.Err() != nil {
			continue
		}
		if err != nil {
			return changeEvent{}, err
		}
		return changeEvent{
			Cursor:    entry + "/" + value.Cursor,
			Entry:     entry,
			Connected: value.Connected,
		}, nil
	}
	return changeEvent{}, ctx.Err()
}
