package assistant

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// TaskEventSink receives deduplicated canonical task feedback events.
type TaskEventSink interface {
	EmitTaskFeedback(ctx context.Context, event protocol.TaskFeedbackEvent) error
}

func sanitizeFeedbackTitle(title, fallback string) string {
	clean := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, title)
	clean = strings.Join(strings.Fields(clean), " ")
	if clean == "" {
		clean = strings.Join(strings.Fields(fallback), " ")
	}
	if clean == "" {
		clean = "Task update"
	}
	return TruncateUTF8Bytes(clean, 512)
}

func TruncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := 0
	for i := range s {
		if i > maxBytes {
			break
		}
		cut = i
	}
	return strings.TrimSpace(s[:cut])
}

// BuildFeedbackEvent constructs a canonical, deduplicable TaskFeedbackEvent
// from an item snapshot. Key binds the event to (item, kind, revision, work_revision)
// so retries and reconnects never emit duplicate alerts.
func BuildFeedbackEvent(item Item, kind protocol.TaskFeedbackKind, summary, detail string, at int64) protocol.TaskFeedbackEvent {
	cleanSummary := TruncateUTF8Bytes(strings.TrimSpace(summary), 512)
	cleanDetail := TruncateUTF8Bytes(strings.TrimSpace(detail), 8192)
	return protocol.TaskFeedbackEvent{
		Key:           fmt.Sprintf("task:%d:%s:r%d:w%d", item.ID, kind, item.Revision, item.WorkRevision),
		Kind:          kind,
		Node:          item.Node,
		Project:       item.Project,
		Item:          item.ID,
		Revision:      item.Revision,
		WorkID:        item.WorkID,
		WorkRevision:  item.WorkRevision,
		Session:       item.Assignment,
		SourceSession: item.Session,
		SourceTurn:    item.SourceTurn,
		SourceGroup:   item.SourceGroup,
		ParentTask:    item.ParentTask,
		Owner:         item.Owner,
		Executor:      item.WorkExecutor,
		Title:         sanitizeFeedbackTitle(item.Title, cleanSummary),
		Summary:       cleanSummary,
		Detail:        cleanDetail,
		At:            at,
		ExternalRefs:  item.ExternalRefs.Slice(),
	}
}

const maxDedupKeys = 1024

type sinkEntry struct {
	sink     TaskEventSink
	seen     map[string]struct{}
	inFlight map[string]bool
	ring     [maxDedupKeys]string
	head     int
	count    int
}

func (e *sinkEntry) markSeen(key string) {
	if _, dup := e.seen[key]; dup {
		return
	}
	if e.count == maxDedupKeys {
		oldest := e.ring[e.head]
		delete(e.seen, oldest)
		e.ring[e.head] = key
		e.head = (e.head + 1) % maxDedupKeys
	} else {
		idx := (e.head + e.count) % maxDedupKeys
		e.ring[idx] = key
		e.count++
	}
	e.seen[key] = struct{}{}
}

// FeedbackDispatcher deduplicates canonical TaskFeedbackEvents per sink by
// event.Key (only recording a key for a sink after that sink accepts it) and
// fans them out to registered TaskEventSinks (local notifications and reserved
// external channel/issue adapters such as Feishu or GitHub Issues).
type FeedbackDispatcher struct {
	mu    sync.Mutex
	sinks []*sinkEntry
}

func NewFeedbackDispatcher(sinks ...TaskEventSink) *FeedbackDispatcher {
	d := &FeedbackDispatcher{}
	for _, s := range sinks {
		d.Register(s)
	}
	return d
}

// Register adds a sink or ChannelAdapter dynamically without changing core
// board logic.
func (d *FeedbackDispatcher) Register(sink TaskEventSink) {
	if sink == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sinks = append(d.sinks, &sinkEntry{
		sink:     sink,
		seen:     make(map[string]struct{}),
		inFlight: make(map[string]bool),
	})
}

// Emit validates event, suppresses exact duplicate or concurrent in-flight keys
// per sink, and delivers to every registered sink that has not yet acknowledged
// event.Key. Failed sink deliveries are NOT marked seen so retries can recover.
func (d *FeedbackDispatcher) Emit(ctx context.Context, event protocol.TaskFeedbackEvent) error {
	if err := event.Validate(); err != nil {
		return err
	}
	d.mu.Lock()
	pending := make([]*sinkEntry, 0, len(d.sinks))
	for _, entry := range d.sinks {
		if _, dup := entry.seen[event.Key]; dup || entry.inFlight[event.Key] {
			continue
		}
		entry.inFlight[event.Key] = true
		pending = append(pending, entry)
	}
	d.mu.Unlock()

	var joined error
	for _, entry := range pending {
		err := entry.sink.EmitTaskFeedback(ctx, event)
		d.mu.Lock()
		delete(entry.inFlight, event.Key)
		if err == nil {
			entry.markSeen(event.Key)
		}
		d.mu.Unlock()
		if err != nil {
			joined = errors.Join(joined, err)
		}
	}
	return joined
}
