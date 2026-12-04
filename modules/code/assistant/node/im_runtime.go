package assistantnode

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

var imDriverFactories = map[string]func() imDriver{
	"feishu": newFeishuDriver, "wecom": newWeComDriver, "weixin": newWeixinDriver, "dingtalk": newDingTalkDriver,
	"telegram": newTelegramDriver, "discord": newDiscordDriver, "slack": newSlackDriver,
}

type imWorker struct {
	driver    imDriver
	conn      *imConnection
	ctx       context.Context
	cancel    context.CancelFunc
	ready     bool
	botName   string
	lastError string
	updated   int64
	wake      chan struct{}
	done      chan struct{}
}

// One authenticated connection consumes events for every group bound to the bot.
func (r *sourceSupervisor) reconcileIM(sources []assistant.ProjectSource) {
	groups := map[string][]assistant.ProjectSource{}
	for _, src := range sources {
		if src.Enabled && src.Kind == assistant.SourceKindChannel {
			key := src.IMAccountKey()
			groups[key] = append(groups[key], src)
		}
	}
	r.imMu.Lock()
	if r.im == nil {
		r.im = make(map[string]*imWorker)
	}
	var retired []*imWorker
	for key, worker := range r.im {
		if slices.EqualFunc(worker.conn.Bindings, groups[key], func(a, b assistant.ProjectSource) bool { return a.ID == b.ID && a.Revision == b.Revision }) {
			delete(groups, key)
			continue
		}
		worker.cancel()
		delete(r.im, key)
		retired = append(retired, worker)
	}
	r.imMu.Unlock()
	// Telegram allows one getUpdates consumer. Finish the old read before dialing again.
	for _, worker := range retired {
		<-worker.done
	}
	for key, sources := range groups {
		if r.ctx.Err() != nil {
			return
		}
		first := sources[0]
		for _, candidate := range sources[1:] {
			if candidate.Revision > first.Revision {
				first = candidate
			}
		}
		factory := imDriverFactories[first.Driver]
		if factory == nil {
			continue
		}
		ctx, cancel := context.WithCancel(r.ctx)
		c := &imConnection{Driver: first.Driver, Config: first.Config, Bindings: sources}
		w := &imWorker{driver: factory(), conn: c, ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1), done: make(chan struct{})}
		c.readCursor = func() (string, error) { return r.svc.store.IMCursor(key) }
		c.saveCursor = func(cursor string) error { return r.svc.store.SaveIMCursor(first, key, cursor) }
		c.onConnect = func() { r.setIMState(w, true, ""); w.notify() }
		c.onDisconnect = func() { r.setIMState(w, false, "") }
		c.onBotName = func(name string) { r.setIMBotName(w, name) }
		c.OnReceive = func(ctx context.Context, target string, msg imMessage) error {
			var errs []error
			for _, src := range sources {
				if src.Target != "" && src.Target != target {
					continue
				}
				if err := r.receiveIM(ctx, w, src, target, msg); err != nil {
					errs = append(errs, err)
				}
			}
			return errors.Join(errs...)
		}
		r.imMu.Lock()
		r.im[key] = w
		r.imMu.Unlock()
		r.wg.Add(1)
		go r.runIM(w)
	}
}

func (r *sourceSupervisor) receiveIM(ctx context.Context, w *imWorker, src assistant.ProjectSource, target string, msg imMessage) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	openGroupChannel := src.Kind == assistant.SourceKindChannel && strings.HasPrefix(src.TargetRecipient, "team:") && src.OwnerExternalID == "" && len(src.ExternalMembers) == 0
	if openGroupChannel {
		if !msg.Mentioned && !msg.Direct {
			return nil
		}
	} else {
		member, known := src.ExternalMemberByID(msg.SenderID)
		if !known || member.Role == assistant.ExternalMemberOwner && (!src.AllowOwnerCommands || !msg.Mentioned && !msg.Direct) {
			return nil
		}
	}
	host := r.svc.host
	user, err := host.CurrentUser(ctx)
	if err != nil {
		return err
	}
	if !user.Local {
		return permissionDenied("channel requires its local owner")
	}
	if src.Project != (protocol.ProjectID{}) {
		if err := host.CheckProjectAccess(ctx, src.Project, true); err != nil {
			return err
		}
	}
	driver, _ := assistant.BuiltinChannelDriver(src.Driver)
	msg.Name = assistant.TruncateUTF8Bytes(compactLine(msg.Name, 128), 128)
	if !assistant.ValidSenderAvatar(msg.AvatarURL) {
		msg.AvatarURL = ""
	}
	msg.Text = assistant.TruncateUTF8Bytes(msg.Text, 65536)
	_, err = receiveChannelMessage(ctx, host, r.svc, src, src.ChannelKey(), channelMessageInput{SourceID: src.ID, EventID: msg.EventID, ExternalID: msg.MessageID, SenderID: msg.SenderID, SenderName: msg.Name, SenderAvatar: msg.AvatarURL, Text: msg.Text, Target: target, ThreadID: msg.ThreadID, ReplyTo: msg.ReplyTo, MentionedBot: msg.Mentioned, Direct: msg.Direct, OpaqueSenderID: msg.OpaqueSenderID, ChannelName: driver.Label})
	if err != nil {
		if w != nil {
			r.setIMState(w, true, sanitizeExternalError(err))
		}
		var fault *protocol.Fault
		if errors.As(err, &fault) && (fault.Code == protocol.ErrorCodeInvalidRequest || fault.Code == protocol.ErrorCodePermissionDenied || fault.Code == protocol.ErrorCodeNotFound || fault.Code == protocol.ErrorCodeRevisionConflict || fault.Code == protocol.ErrorCodeNotConfigured) {
			slog.Warn("dropping rejected channel message", "driver", src.Driver, "source", src.ID, "event", msg.EventID, "err", err)
			return nil
		}
	}
	if err == nil {
		if w != nil {
			r.setIMState(w, true, "")
		}
		r.publishIMChange(ctx)
	}
	return err
}

