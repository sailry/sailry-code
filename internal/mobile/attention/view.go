package attention

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type View struct {
	signals                               *viewSignals
	Recovering                            func() bool
	reader                                document.Reader
	Links                                 func(context.Context, string, string) document.Links
	ctx                                   context.Context
	cancel, stopWatch, stopRead           context.CancelFunc
	post                                  func(func())
	exit                                  func()
	client                                wire.Client
	scope                                 obj
	rows                                  []obj
	item, report                          obj
	section                               *taskSection
	listErr, notice, note, guide, confirm string
	reading, sending, watchFailed         bool
	watchID, readID, visible              int
	live                                  pending
	drafts                                map[string]*draft
	resolved                              map[string]bool
	uncertain                             *operation
	link                                  *request
	focus, composing, guideFor, option    string
}

type operation struct {
	cmd           obj
	key, prepared string
}

func New(ctx context.Context, c wire.Client, scope obj, post func(func()), exit func()) *View {
	ctx, cancel := context.WithCancel(ctx)
	if scope == nil {
		scope = obj{}
	}
	v := &View{ctx: ctx, cancel: cancel, post: post, client: c, exit: exit, scope: scope, visible: 40, drafts: map[string]*draft{}, resolved: map[string]bool{}}
	// The live observer must still find the exact request before allowing a reply.
	v.focus = str(scope, "openRequest")
	if c == nil {
		v.demo()
		return v
	}
	if id := num(scope, "openTask"); id > 0 || str(scope, "openSession") != "" {
		v.item = obj{"id": id}
	}
	v.refresh()
	return v
}

func (v *View) Close() {
	v.cancel()
	v.section = nil
	v.uncertain = nil
	v.drafts = nil
	v.note, v.guide, v.option = "", "", ""
}

func (v *View) Back() bool {
	defer v.publish()
	if v.section != nil {
		v.section = nil
		return true
	}
	if v.confirm != "" {
		v.confirm = ""
		return true
	}
	if v.sending {
		return true
	}
	if v.focus != "" && v.focus == str(v.scope, "openRequest") && v.composing == "" {
		return false
	}
	if v.focus != "" || v.composing != "" {
		v.focus, v.composing = "", ""
		v.link = nil
		if v.uncertain == nil {
			v.notice = ""
		}
		return true
	}
	if v.item == nil || num(v.scope, "openTask") > 0 || str(v.scope, "openSession") != "" {
		return false
	}
	if v.stopRead != nil {
		v.stopRead()
	}
	v.readID++
	v.item, v.report = nil, nil
	v.listErr = ""
	v.reading = false
	v.note, v.option = "", ""
	if v.uncertain == nil {
		v.notice = ""
	}
	return true
}

func (v *View) refresh() {
	defer v.publish()
	if v.sending || v.reading || v.client == nil {
		return
	}
	if v.uncertain == nil {
		v.notice = ""
	}
	if id := str(v.scope, "session"); id != "" && (v.stopWatch == nil || v.watchFailed || !v.live.live || slices.ContainsFunc(v.live.requests, func(r request) bool { return r.approval && !r.ready })) {
		v.watch(id)
	}
	v.readID++
	generation := v.readID
	v.reading = true
	previous := num(v.report, "revision")
	v.section = nil
	v.report = nil
	v.listErr = ""
	v.confirm = ""
	if v.composing == "card_return" {
		v.composing = ""
	}
	id := num(v.item, "id")
	linked := str(v.scope, "openSession")
	ctx, cancel := context.WithTimeout(v.ctx, 30*time.Second)
	v.stopRead = cancel
	go func() {
		defer cancel()
		var report obj
		var rows []obj
		var err error
		if linked != "" {
			report, err = readLinkedReport(ctx, v.client, linked)
		} else if id > 0 {
			report, err = readReport(ctx, v.client, id)
		} else {
			rows, err = readBoard(ctx, v.client, v.scope)
		}
		v.post(func() {
			if v.ctx.Err() != nil || v.readID != generation {
				return
			}
			defer v.publish()
			v.reading = false
			if err != nil {
				v.listErr = reason(err)
				return
			}
			v.report = report
			if linked != "" || num(v.scope, "openTask") > 0 {
				id = num(report, "id")
				v.item = obj{"id": id, "revision": report["revision"]}
			}
			if id != 0 && previous != num(report, "revision") {
				v.note, v.option = "", ""
			}
			if id == 0 {
				v.rows = rows
			}
		})
	}()
}

func (v *View) watch(id string) {
	if v.stopWatch != nil {
		v.stopWatch()
	}
	ctx, cancel := context.WithCancel(v.ctx)
	v.stopWatch = cancel
	v.watchFailed = false
	v.watchID++
	generation := v.watchID
	go func() {
		var previous *pending
		_ = observe(ctx, v.client, id, func(p pending) {
			// Streaming text updates need not invalidate an unchanged decision form.
			if previous != nil && reflect.DeepEqual(*previous, p) {
				return
			}
			previous = &p
			v.post(func() {
				if ctx.Err() != nil || v.watchID != generation {
					return
				}
				if p.live {
					for key := range v.resolved {
						if !slices.ContainsFunc(p.requests, func(r request) bool { return r.id == key }) {
							delete(v.resolved, key)
						}
					}
					for key := range v.drafts {
						if !slices.ContainsFunc(p.requests, func(r request) bool { return r.id == key }) {
							delete(v.drafts, key)
						}
					}
				}
				v.live = p
				v.publish()
			})
		})
		v.post(func() {
			if ctx.Err() == nil && v.watchID == generation {
				v.watchFailed = true
				v.live = pending{}
				v.publish()
			}
		})
	}()
}

