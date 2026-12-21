package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// Revisions are UI-thread only. A read subscribes just the binding or branch
// that needs this projection, never the whole window.
type revision struct{ signal *ui.Signal[uint64] }

func (r *revision) read() uint64 {
	if r.signal == nil {
		r.signal = ui.NewSignal(uint64(0))
	}
	return r.signal.Get()
}
func (r *revision) bump() {
	if r.signal != nil {
		r.signal.Set(r.signal.Peek() + 1)
	}
}

// Draft signals live with the editor. Changes are written back before save;
// only fields affecting validation or conditional content notify dependants.
func draftField[T comparable](field *T, changed ...func()) *ui.Signal[T] {
	value := ui.NewSignal(*field)
	ui.Watch(value.Get, func(next, _ T) {
		if *field != next {
			*field = next
			for _, fn := range changed {
				fn()
			}
		}
	})
	return value
}

// Inspector, sidebar and chat mounts share dialogs only within a window.
type taskWindow struct {
	refs                                        int
	sources                                     sourcesDialogState
	promotion                                   promotion
	checks                                      deliveryChecks
	sourceEditor, promoteEditor, deliveryEditor revision
	feedback                                    map[string]*feedbackSelection
	feedbackChanged                             revision
	boards                                      map[*boardView]*boardProjection
}

var taskWindows = map[*ui.Context]*taskWindow{}

func windowFor(c *ui.Context) *taskWindow {
	w := taskWindows[c]
	if w == nil {
		w = &taskWindow{feedback: map[string]*feedbackSelection{}, boards: map[*boardView]*boardProjection{}}
		taskWindows[c] = w
	}
	return w
}
func mountTaskWindow(c *ui.Context) *taskWindow {
	w := windowFor(c)
	w.refs++
	ui.OnCleanup(func() {
		w.refs--
		if w.refs == 0 {
			delete(taskWindows, c)
		}
	})
	return w
}

type boardProjection struct {
	stop                            func()
	refs                            int
	data, accounts, polling, access revision
	writable                        bool
	node                            protocol.NodeID
	binding                         revision
	details                         map[uint64]*detailProjection
}
type detailProjection struct {
	refs                       int
	history, artifacts, review revision
}

func (p *boardProjection) detail(id uint64) *detailProjection {
	d := p.details[id]
	if d == nil {
		d = &detailProjection{}
		p.details[id] = d
	}
	d.refs++
	ui.OnCleanup(func() {
		d.refs--
		if d.refs == 0 {
			delete(p.details, id)
		}
	})
	return d
}
func (p *boardProjection) apply(change boardChange) {
	switch change.kind {
	case "binding":
		p.binding.bump()
		p.data.bump()
		p.accounts.bump()
		p.polling.bump()
		for _, d := range p.details {
			d.history.bump()
			d.artifacts.bump()
			d.review.bump()
		}
	case "accounts":
		p.accounts.bump()
	case "polling":
		p.polling.bump()
	case "history", "artifacts", "review":
		if d := p.details[change.item]; d != nil {
			switch change.kind {
			case "history":
				d.history.bump()
			case "artifacts":
				d.artifacts.bump()
			case "review":
				d.review.bump()
			}
		}
	default:
		p.data.bump()
	}
}

// Only a mounted consumer keeps the poll and the UI dispatcher alive. RPC
// completion may run on a worker, so never write a signal from that callback.
func (b *boardView) observe(c *ui.Context) *boardProjection {
	w := mountTaskWindow(c)
	p := w.boards[b]
	if p == nil {
		p = &boardProjection{details: map[uint64]*detailProjection{}, writable: b.canWriteTasks(), node: b.getServices().Node}
		syncAccess := func() {
			if writable, node := b.canWriteTasks(), b.getServices().Node; writable != p.writable || node != p.node {
				p.writable, p.node = writable, node
				p.access.bump()
			}
		}
		w.boards[b] = p
		b.mu.Lock()
		if b.updates == nil {
			b.updates = map[*ui.Context]func(boardChange){}
		}
		b.updates[c] = func(change boardChange) {
			c.Post(func() {
				if p.refs > 0 {
					syncAccess()
					if change.kind != "access" {
						p.apply(change)
					}
				}
			})
		}
		interval := b.pollInterval
		b.mu.Unlock()
		if interval > 0 {
			var poll func()
			poll = func() {
				if p.refs > 0 {
					syncAccess()
					b.snapshot()
					p.stop = c.After(interval, poll)
				}
			}
			p.stop = c.After(interval, poll)
		}
	}
	p.refs++
	ui.OnCleanup(func() {
		p.refs--
		if p.refs == 0 {
			if p.stop != nil {
				p.stop()
			}
			delete(w.boards, b)
			b.mu.Lock()
			delete(b.updates, c)
			b.mu.Unlock()
		}
	})
	return p
}