func (r *sourceSupervisor) publishIMChange(ctx context.Context) {
	if host, ok := r.svc.host.(native.ProjectTaskWorkPublisher); ok {
		_ = host.NotifyProjectTaskWorkChanged(ctx)
	}
}

func (w *imWorker) notify() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (r *sourceSupervisor) setIMState(w *imWorker, ready bool, detail string) {
	r.imMu.Lock()
	if w.ctx.Err() != nil || (w.ready == ready && w.lastError == detail) {
		r.imMu.Unlock()
		return
	}
	w.ready, w.lastError, w.updated = ready, detail, time.Now().UnixMilli()
	r.imMu.Unlock()
	r.publishIMChange(w.ctx)
}

func (r *sourceSupervisor) setIMBotName(w *imWorker, name string) {
	r.imMu.Lock()
	if w.ctx.Err() != nil || w.botName == name {
		r.imMu.Unlock()
		return
	}
	w.botName = name
	r.imMu.Unlock()
	r.publishIMChange(w.ctx)
}

type sourceWSStatus struct {
	native.PluginWebSocketStatus
	BotName string `json:"bot_name,omitempty"`
}

func (r *sourceSupervisor) imStatuses() []sourceWSStatus {
	r.imMu.Lock()
	defer r.imMu.Unlock()
	var result []sourceWSStatus
	for _, w := range r.im {
		for _, src := range w.conn.Bindings {
			result = append(result, sourceWSStatus{
				PluginWebSocketStatus: native.PluginWebSocketStatus{Package: src.ChannelKey(), ConnectionKey: src.ID, Connected: w.ready, LastError: w.lastError, UpdatedAt: w.updated},
				BotName:               w.botName,
			})
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ConnectionKey < result[j].ConnectionKey })
	return result
}

func (r *sourceSupervisor) wakeIM(source string) {
	r.imMu.Lock()
	defer r.imMu.Unlock()
	for _, w := range r.im {
		if w.ready && slices.ContainsFunc(w.conn.Bindings, func(s assistant.ProjectSource) bool { return s.ID == source }) {
			w.notify()
			return
		}
	}
}

func (r *sourceSupervisor) runIM(w *imWorker) {
	defer r.wg.Done()
	defer close(w.done)
	var deliveries sync.WaitGroup
	deliveries.Add(1)
	go func() {
		defer deliveries.Done()
		for {
			select {
			case <-w.ctx.Done():
				return
			case <-w.wake:
				for _, s := range w.conn.Bindings {
					r.drainIM(w, s)
				}
			}
		}
	}()
	defer deliveries.Wait()
	delay := time.Second
	for w.ctx.Err() == nil {
		start := time.Now()
		err := w.driver.Run(w.ctx, w.conn)
		if w.ctx.Err() != nil {
			return
		}
		detail := ""
		if err != nil {
			detail = "Channel disconnected. Check the bot credentials, permissions and network."
		}
		r.setIMState(w, false, detail)
		if time.Since(start) > time.Minute {
			delay = time.Second
		}
		timer := time.NewTimer(delay)
		select {
		case <-w.ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		delay = min(delay*2, time.Minute)
	}
}

func (r *sourceSupervisor) drainIM(w *imWorker, src assistant.ProjectSource) {
	for w.ctx.Err() == nil {
		r.imMu.Lock()
		ready := w.ready
		r.imMu.Unlock()
		if !ready {
			return
		}
		claim := protocol.NewRequestID().String()
		e, send, err := r.svc.store.ClaimSourceEffect(src, claim)
		if err != nil || !send || e == nil {
			return
		}
		ctx, cancel := context.WithTimeout(w.ctx, 30*time.Second)
		receipt, sendErr := w.driver.Send(ctx, w.conn, src, *e)
		cancel()
		if sendErr != nil && (errors.Is(sendErr, errIMNotConnected) || w.ctx.Err() != nil) {
			_ = r.svc.store.ReleaseSourceEffect(src, claim, e.ID)
			return
		}
		state := "succeeded"
		if sendErr != nil {
			state, receipt = "unknown", ""
		}
		if _, err := r.svc.store.AckSourceEffect(src, claim, e.ID, state, receipt); err != nil {
			return
		}
	}
}
