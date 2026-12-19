package term

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type operation struct {
	action     string
	input      object
	revision   int
	generation uint64
	text       *object
}

// View owns one ordered subscription, one input queue and one emulator.
// refresh only schedules a UI redraw. Network callbacks never touch UI state.
type View struct {
	ctx                context.Context
	cancel             context.CancelFunc
	client             wire.Client
	refresh            func()
	worktree, terminal string
	project, computer  string
	sample             *sampleTerminal
	queue              chan operation

	mu          sync.Mutex
	releaseOnce sync.Once
	tools
	tail                                *object
	retry, focus, appearanceSet, dark   bool
	screen                              screen
	started, connected, ended, claiming bool
	revision, lease                     int
	generation                          uint64
	issue                               string
	viewport, pending                   size
	due, disconnected                   time.Time

	composing string
	viewUI
}

func running(info object) bool { return wire.String(nested(info, "status"), "kind") == "running" }

func New(parent context.Context, client wire.Client, project wire.Object, refresh func()) *View {
	ctx, cancel := context.WithCancel(parent)
	v := &View{viewUI: newViewUI(), ctx: ctx, cancel: cancel, client: client, refresh: refresh, queue: make(chan operation, 64), worktree: wire.String(project, "worktree")}
	v.project, v.computer = wire.String(project, "name"), wire.String(project, "computer")
	if client == nil {
		v.screen.reset(size{39, 24})
		dir, output := "harbor-api", "go test ./...\r\n\x1b[2m?   harbor/api/cmd   [no tests]\x1b[0m\r\n\x1b[32mok\x1b[0m  harbor/api/auth  0.42s\r\n\x1b[32mok\x1b[0m  harbor/api/http  0.19s"
		switch project["id"] {
		case "lumen", "mobile":
			dir, output = "lumen-web", "pnpm test\r\n\x1b[32m12 tests passed\x1b[0m"
			if project["id"] == "mobile" {
				dir = "mobile-ui"
			}
		case "go":
			dir, output = "sailry-go", "go test ./...\r\n\x1b[32mok\x1b[0m  sdk/mobile  0.04s"
		}
		v.sample = &sampleTerminal{dir: dir}
		if project["sample"] == true {
			v.connected, v.revision = true, 1
		}
		v.sample.init(v, output)
	} else if v.worktree == "" {
		v.issue = i18n.T("terminal_no_worktree_selected")
	} else {
		for _, info := range wire.Objects(project, "terminals") {
			if wire.String(info, "worktree") == v.worktree && wire.String(info, "access") == "unrestricted" && info["tool"] == nil && info["ssh"] == nil && running(info) {
				v.terminal = wire.String(info, "id")
				break
			}
		}
	}
	context.AfterFunc(ctx, v.release)
	return v
}

func (v *View) release() {
	// A page pop and parent cancellation can overlap. Close must return
	// only after the shared cleanup has finished.
	v.releaseOnce.Do(func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		v.screen.close()
		v.connected = false
		v.invalidate()
	})
}

func (v *View) Close() { v.cancel(); v.release() }

func (v *View) call(action string, input object) (object, error) {
	result, err := v.client.Command(v.ctx, object{"kind": "call_native_module", "data": object{
		"scope": "profile", "module": "terminal", "action": action, "input": input,
	}})
	// Resolve lost create and claim responses by ID only. Never resend input.
	var fault *wire.CommandError
	if (action == "create_terminal" || action == "claim_terminal") && errors.As(err, &fault) && !fault.Released && fault.Fault.Code == "outcome_unknown" && fault.Request != "" {
		if r, ok := v.client.(interface {
			Resolve(context.Context, string) (wire.Object, error)
		}); ok {
			result, err = r.Resolve(v.ctx, fault.Request)
		}
	}
	if err != nil {
		return nil, err
	}
	out := nested(nested(result, "data"), "output")
	if result["kind"] != "native_module_result" || out == nil {
		return nil, errFrame
	}
	return out, nil
}

func (v *View) start(view size, appearance object) {
	input := object{"viewport": view.viewport(), "appearance": appearance}
	action := "open_terminal"
	if v.terminal == "" {
		action = "create_terminal"
		input["worktree"] = v.worktree
		input["access"] = "unrestricted"
	} else {
		input["terminal"] = v.terminal
	}
	info, err := v.call(action, input)
	id := wire.String(info, "id")
	v.mu.Lock()
	if v.ctx.Err() != nil {
		v.mu.Unlock()
		return
	}
	if err != nil || id == "" || (v.terminal != "" && v.terminal != id) || wire.String(info, "worktree") != v.worktree || info["access"] != "unrestricted" || info["tool"] != nil || info["ssh"] != nil || !running(info) {
		v.issue = i18n.T("terminal_open_failed")
		v.changed()
		v.mu.Unlock()
		v.refresh()
		return
	}
	// Existing terminals are read-only until this page explicitly claims
	// control. Routed controllers can share the same node identity.
	if action == "create_terminal" && info["owner"] != nil {
		v.lease = number(info["revision"])
	}
	v.terminal = id
	v.mu.Unlock()
	go v.send()
	v.watch()
}

