package inbox

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/local"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

// Repository is scoped to one trusted route. A published page is immutable:
// the UI, the next subscriber and the checkpoint writer may share it.
type Repository struct {
	db              *local.Store
	media           *wire.Connection
	mu              sync.Mutex
	writing         sync.Mutex
	directory       savedOverview
	recent          []savedTimeline
	dirty, flushing map[string]any
	checkpoint      uint64
	readers         map[*reader]struct{}
	outbox          *Outbox
	closed, revoked bool
	wake, flush     chan struct{}
	stop, done      chan struct{}
}

// A removal ends existing subscriptions, not a future authorized session
// with the same ID. Only open pages need a registration.
type reader struct {
	session string
	stop    context.CancelCauseFunc
	warming bool
	// Directory readers track only the visible refresh window. Foreground
	// releases wake their owner without polling or queueing an event per chat.
	targets  map[string]*refreshTarget
	released chan struct{}
}

func (r *Repository) BindMedia(conn *wire.Connection) {
	r.media = conn
	if r.db != nil {
		conn.UseMediaCache(r.db)
	} else {
		conn.UseMediaCache(nil)
	}
}

func (r *Repository) subscribe(parent context.Context, session string) (context.Context, func()) {
	return r.register(parent, &reader{session: session})
}

func (r *Repository) register(parent context.Context, f *reader) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(parent)
	f.stop = cancel
	r.mu.Lock()
	switch {
	case r.closed:
		cancel(context.Canceled)
	case r.revoked:
		cancel(ErrAccessEnded)
	default:
		for other := range r.readers {
			if other.warming && other.session == f.session {
				other.stop(context.Canceled)
			}
		}
		r.readers[f] = struct{}{}
	}
	r.mu.Unlock()
	return ctx, func() {
		cancel(nil)
		r.mu.Lock()
		delete(r.readers, f)
		for observer := range r.readers {
			if observer.targets[f.session] != nil {
				select {
				case observer.released <- struct{}{}:
				default:
				}
			}
		}
		r.mu.Unlock()
	}
}

type savedOverview struct {
	Snapshot, Lanes wire.Object
	Previews        map[string]preview
}

type savedTimeline struct {
	TerminalCards bool
	Session       string
	Items         []Message
	Started       map[string]int64
}

const (
	pageLimit       = 512
	pageBytes       = 2 << 20
	memoryPages     = 6
	checkpointDelay = 1500 * time.Millisecond
)

func NewRepository(db *local.Store) *Repository {
	r := &Repository{db: db, dirty: make(map[string]any), readers: make(map[*reader]struct{})}
	if db != nil {
		r.wake, r.flush = make(chan struct{}, 1), make(chan struct{}, 1)
		r.stop, r.done = make(chan struct{}), make(chan struct{})
		go r.writer()
	}
	return r
}

// Restore runs on the profile goroutine before the first observation or
// background directory refresh. A cached view never carries live authority.
func (r *Repository) Restore(ctx context.Context, client wire.Client) Overview {
	var saved savedOverview
	if found, err := r.db.Read(ctx, local.Overview, &saved); err != nil || !found || saved.Snapshot == nil {
		return Overview{}
	}
	if seeder, ok := client.(interface {
		SeedSnapshot(context.Context, wire.Object) error
	}); ok {
		if err := seeder.SeedSnapshot(ctx, saved.Snapshot); err != nil {
			// A different host or an obsolete snapshot cannot seed this client.
			return Overview{}
		}
	}
	o := saved.project()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.revoked || ctx.Err() != nil {
		return Overview{}
	}
	r.directory = saved
	return o
}

func (s savedOverview) project() Overview {
	o := projectOverview(wire.Object{"snapshot": s.Snapshot, "session_lanes": s.Lanes})
	for i, ch := range o.Chats {
		if p, ok := s.Previews[ch.ID]; ok && p.matches(ch) {
			o.Chats[i].Preview = p.Text
		}
	}
	return o
}

func (r *Repository) saveDirectory(view savedOverview) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.revoked {
		return
	}
	r.directory = view
	r.stage(local.Overview, view)
}