func reason(err error) string {
	var fail *wire.CommandError
	if errors.As(err, &fail) {
		switch fail.Fault.Code {
		case "revision_conflict", "conflict":
			return i18n.T("request_changed")
		case "permission_denied", "forbidden":
			return i18n.T("request_host_permission")
		case "invalid_request":
			return i18n.T("request_check_and_retry")
		case "outcome_unknown":
			return i18n.T("request_unknown_result")
		}
	}
	return i18n.T("request_refresh_result")
}

func (v *View) blocked() bool { return v.sending || v.uncertain != nil || v.ctx.Err() != nil }

func (v *View) respond(r request, action string, d *draft) {
	defer v.publish()
	if v.blocked() || !v.live.live || v.resolved[r.id] {
		return
	}
	if !slices.ContainsFunc(v.live.requests, func(current request) bool {
		return reflect.DeepEqual(current, r)
	}) {
		return
	}
	cmd := r.build(action, d, num(v.scope, "revision"))
	if cmd == nil {
		v.notice = i18n.T("request_incomplete")
		return
	}
	v.send(operation{key: r.id, cmd: cmd})
}

// A draft belongs to the turn that was running when the editor opened.
func (v *View) beginGuide() {
	if !v.canGuide() || v.blocked() {
		return
	}
	if v.guideFor != v.live.turn {
		v.guide = ""
	}
	v.guideFor, v.composing, v.notice = v.live.turn, "guide", ""
	v.publish()
}

func (v *View) guideTurn() {
	text := strings.TrimSpace(v.guide)
	rev := num(v.scope, "revision")
	if !v.canGuide() || (v.guideFor != "" && v.guideFor != v.live.turn) || text == "" || v.blocked() {
		return
	}
	data := message(text, rev)
	data["recipient"] = v.live.turn
	v.send(operation{key: "guide", cmd: command("guide_turn", data)})
}

func (v *View) act(action string) {
	defer v.publish()
	if v.blocked() || v.reading {
		return
	}
	text := v.note
	if action == "card_answer" && v.option != "" {
		if !slices.Contains(stringsOf(taskQuestion(v.item, v.report), "needs_input_options"), v.option) {
			return
		}
		text = strings.TrimSpace(v.option + "\n" + v.note)
	}
	cmd, err := taskCommand(v.item, v.report, action, text)
	if err != nil {
		v.notice = i18n.T("task_check_reply")
		return
	}
	if action != "card_answer" && action != v.confirm {
		v.confirm = action
		return
	}
	v.confirm = ""
	v.send(operation{cmd: cmd})
}

type resolver interface {
	Resolve(context.Context, string) (obj, error)
}

func (v *View) send(op operation) {
	defer v.publish()
	if v.sending || v.ctx.Err() != nil {
		return
	}
	if v.client == nil {
		v.demoApply(op)
		return
	}
	v.sending = true
	v.notice = ""
	go func() {
		ctx, cancel := context.WithTimeout(v.ctx, 45*time.Second)
		defer cancel()
		var reply obj
		var err error
		if op.prepared == "" {
			reply, err = v.client.Command(ctx, op.cmd)
		} else {
			reply, err = v.client.(resolver).Resolve(ctx, op.prepared)
		}
		v.post(func() {
			if v.ctx.Err() != nil {
				return
			}
			defer v.publish()
			v.sending = false
			v.uncertain = nil
			if err != nil {
				v.notice = reason(err)
				var fail *wire.CommandError
				if errors.As(err, &fail) && fail.Fault.Code == "outcome_unknown" && !fail.Released {
					op.prepared = fail.Request
				}
				if _, ok := v.client.(resolver); ok && op.prepared != "" && (fail == nil || fail.Fault.Code == "outcome_unknown" && !fail.Released) {
					v.uncertain = &op
				}
				if op.key == "" {
					v.composing = ""
					v.report = nil
					v.confirm = ""
				}
				return
			}
			if !validReply(op.cmd, reply) {
				v.notice = reason(errInvalid)
				if op.key == "" {
					v.composing = ""
					v.report = nil
				}
				return
			}
			v.finish(op)
		})
	}()
}

func (v *View) finish(op operation) {
	switch op.key {
	case "guide":
		v.composing, v.guide, v.guideFor = "", "", ""
		v.notice = i18n.T("task_guidance_sent")
	case "":
		v.composing = ""
		v.Back()
		v.refresh()
		v.notice = i18n.T("task_updated")
	default:
		if v.focus == op.key {
			v.focus = ""
		}
		v.resolved[op.key] = true
		delete(v.drafts, op.key)
		v.notice = i18n.T("task_response_sent")
	}
}

// NavigationDepth distinguishes task details from their originating list.
func (v *View) NavigationDepth() int {
	depth := 0
	if v.item != nil {
		depth++
	}
	if v.focus != "" || v.composing != "" {
		depth++
	}
	return depth
}