// Harness already covers transient network failures. If its observer exits
// or drops a delta, only subscribe to the original terminal again. The fresh
// snapshot grants no input lease. Bound repeated faults during an outage.
func (v *View) watch() {
	tries := 0
	for v.ctx.Err() == nil {
		start := time.Now()
		ctx, stop := context.WithCancel(v.ctx)
		var failure error
		_ = v.client.Watch(ctx, object{"topic": "terminal", "data": v.terminal}, func(batch object) {
			if ctx.Err() != nil {
				return
			}
			failure = v.observe(batch)
			if failure != nil {
				stop()
			}
			v.refresh()
		})
		stop()
		if v.ctx.Err() != nil {
			return
		}
		v.mu.Lock()
		if v.connected {
			v.disconnected = time.Now()
		}
		v.invalidate()
		v.connected = false
		if time.Since(start) > 15*time.Second {
			tries = 0
		}
		v.retry = !v.ended && (tries >= 3 || failure == errFrame)
		finished := v.ended || v.retry
		if v.retry {
			v.issue = i18n.T("terminal_disconnected_warning")
		} else {
			v.issue = ""
		}
		v.mu.Unlock()
		v.refresh()
		if finished {
			return
		}
		select {
		case <-v.ctx.Done():
			return
		case <-time.After(500 * time.Millisecond << tries):
			tries++
		}
	}
}

func (v *View) invalidate() {
	v.changed()
	v.generation++
	v.paste = ""
	v.command = ""
	v.tail = nil
	v.focus = false
	v.appearanceSet = false
	v.composing = ""
	v.lease = 0
	v.claiming = false
	v.viewport = size{}
	v.pending = size{}
}

func (v *View) observe(batch object) (err error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	defer v.changed()
	defer func() {
		if err != nil {
			v.invalidate()
			v.connected = false
		}
	}()
	if v.ctx.Err() != nil {
		return v.ctx.Err()
	}
	if v.connected && batch["connected"] != true {
		v.disconnected = time.Now()
	}
	if batch["connected"] != true || (batch["reset"] == true && v.screen.vt != nil) {
		v.invalidate()
		v.connected = false
		if batch["reset"] == true {
			v.screen.close()
		}
	}
	// A transient fault belongs to the existing observer. Cancelling it here
	// would defeat Harness backoff and turn a recoverable drop into an exit.
	if batch["error"] != nil && batch["recovering"] != true {
		return errFrame
	}
	for _, item := range wire.Objects(batch, "updates") {
		info := nested(nested(item, "data"), "info")
		if wire.String(info, "id") != v.terminal || wire.String(info, "worktree") != v.worktree {
			return errFrame
		}
		if err := v.screen.apply(item); err != nil {
			return err
		}
		v.revision = number(info["revision"])
		v.ended = !running(info)
		v.connected = batch["connected"] == true && !v.ended
		if !v.connected || info["owner"] == nil || (v.lease > 0 && v.revision > v.lease) {
			v.invalidate()
		}
	}
	return nil
}

func (v *View) controls() bool {
	return v.connected && v.lease > 0 && v.lease == v.revision && v.ctx.Err() == nil
}

// enqueue runs under mu. An interrupted or full input queue must never
// execute a partial line later, even when a controller reclaims the shell.
func (v *View) enqueue(action string, input object) {
	if v.ctx.Err() != nil || !v.connected || v.revision < 1 || v.claiming {
		return
	}
	if action == "claim_terminal" {
		if v.lease > 0 {
			return
		}
		input["expected_revision"] = v.revision
		v.claiming = true
		v.changed()
	} else {
		if !v.controls() {
			return
		}
		input["revision"] = v.lease
	}
	// Only merge text still waiting in the queue. Keys, paste, ownership
	// changes and viewport updates must retain their original order.
	var text *object
	if parts := wire.Objects(input, "inputs"); len(parts) == 1 {
		if entry := nested(parts[0], "text"); entry != nil {
			if v.tail != nil {
				prev, next := wire.String(*v.tail, "text"), wire.String(entry, "text")
				if len(prev)+len(next) <= 4096 {
					(*v.tail)["text"] = prev + next
					return
				}
			}
			text = &entry
		}
	}
	v.tail = text
	input["terminal"] = v.terminal
	select {
	case v.queue <- operation{action, input, v.revision, v.generation, text}:
	default:
		v.invalidate()
		v.issue = i18n.T("terminal_input_queue_full")
	}
}

func (v *View) send() {
	for {
		select {
		case <-v.ctx.Done():
			return
		case op := <-v.queue:
			v.mu.Lock()
			if op.text == v.tail {
				v.tail = nil
			}
			valid := v.connected && op.generation == v.generation && op.revision == v.revision
			if !valid && op.action == "claim_terminal" && op.generation == v.generation {
				v.claiming = false
				v.changed()
			}
			v.mu.Unlock()
			if !valid || v.ctx.Err() != nil {
				if op.action == "claim_terminal" && v.ctx.Err() == nil {
					v.refresh()
				}
				continue
			}
			info, err := v.call(op.action, op.input)
			v.mu.Lock()
			if op.generation != v.generation || v.ctx.Err() != nil {
				v.mu.Unlock()
				continue
			}
			if err != nil {
				v.invalidate()
				v.issue = i18n.T("terminal_control_lost")
			} else if op.action == "claim_terminal" {
				v.changed()
				v.claiming = false
				rev := number(info["revision"])
				if wire.String(info, "id") == v.terminal && running(info) && info["owner"] != nil && rev > op.revision && rev >= v.revision {
					v.lease = rev
					v.focus = true
					v.issue = ""
				}
			}
			v.mu.Unlock()
			if err != nil || op.action == "claim_terminal" {
				v.refresh()
			}
		}
	}
}
