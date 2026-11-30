package assistantnode

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type sourceSupervisor struct {
	svc     *BoardService
	ctx     context.Context
	cancel  context.CancelFunc
	changed chan struct{}
	wg      sync.WaitGroup
	imMu    sync.Mutex
	im      map[string]*imWorker
}

func newSourceSupervisor(svc *BoardService) *sourceSupervisor {
	ctx, cancel := context.WithCancel(context.Background())
	r := &sourceSupervisor{svc: svc, ctx: ctx, cancel: cancel, changed: make(chan struct{}, 1)}
	r.wg.Add(1)
	go r.run()
	return r
}
func (r *sourceSupervisor) refresh() {
	select {
	case r.changed <- struct{}{}:
	default:
	}
}
func (r *sourceSupervisor) close() { r.cancel(); r.wg.Wait() }

func (r *sourceSupervisor) run() {
	defer r.wg.Done()
	active := map[string]context.CancelFunc{}
	for {
		sources, err := r.svc.store.ListProjectSources(protocol.ProjectID{})
		if err == nil {
			want := map[string]bool{}
			for _, s := range sources {
				if s.Enabled && s.Kind == assistant.SourceKindFeishu {
					want[s.FeishuAppID] = true
				}
			}
			for app, cancel := range active {
				if !want[app] {
					cancel()
					delete(active, app)
				}
			}
			for app := range want {
				if active[app] == nil {
					ctx, cancel := context.WithCancel(r.ctx)
					active[app] = cancel
					r.wg.Add(1)
					go r.connect(ctx, app)
				}
			}
			r.reconcileIM(sources)
			r.reconcilePluginWebSockets(sources)
		}
		var retry <-chan time.Time
		pending, deliveryErr := r.notifyPluginDeliveries()
		if err != nil || r.flush() != nil || deliveryErr != nil || pending {
			retry = time.After(30 * time.Second)
		}
		select {
		case <-r.ctx.Done():
			return
		case <-r.changed:
		case <-retry:
		}
	}
}

func (r *sourceSupervisor) reconcilePluginWebSockets(sources []assistant.ProjectSource) {
	wsHost, ok := r.svc.host.(native.WorkSourcePluginHost)
	if !ok {
		return
	}
	plugins, err := wsHost.EnabledWorkSourcePlugins(r.ctx)
	if err != nil {
		return
	}
	hasWS := map[string]bool{}
	for _, p := range plugins {
		if p.HasWebSocket {
			hasWS[p.Package] = true
		}
	}
	type groupKey struct {
		pkg  string
		conn string
	}
	grouped := map[groupKey][]pluginSourceBinding{}
	for _, s := range sources {
		if !s.Enabled || s.Kind != assistant.SourceKindPlugin || !hasWS[s.PackageID] {
			continue
		}
		k := groupKey{pkg: s.PackageID, conn: s.WebSocketConnectionKey()}
		grouped[k] = append(grouped[k], pluginBinding(s))
	}
	specs := make([]native.PluginWebSocketSpec, 0, len(grouped))
	for k, bindings := range grouped {
		raw, _ := json.Marshal(map[string]any{"bindings": bindings})
		specs = append(specs, native.PluginWebSocketSpec{
			Package:       k.pkg,
			ConnectionKey: k.conn,
			Input:         raw,
		})
	}
	_ = wsHost.ReconcilePluginWebSockets(r.ctx, specs)
}

// A plugin callback runs asynchronously. Pending deliveries remain eligible
// after startup or a failed callback until a plugin claims them.
func (r *sourceSupervisor) notifyPluginDeliveries() (bool, error) {
	wakes, err := r.svc.store.PendingPluginDeliveryWakes()
	if err != nil {
		return false, err
	}
	var failures []error
	for _, wake := range wakes {
		if err := r.ctx.Err(); err != nil {
			return false, err
		}
		if strings.HasPrefix(wake.PackageID, "builtin:") {
			r.wakeIM(wake.SourceID)
			continue
		}
		if err := emitPluginWorkDelivery(r.ctx, r.svc.host, wake.PackageID, wake.SourceID, wake.Event, wake.ExternalID); err != nil {
			failures = append(failures, err)
		}
	}
	return len(wakes) > 0, errors.Join(failures...)
}

