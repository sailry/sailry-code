package inbox

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/local"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type sender interface {
	Prepare(context.Context, wire.Object) (string, error)
	Execute(context.Context, string) (wire.Object, error)
	Resolve(context.Context, string) (wire.Object, error)
}

type Delivery string

const (
	Waiting      Delivery = "waiting"
	Sending      Delivery = "sending"
	Checking     Delivery = "checking"
	Unconfirmed  Delivery = "unconfirmed"
	NotSent      Delivery = "failed"
	Editing      Delivery = "editing"
	VerifyOnHost Delivery = "verify"
	Sent         Delivery = "sent"
	maxPending            = 48
)

// Outgoing is the local projection of an existing session's text message.
// A host receipt identifies the bubble by turn, never by repeated text.
type Outgoing struct {
	ID                  uint64
	Session, Text, Turn string
	LongTask            bool
	State               Delivery
	requestID           string
	queuedTurn          string
}

// Matches recognizes a queue update that overtook its command receipt.
// A repeated message body is not evidence of admission.
func (p Outgoing) Matches(m Message) bool {
	if !m.User {
		return false
	}
	if p.Turn != "" {
		return m.Submission() == p.Turn
	}
	if p.queuedTurn != "" {
		return m.Submission() == p.queuedTurn
	}
	return p.requestID != "" && m.Queued && wire.String(m.QueueItem, "request") == p.requestID
}

// Prepared requests include the entire command. Extract only the public ID
// once on the worker, never decode a private command on each UI frame.
func preparedID(request string) string {
	var header struct {
		ID string `json:"id"`
	}
	if json.Unmarshal([]byte(request), &header) != nil {
		return ""
	}
	return header.ID
}

type envelope struct {
	Outgoing
	Revision   int64
	Request    string
	BaseTurn   string `json:",omitempty"`
	BaseStatus string `json:",omitempty"`
	observed   SubmissionHistory
	queueSeen  bool
	link       uint64
}

// Keep the last observed run separate from a receipt that the directory
// has not caught up with yet. Preview-only refreshes repeat the same run.
type liveChat struct {
	revision     int64
	turn, status string
	admitted     bool
}

func (v liveChat) input(id string) Chat {
	ch := Chat{ID: id, revision: v.revision, turn: v.turn, status: v.status}
	if v.admitted {
		ch.status = "queued"
	}
	return ch
}

// Outbox owns one pairing route. The UI takes only short memory locks.
// One checkpoint worker can persist a second draft even while the sender
// waits for a slow host. A write-ahead checkpoint precedes every Execute.
type Outbox struct {
	repo           *Repository
	client         sender
	ctx            context.Context
	cancel         context.CancelFunc
	wg             sync.WaitGroup
	closeOnce      sync.Once
	mu             sync.Mutex
	nextID         uint64
	link           uint64
	version, saved uint64
	items          []envelope
	live           map[string]liveChat
	online, closed bool
	work, save     chan struct{}
	notify         func()
}