func (r *Repository) stage(key string, value any) {
	if r.db == nil {
		return
	}
	r.dirty[key] = value
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func (r *Repository) writer() {
	defer close(r.done)
	for {
		select {
		case <-r.stop:
			r.commit()
			return
		case <-r.flush:
			r.commit()
			continue
		case <-r.wake:
		}
		// Throttle rather than debounce: even a continuous stream has a
		// bounded checkpoint interval. No ticker runs while the app is idle.
		timer := time.NewTimer(checkpointDelay)
		select {
		case <-r.stop:
			timer.Stop()
			r.commit()
			return
		case <-r.flush:
			timer.Stop()
		case <-timer.C:
		}
		r.commit()
	}
}

func (r *Repository) commit() {
	r.writing.Lock()
	defer r.writing.Unlock()
	r.mu.Lock()
	if r.revoked || len(r.dirty) == 0 {
		r.mu.Unlock()
		return
	}
	// A page can leave the small memory cache during a checkpoint. Keep
	// the whole batch (including deletions) readable until SQLite commits.
	batch := r.dirty
	r.flushing = batch
	r.dirty = make(map[string]any)
	r.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var retry map[string]any
	if err := r.db.Commit(ctx, batch); err != nil {
		// An oversized overview or a damaged record must not prevent a
		// different chat or a deletion from reaching disk.
		retry = make(map[string]any)
		for k, v := range batch {
			if len(batch) == 1 || r.db.Commit(ctx, map[string]any{k: v}) != nil {
				retry[k] = v
			}
		}
	}
	r.mu.Lock()
	r.flushing = nil
	r.checkpoint++
	if !r.revoked {
		// Retry on the next change or lifecycle flush, never in a busy
		// loop and never over a newer page staged during the write.
		for k, v := range retry {
			if _, newer := r.dirty[k]; !newer {
				if page, ok := v.(savedTimeline); ok && !slices.ContainsFunc(r.recent, func(p savedTimeline) bool { return p.Session == page.Session }) {
					// A prolonged disk outage must not pin every visited chat
					// in memory. Invalidate its stale row once storage returns.
					v = nil
				}
				r.dirty[k] = v
			}
		}
	}
	r.mu.Unlock()
}

// Flush asks the writer to checkpoint on suspension without blocking a frame.
func (r *Repository) Flush() {
	if r != nil && r.db != nil {
		select {
		case r.flush <- struct{}{}:
		default:
		}
	}
}

func (r *Repository) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	if r.media != nil {
		r.media.ForgetMedia("")
	}
	q := r.outbox
	for f := range r.readers {
		f.stop(context.Canceled)
	}
	r.mu.Unlock()
	q.Close()
	if r.db != nil {
		close(r.stop)
		<-r.done
	}
	r.mu.Lock()
	r.recent, r.directory, r.dirty = nil, savedOverview{}, nil
	r.mu.Unlock()
	r.writing.Lock()
	defer r.writing.Unlock()
	return r.db.Close()
}

func (r *Repository) revoke() {
	r.mu.Lock()
	r.revoked = true
	if r.media != nil {
		r.media.ForgetMedia("")
	}
	if r.outbox != nil {
		r.outbox.cancel()
	}
	for f := range r.readers {
		f.stop(ErrAccessEnded)
	}
	r.recent, r.directory, r.dirty, r.flushing = nil, savedOverview{}, nil, nil
	r.mu.Unlock()
	r.writing.Lock()
	defer r.writing.Unlock()
	_ = r.db.Clear(context.Background())
}

func (r *Repository) remove(id string) {
	r.removeIfActive(context.Background(), id)
}

func (r *Repository) removeIfActive(ctx context.Context, id string) {
	// Serialize with Close and Clear, but never hold the UI-facing lock
	// while removing cached files from the route directory.
	r.writing.Lock()
	defer r.writing.Unlock()
	r.mu.Lock()
	if r.closed || r.revoked || id == "" || ctx.Err() != nil {
		r.mu.Unlock()
		return
	}
	for f := range r.readers {
		if target := f.targets[id]; target != nil {
			target.removed.Store(true)
		}
		if f.session == id {
			f.stop(ErrAccessEnded)
		}
	}
	r.recent = slices.DeleteFunc(r.recent, func(p savedTimeline) bool { return p.Session == id })
	r.stage("chat/"+id, nil)
	r.mu.Unlock()
	if r.media != nil {
		r.media.ForgetMedia(id)
	}
}

// Recent returns an immutable, non-authoritative first frame. Never wait
// for a cache writer or perform disk I/O on the UI thread.
func (r *Repository) Recent(id string) (Timeline, bool) {
	if !r.mu.TryLock() {
		return Timeline{}, false
	}
	defer r.mu.Unlock()
	if !r.closed && !r.revoked {
		for _, p := range r.recent {
			if p.Session == id {
				return Timeline{Items: p.Items, Started: p.Started}, true
			}
		}
	}
	return Timeline{}, false
}

func (r *Repository) cached(ctx context.Context, id string) (savedTimeline, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := "chat/" + id
	var disk savedTimeline
	var read bool
	for !r.closed && !r.revoked && ctx.Err() == nil {
		for _, p := range r.recent {
			if p.Session == id {
				return p, true
			}
		}
		for _, batch := range []map[string]any{r.dirty, r.flushing} {
			if pending, exists := batch[key]; exists {
				page, ok := pending.(savedTimeline)
				return page, ok
			}
		}
		if read || r.db == nil {
			if disk.Session == id && id != "" {
				r.keep(disk)
				return disk, true
			}
			break
		}
		// Recheck memory on return. If an entire checkpoint ran while
		// decoding an evicted row, its old database image can be stale.
		generation := r.checkpoint
		r.mu.Unlock()
		var v savedTimeline
		ok, err := r.db.Read(ctx, key, &v)
		if ok && err == nil && v.Session == id {
			// Older clients cached cards without recording whether their run
			// ended. Only a fresh host snapshot can confirm those cards.
			if !v.TerminalCards {
				for i := range v.Items {
					v.Items[i].Deliveries = nil
				}
			}
			// Older records may still carry queued or running flags.
			v = offlinePage(id, Timeline{Items: splitLegacyTasks(v.Items), Started: v.Started})
		}
		r.mu.Lock()
		read = generation == r.checkpoint
		if read && ok && err == nil {
			disk = v
		}
	}
	return savedTimeline{}, false
}