func (r *sourceSupervisor) flush() error {
	wakes, err := r.svc.store.PendingSourceWakes()
	if err != nil {
		return err
	}
	var failures []error
	for _, w := range wakes {
		if r.ctx.Err() != nil {
			return r.ctx.Err()
		}
		adapter := sourceChannelAdapter{provider: w.Provider, host: r.svc.host, store: r.svc.store}
		if err := adapter.emit(r.ctx, w.Event, w.SourceID, w.Revision); err != nil {
			failures = append(failures, err)
			continue
		}
		if err := r.svc.store.FinishSourceWake(w.ID); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (r *sourceSupervisor) connect(ctx context.Context, app string) {
	defer r.wg.Done()
	delay := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := feishuConnect(ctx, app, func(ctx context.Context, bot string, raw []byte) error {
			return r.svc.receiveFeishu(ctx, app, bot, raw)
		})
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			sources, _ := r.svc.store.ListProjectSources(protocol.ProjectID{})
			for _, s := range sources {
				if s.Kind == assistant.SourceKindFeishu && s.FeishuAppID == app && s.Enabled {
					_, _ = r.svc.store.SetProjectSourceError(s.Project, s.ID, err.Error())
				}
			}
		}
		if time.Since(start) > time.Minute {
			delay = time.Second
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		delay = min(2*delay, time.Minute)
	}
}

type feishuIncoming struct {
	Schema string `json:"schema"`
	Header struct {
		App  string `json:"app_id"`
		Type string `json:"event_type"`
		ID   string `json:"event_id"`
	} `json:"header"`
	Event struct {
		Sender struct {
			Type string `json:"sender_type"`
			ID   struct {
				Open string `json:"open_id"`
			} `json:"sender_id"`
		} `json:"sender"`
		Message struct {
			Chat     string `json:"chat_id"`
			ChatType string `json:"chat_type"`
			Thread   string `json:"thread_id"`
			ID       string `json:"message_id"`
			Type     string `json:"message_type"`
			Content  string `json:"content"`
			Mentions []struct {
				Key string `json:"key"`
				ID  struct {
					Open string `json:"open_id"`
				} `json:"id"`
			} `json:"mentions"`
		} `json:"message"`
	} `json:"event"`
}

func (s *BoardService) receiveFeishu(ctx context.Context, app, bot string, raw []byte) error {
	var ev feishuIncoming
	if json.Unmarshal(raw, &ev) != nil || ev.Schema != "2.0" || ev.Header.App != app || ev.Header.Type != "im.message.receive_v1" || ev.Header.ID == "" {
		return nil
	}
	m := ev.Event.Message
	if m.ChatType != "group" || m.ID == "" || ev.Event.Sender.ID.Open == bot {
		return nil
	}
	sources, err := s.store.ListProjectSources(protocol.ProjectID{})
	if err != nil {
		return err
	}
	for _, src := range sources {
		if !src.Enabled || src.Kind != assistant.SourceKindFeishu || src.FeishuAppID != app || src.Target != m.Chat {
			continue
		}
		if err := s.host.CheckProjectAccess(ctx, src.Project, true); err != nil {
			return err
		}
		user, err := s.host.CurrentUser(ctx)
		if err != nil {
			return err
		}
		if !user.Local {
			return permissionDenied("local Feishu source unavailable")
		}
		var content struct {
			Text string `json:"text"`
		}
		if m.Type == "text" {
			_ = json.Unmarshal([]byte(m.Content), &content)
		}
		body := strings.TrimSpace(content.Text)
		mentioned := false
		for _, v := range m.Mentions {
			if v.Key != "" && bot != "" && v.ID.Open == bot && strings.Contains(body, v.Key) {
				body = strings.TrimSpace(strings.ReplaceAll(body, v.Key, ""))
				mentioned = true
			}
		}
		owner := m.Type == "text" && body != "" && mentioned && ev.Event.Sender.Type == "user" && ev.Event.Sender.ID.Open == src.FeishuOwner
		if body == "" {
			body = "Feishu " + compactLine(m.Type, 56) + " message"
		}
		title := truncateUTF8(compactLine(body, 180), 240)
		if !owner {
			body = truncateUTF8(body, 2048)
		}
		event := assistant.SourceReport{SourceID: src.ID, EventID: m.ID, ExternalID: m.ID, Title: title, Body: body}
		now := nowOrWall(s.host)
		receipt, err := s.store.IngestSourceReport(s.host.LocalNodeID(), src, event, owner, now.UnixMilli())
		if err != nil {
			return err
		}
		if receipt.OwnerMessage && owner && receipt.Turn == (protocol.TurnID{}) {
			if now.Sub(time.UnixMilli(receipt.FirstSeenAt)) >= 7*24*time.Hour {
				return errors.New("inspect the original Feishu message before replaying its turn")
			}
			cfg, err := s.store.ReadOwnerDigestConfig()
			if err != nil {
				return err
			}
			input := protocol.DefaultConversationInput()
			input.Text = body
			projects, err := authorizedProjects(ctx, s.host)
			if err != nil {
				return err
			}
			label, ok := projects[src.Project]
			if !ok {
				return permissionDenied("Feishu group project unavailable")
			}
			input.References = []protocol.ConversationReference{{Label: label, Target: protocol.ConversationReferenceTarget{Kind: "project_ref", Data: &src.Project}}}
			sailryCfg := cfg
			sailryCfg.Bot = ""
			key := fmt.Sprintf("assistant:feishu:%x", sha256.Sum256([]byte(src.Binding+"\x00"+m.ID)))
			_, turn, err := queueSailryInput(ctx, s.host, s, sailryCfg, input, native.TurnOrigin{Label: "Feishu"}, key)
			if err != nil {
				return err
			}
			if err := s.store.RecordSourceTurn(src, event.EventID, turn); err != nil {
				return err
			}
		}
		if src.Cursor.LastError != "" {
			_, _ = s.store.SetProjectSourceError(src.Project, src.ID, "")
		}
		return nil
	}
	return nil
}