func (r *Repository) StartOutbox(parent context.Context, client sender, notify func()) *Outbox {
	if r.db == nil || client == nil {
		return nil
	}
	// A second sender must not load an older checkpoint while its
	// predecessor is finishing an in-flight request for this route.
	r.writing.Lock()
	defer r.writing.Unlock()
	if notify == nil {
		notify = func() {}
	}
	var items []envelope
	if _, err := r.db.Read(parent, local.Outbox, &items); err != nil {
		return nil
	}
	ctx, cancel := context.WithCancel(parent)
	q := &Outbox{repo: r, client: client, ctx: ctx, cancel: cancel, notify: notify, items: items, work: make(chan struct{}, 1), save: make(chan struct{}, 1)}
	for i, item := range items {
		q.nextID = max(q.nextID, item.ID)
		// A crash can occur on either side of the network write. If a request
		// was checkpointed, resolving it is the only safe automatic action.
		if item.Request != "" {
			q.items[i].State = Unconfirmed
			q.items[i].requestID = preparedID(item.Request)
		} else if item.State == Sending {
			q.items[i].State = Waiting
		} else if item.State != Waiting && item.State != NotSent && item.State != VerifyOnHost {
			q.items[i].State = NotSent
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.revoked || r.outbox != nil || ctx.Err() != nil {
		cancel()
		return nil
	}
	r.outbox = q
	q.wg.Go(q.checkpoints)
	q.wg.Go(q.deliver)
	return q
}

func (q *Outbox) Close() {
	if q == nil {
		return
	}
	q.closeOnce.Do(func() {
		q.mu.Lock()
		q.closed = true
		q.mu.Unlock()
		q.cancel()
		q.wg.Wait()
		q.persist()
		q.mu.Lock()
		q.items, q.live = nil, nil
		q.mu.Unlock()
		q.repo.mu.Lock()
		q.repo.outbox = nil
		q.repo.mu.Unlock()
	})
}

func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// Called under q.mu. A send's synchronous write-ahead barrier can also
// satisfy a queued background checkpoint for the same version.
func (q *Outbox) changed() {
	q.version++
	signal(q.save)
}

func (q *Outbox) Enqueue(ch Chat, text string, long bool) bool {
	return q.enqueue(ch, text, long, 0)
}

// Retry replaces only the reserved slot. Never append a stale edit as a new send.
func (q *Outbox) Retry(id uint64, ch Chat, text string, long bool) bool {
	return id != 0 && q.enqueue(ch, text, long, id)
}

func (q *Outbox) enqueue(ch Chat, text string, long bool, editing uint64) bool {
	if q == nil || ch.ID == "" || ch.revision <= 0 || strings.TrimSpace(text) == "" || len(text) > 64<<10 {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || q.ctx.Err() != nil {
		return false
	}
	item := envelope{Outgoing: Outgoing{ID: editing, Session: ch.ID, Text: text, LongTask: long, State: Waiting}, Revision: ch.revision}
	if editing != 0 {
		i := slices.IndexFunc(q.items, func(e envelope) bool {
			return e.ID == editing && e.Session == ch.ID && e.State == Editing
		})
		if i < 0 {
			return false
		}
		q.items[i] = item
	} else {
		if len(q.items) >= maxPending {
			q.items = slices.DeleteFunc(q.items, func(e envelope) bool { return e.State == Sent })
			if len(q.items) >= maxPending {
				return false
			}
		}
		q.nextID++
		item.ID = q.nextID
		q.items = append(q.items, item)
	}
	q.changed()
	signal(q.work)
	return true
}

func (q *Outbox) Sync(o Overview) {
	if q == nil {
		return
	}
	active := make(map[string]liveChat, len(o.Chats))
	for _, ch := range o.Chats {
		active[ch.ID] = liveChat{revision: ch.revision, turn: ch.turn, status: ch.status}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || q.ctx.Err() != nil {
		return
	}
	for id, ch := range active {
		if prior := q.live[id]; prior.admitted && prior.revision == ch.revision && prior.turn == ch.turn && prior.status == ch.status {
			ch.admitted = true
			active[id] = ch
		}
	}
	online := o.Connected && (o.Chats != nil || o.Archived != nil)
	if online {
		if !q.online {
			q.link++
		}
		known := map[string]bool{}
		for _, ch := range o.Archived {
			known[ch.ID] = true
		}
		q.items = slices.DeleteFunc(q.items, func(e envelope) bool {
			_, exists := active[e.Session]
			if !exists && !known[e.Session] {
				q.changed()
				return true
			}
			return false
		})
		for i, e := range q.items {
			if !q.online && e.State == Unconfirmed && e.Request != "" {
				q.items[i].State = Checking
			}
			if known[e.Session] && e.State == Waiting {
				q.items[i].State = NotSent
				q.changed()
			}
		}
	}
	q.live, q.online = active, online
	if online && len(q.items) != 0 {
		signal(q.work)
	}
}

func (q *Outbox) Messages(id string) []Outgoing {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	var items []Outgoing
	for _, e := range q.items {
		if e.Session == id {
			items = append(items, e.Outgoing)
		}
	}
	return items
}

// Edit holds the original text and position until Retry or Discard. On a
// cold start the composer is gone, so StartOutbox restores it as NotSent.
func (q *Outbox) Edit(id uint64) bool {
	if q == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || q.ctx.Err() != nil {
		return false
	}
	for i, e := range q.items {
		if e.ID == id && (e.State == Waiting || e.State == NotSent) {
			q.items[i].State = Editing
			q.changed()
			return true
		}
	}
	return false
}

// Discard is explicit: clearing the composer must not release later messages.
func (q *Outbox) Discard(id uint64) bool {
	if q == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || q.ctx.Err() != nil {
		return false
	}
	for i, e := range q.items {
		if e.ID == id && (e.State == Editing || e.State == NotSent || e.State == VerifyOnHost) {
			q.items = slices.Delete(q.items, i, i+1)
			q.changed()
			signal(q.work)
			return true
		}
	}
	return false
}

func (q *Outbox) Check(id uint64) {
	if q == nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || q.ctx.Err() != nil {
		return
	}
	for i, e := range q.items {
		if q.online && e.ID == id && e.State == Unconfirmed && e.Request != "" {
			q.items[i].State = Checking
			signal(q.work)
			return
		}
	}
}

// Only a server timeline can replace an acknowledged local bubble.
func (q *Outbox) Observe(id string, messages []Message) {
	q.observe(id, messages, true)
}

func (r *Repository) observeSubmissions(id string, messages []Message, settle bool) {
	r.mu.Lock()
	q := r.outbox
	r.mu.Unlock()
	q.observe(id, messages, settle)
}

func (q *Outbox) observe(id string, messages []Message, settle bool) {
	if q == nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if !slices.ContainsFunc(q.items, func(e envelope) bool {
		return e.Session == id && (settle && e.State == Sent || e.State == Sending || e.Request != "")
	}) {
		return
	}
	// Receipt identity is independent of the cache's row limit. Even a
	// single run can have hundreds of tool rows following the input.
	seen := make(map[string]bool)
	queued := make(map[string]string)
	for i := range messages {
		m := &messages[i]
		if turn := m.Submission(); turn != "" {
			seen[turn] = true
			if m.Queued {
				if request := wire.String(m.QueueItem, "request"); request != "" {
					queued[request] = turn
				}
			}
		}
	}
	for i := range q.items {
		e := &q.items[i]
		if e.Session == id && (e.State == Sending || e.Request != "") {
			// A short reconnect page must not erase evidence seen while
			// waiting for the original receipt. Keep IDs only, never text.
			e.observed.Observe(messages)
			// A matching host queue row warrants one receipt lookup, not
			// a replay or an inferred success. Repeated frames must not poll.
			if turn := queued[e.requestID]; !e.queueSeen && turn != "" {
				e.queueSeen, e.queuedTurn = true, turn
				if e.State == Unconfirmed && q.online {
					e.State = Checking
					signal(q.work)
				}
			}
		}
	}
	// Do not remove a sent echo on the observer goroutine ahead of the
	// corresponding foreground frame. Warm reads have no foreground owner.
	if settle {
		q.items = slices.DeleteFunc(q.items, func(e envelope) bool {
			return e.Session == id && e.State == Sent && seen[e.Turn]
		})
	}
}

func (q *Outbox) persist() error {
	r := q.repo
	r.writing.Lock()
	defer r.writing.Unlock()
	r.mu.Lock()
	unavailable := r.revoked || r.outbox != q
	r.mu.Unlock()
	if unavailable {
		return local.ErrUnavailable
	}
	q.mu.Lock()
	version := q.version
	if version == q.saved {
		q.mu.Unlock()
		return nil
	}
	items := slices.Clone(q.items)
	q.mu.Unlock()
	items = slices.DeleteFunc(items, func(e envelope) bool { return e.State == Sent })
	var data any
	if len(items) > 0 {
		data = items
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.db.Commit(ctx, map[string]any{local.Outbox: data}); err != nil {
		return err
	}
	q.saved = version // protected by r.writing
	return nil
}

func (q *Outbox) checkpoints() {
	for {
		select {
		case <-q.ctx.Done():
			return
		case <-q.save:
			if err := q.persist(); err != nil {
				q.mu.Lock()
				for i, e := range q.items {
					if e.State == Waiting {
						q.items[i].State = NotSent
					}
				}
				q.mu.Unlock()
				q.notify()
			}
		}
	}
}

// claim preserves ordering within a conversation. A failed message in one
// session never prevents another session from making progress.
func (q *Outbox) claim() (envelope, liveChat, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.online || q.closed {
		return envelope{}, liveChat{}, false
	}
	blocked := map[string]bool{}
	for i, e := range q.items {
		if e.State == Sent || blocked[e.Session] {
			continue
		}
		blocked[e.Session] = true
		ch, ok := q.live[e.Session]
		e.link = q.link
		if e.State == Checking && e.Request != "" {
			return e, ch, true
		}
		if e.State != Waiting || !ok || ch.revision < e.Revision {
			continue
		}
		q.items[i].State, e.State = Sending, Sending
		return e, ch, true
	}
	return envelope{}, liveChat{}, false
}

func (q *Outbox) deliver() {
	for {
		select {
		case <-q.ctx.Done():
			return
		case <-q.work:
		}
		for q.ctx.Err() == nil {
			item, ch, ok := q.claim()
			if !ok {
				break
			}
			q.notify()
			q.dispatch(item, ch)
			q.notify()
		}
	}
}

func (q *Outbox) dispatch(e envelope, ch liveChat) {
	ctx, cancel := context.WithTimeout(q.ctx, 45*time.Second)
	defer cancel()
	var reply wire.Object
	var err error
	switch {
	case e.Request != "":
		reply, err = q.client.Resolve(ctx, e.Request)
	case ch.revision != e.Revision:
		// Do not silently rebase offline text across a change of model,
		// permissions, worktree or other desktop edits.
		q.finish(e, NotSent, "", 0)
		return
	default:
		cmd, fail := submission(ch.input(e.Session), Draft{Text: e.Text, LongTask: e.LongTask})
		if fail != nil {
			q.finish(e, NotSent, "", 0)
			return
		}
		e.Request, fail = q.client.Prepare(ctx, cmd)
		if fail != nil || e.Request == "" {
			// Preparation is local. Unlike cancellation during Execute,
			// a route switch here leaves a safely unsent message.
			if q.ctx.Err() != nil {
				q.finish(e, Waiting, "", 0)
			} else {
				q.finish(e, NotSent, "", 0)
			}
			return
		}
		id := preparedID(e.Request)
		q.mu.Lock()
		index := slices.IndexFunc(q.items, func(item envelope) bool { return item.ID == e.ID })
		if index >= 0 {
			q.items[index].Request = e.Request
			q.items[index].requestID = id
			q.items[index].BaseTurn, q.items[index].BaseStatus = ch.turn, ch.status
			q.version++
		}
		q.mu.Unlock()
		if index < 0 {
			return
		}
		if q.persist() != nil {
			q.finish(e, NotSent, "", 0)
			return
		}
		q.mu.Lock()
		current, exists := q.live[e.Session]
		connected := q.online && exists && current == ch
		q.mu.Unlock()
		if !connected || ctx.Err() != nil {
			q.finish(e, Waiting, "", 0)
			return
		}
		reply, err = q.client.Execute(ctx, e.Request)
	}
	if err == nil {
		if turn, fail := receipt(reply, e.Session); fail == nil {
			q.finish(e, Sent, wire.String(turn, "id"), number(turn, "revision"))
			return
		}
	}
	state := Unconfirmed
	var fault *wire.CommandError
	if errors.As(err, &fault) {
		if fault.Fault.Code == "outcome_unknown" {
			if fault.Released {
				state = VerifyOnHost
			}
		} else if fault.Released || e.State == Sending {
			state = NotSent
		}
	}
	q.finish(e, state, "", 0)
}

func (q *Outbox) finish(e envelope, state Delivery, turn string, revision int64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	i := slices.IndexFunc(q.items, func(item envelope) bool { return item.ID == e.ID })
	if i < 0 {
		return
	}
	item := &q.items[i]
	current, exists := q.live[e.Session]
	if state == Waiting && q.online && !exists {
		state = NotSent
	}
	if state == Unconfirmed && q.online && (e.link != q.link || e.State == Sending && item.queueSeen) {
		// Either a reconnect or the host queue can beat a lost reply.
		// A failed lookup itself must return to the manual check control.
		state = Checking
	}
	item.State, item.Turn = state, turn
	q.changed()
	if state == Unconfirmed || state == Checking {
		return
	}
	observed := item.observed[turn] || turn != "" && item.queuedTurn == turn
	sameRun := item.BaseTurn == current.turn && item.BaseStatus == current.status && item.Revision == current.revision
	item.Request, item.BaseTurn, item.BaseStatus = "", "", ""
	item.requestID, item.queuedTurn = "", ""
	item.observed, item.queueSeen = nil, false
	if state != Sent {
		return
	}

	// Admission often leaves the session revision unchanged. A second
	// input still has to queue behind the first. Never override a newer
	// observation, including when resolving a receipt after a restart.
	if exists && sameRun && current.turn != turn && revision == current.revision {
		current.admitted = true
		q.live[e.Session] = current
	}
	// A subsequent text captured in the same burst can follow the
	// acknowledged revision, but no other change is implicitly accepted.
	if revision > e.Revision {
		for j := i + 1; j < len(q.items); j++ {
			next := &q.items[j]
			if next.Session == e.Session && next.Revision == e.Revision && next.State == Waiting {
				next.Revision = revision
			}
		}
	}
	if observed {
		q.items = slices.Delete(q.items, i, i+1)
	}
}