func (r *Repository) keep(p savedTimeline) {
	r.recent = slices.DeleteFunc(r.recent, func(old savedTimeline) bool { return old.Session == p.Session })
	r.recent = append(r.recent, p)
	if len(r.recent) > memoryPages {
		r.recent = slices.Delete(r.recent, 0, 1)
	}
}

func (r *Repository) saveMessages(ctx context.Context, id string, t Timeline) savedTimeline {
	page := offlinePage(id, t)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.revoked || ctx.Err() != nil {
		return savedTimeline{}
	}
	for f := range r.readers {
		if target := f.targets[id]; target != nil {
			target.saved.Store(true)
		}
	}
	r.keep(page)
	r.stage("chat/"+id, page)
	return page
}

// Keep the readable part of recent history. Do not persist attachment data,
// commands, tool output, approvals or a live stop/queue control.
func offlinePage(id string, t Timeline) savedTimeline {
	start := len(t.Items)
	size := 0
	for start > 0 && len(t.Items)-start < pageLimit {
		m := t.Items[start-1]
		size += len(m.Text) + len(m.Author) + len(m.Worktree) + len(m.Activity)*64
		for _, a := range m.Activity {
			size += len(a.Skill) + len(wire.String(a.Label, "label"))
			for tag, value := range object(a.Label, "locales") {
				label, _ := value.(string)
				size += len(tag) + len(label)
			}
		}
		if r := m.Result; r != nil {
			size += len(r.Code) + len(r.Reason) + len(r.Status) + len(r.Kind)
		}
		for _, d := range m.Deliveries {
			size += len(d.Name) + len(d.Path) + len(d.MediaType) + len(d.ArtifactID) + len(d.Worktree) + len(d.Session) + len(d.Turn) + len(d.FileRevision)
		}
		for _, step := range m.Steps {
			size += len(step.Description)
		}
		if size > pageBytes {
			break
		}
		start--
	}
	p := savedTimeline{Session: id, TerminalCards: true, Items: make([]Message, 0, len(t.Items)-start), Started: map[string]int64{}}
	for _, m := range t.Items[start:] {
		m.QueueItem, m.Running, m.Queued = nil, false, false
		if slices.ContainsFunc(m.Activity, func(a Activity) bool { return a.Running }) {
			m.Activity = slices.Clone(m.Activity)
			for i := range m.Activity {
				m.Activity[i].Running = false
			}
		}
		if ms := t.Started[m.Turn]; ms > 0 {
			p.Started[m.Turn] = ms
		}
		m.Tools, m.Calls = nil, nil
		m.Files = slices.Clone(m.Files)
		for i, f := range m.Files {
			spec := wire.Object{"name": f.Name(), "media_type": f.MediaType()}
			if size := wire.AttachmentSize(f.Item); size >= 0 {
				spec["size"] = size
			}
			item := wire.Object{"id": wire.String(f.Item, "id"), "spec": spec}
			if id := wire.AttachmentFingerprint(f.Item, f.Image); id != "" {
				item["local_fingerprint"] = id
			}
			m.Files[i] = Attachment{Item: item}
		}
		if m.Text != "" || m.Result != nil || m.Retry != nil || len(m.Activity)+len(m.Steps)+len(m.Files)+len(m.Deliveries) > 0 {
			p.Items = append(p.Items, m)
		}
	}
	return p
}

// When an authenticated recent page overlaps a previous history request,
// retain only its older prefix. All positions from the first shared turn
// onwards belong to the live page, including edits, removals and queue order.
func withEarlier(t Timeline, saved savedTimeline) Timeline {
	if !t.Older || len(t.Items) == 0 || len(saved.Items) == 0 || t.Items[0].Turn == "" || t.Items[0].Queued {
		return t
	}
	i := slices.IndexFunc(saved.Items, func(m Message) bool { return m.Turn == t.Items[0].Turn })
	if i <= 0 {
		return t
	}
	ms := make(map[string]int64, i+len(t.Started))
	for _, m := range saved.Items[:i] {
		ms[m.Turn] = saved.Started[m.Turn]
	}
	// Pending inputs may have moved across the anchor. Their latest
	// authenticated order wins over a speculative earlier prefix.
	for _, m := range t.Items {
		if _, duplicate := ms[m.Turn]; duplicate {
			return t
		}
	}
	maps.DeleteFunc(ms, func(_ string, stamp int64) bool { return stamp <= 0 })
	t.Items = slices.Concat(saved.Items[:i], t.Items)
	maps.Copy(ms, t.Started)
	t.Started = ms
	return t
}
