package assistantnode

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
)

// Each bot has one authenticated socket. It receives callbacks and acknowledgements
// for concurrent replies on that same connection.
type weComDriver struct {
	mu      sync.Mutex
	session *weComSession
}

func newWeComDriver() imDriver { return &weComDriver{} }

type weComReplyRoute struct {
	chat, message, request string
	seen                   time.Time
}
type weComSession struct {
	routesMu sync.Mutex
	// Callback handles belong to the current socket. Retain the most recent
	// messages for an immediate passive reply; older deliveries use chatid.
	routes  [128]weComReplyRoute
	next    int
	socket  *websocket.Conn
	writes  sync.Mutex
	pending sync.Map // request ID -> chan int
	closed  chan struct{}
}
type weComIncoming struct {
	Command string `json:"cmd"`
	Headers struct {
		ID string `json:"req_id"`
	} `json:"headers"`
	Code *int `json:"errcode"`
	Body struct {
		ID       string `json:"msgid"`
		Bot      string `json:"aibotid"`
		Chat     string `json:"chatid"`
		ChatType string `json:"chattype"`
		Type     string `json:"msgtype"`
		From     struct {
			ID string `json:"userid"`
		} `json:"from"`
		Text struct {
			Content string `json:"content"`
		} `json:"text"`
		Event struct {
			Type string `json:"eventtype"`
		} `json:"event"`
	} `json:"body"`
}

func (s *weComSession) remember(chat, message, request string) {
	if request == "" || len(request) > 256 || len(message) > 128 {
		return
	}
	s.routesMu.Lock()
	defer s.routesMu.Unlock()
	s.routes[s.next] = weComReplyRoute{chat: chat, message: message, request: request, seen: time.Now()}
	s.next = (s.next + 1) % len(s.routes)
}

func (s *weComSession) replyHandle(chat, message string) string {
	s.routesMu.Lock()
	defer s.routesMu.Unlock()
	for i := 0; i < len(s.routes); i++ {
		r := s.routes[(s.next+len(s.routes)-1-i)%len(s.routes)]
		if r.chat == chat && r.message == message && time.Since(r.seen) < time.Minute {
			return r.request
		}
	}
	return ""
}

func (s *weComSession) write(cmd, id string, body any) error {
	s.writes.Lock()
	defer s.writes.Unlock()
	_ = s.socket.SetWriteDeadline(time.Now().Add(5 * time.Second))
	frame := map[string]any{"cmd": cmd, "headers": map[string]string{"req_id": id}}
	if body != nil {
		frame["body"] = body
	}
	return s.socket.WriteJSON(frame)
}
func (s *weComSession) request(ctx context.Context, cmd, id string, body any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	ack := make(chan int, 1)
	if _, loaded := s.pending.LoadOrStore(id, ack); loaded {
		return errors.New("WeCom request is already awaiting acknowledgement")
	}
	defer s.pending.Delete(id)
	if err := s.write(cmd, id, body); err != nil {
		return errors.New("WeCom socket write failed")
	}
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	var code int
	select {
	case code = <-ack:
	case <-s.closed:
		// The reader may have received the acknowledgement immediately before disconnection.
		select {
		case code = <-ack:
		default:
			return errors.New("WeCom disconnected before acknowledgement")
		}
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return errors.New("WeCom acknowledgement timed out")
	}
	if code != 0 {
		return fmt.Errorf("WeCom rejected %s (%d)", cmd, code)
	}
	return nil
}
func (s *weComSession) heartbeat(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.closed:
			return
		case <-ticker.C:
			if err := s.request(ctx, "ping", "ping."+rand.Text(), nil); err != nil {
				_ = s.socket.Close()
				return
			}
		}
	}
}
func (d *weComDriver) Run(ctx context.Context, c *imConnection) error {
	bot, secret := c.Config["bot_id"], c.Config["secret"]
	if bot == "" || secret == "" {
		return errors.New("WeCom bot ID and secret are required")
	}
	conn, err := c.Dial(ctx, "wss://openws.work.weixin.qq.com")
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	conn.SetReadLimit(2 << 20)
	s := &weComSession{socket: conn, closed: make(chan struct{})}
	req := "subscribe." + rand.Text()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	if err := s.write("aibot_subscribe", req, map[string]string{"bot_id": bot, "secret": secret}); err != nil {
		return errors.New("WeCom subscribe request failed")
	}
	var auth weComIncoming
	if err := conn.ReadJSON(&auth); err != nil || auth.Command != "" || auth.Headers.ID != req || auth.Code == nil || *auth.Code != 0 {
		return errors.New("WeCom subscription was not acknowledged")
	}
	_ = conn.SetReadDeadline(time.Time{})
	d.mu.Lock()
	d.session = s
	d.mu.Unlock()
	done := make(chan struct{})
	go func() { defer close(done); s.heartbeat(ctx) }()
	defer func() {
		c.Disconnected()
		d.mu.Lock()
		if d.session == s {
			d.session = nil
		}
		d.mu.Unlock()
		close(s.closed)
		_ = conn.Close()
		<-done
	}()
	c.Connected()
	for {
		var f weComIncoming
		if err := conn.ReadJSON(&f); err != nil {
			return errors.New("WeCom socket disconnected")
		}
		switch f.Command {
		case "":
			if f.Code != nil {
				if output, ok := s.pending.Load(f.Headers.ID); ok {
					select {
					case output.(chan int) <- *f.Code:
					default:
					}
				}
			}
		case "aibot_event_callback":
			if f.Body.Event.Type == "disconnected_event" {
				return errors.New("WeCom replaced this socket")
			}
		case "aibot_msg_callback":
			if err := s.receiveWeCom(ctx, c, bot, f); err != nil {
				return err
			}
		}
	}
}
func (s *weComSession) receiveWeCom(ctx context.Context, c *imConnection, bot string, f weComIncoming) error {
	m := f.Body
	if m.Bot != bot || m.Type != "text" || m.ID == "" || m.From.ID == "" || strings.TrimSpace(m.Text.Content) == "" {
		return nil
	}
	direct := m.ChatType == "single"
	target := m.Chat
	if direct {
		target = m.From.ID
	} else if m.ChatType != "group" {
		return nil
	}
	if target == "" || !c.HasTarget(target) {
		return nil
	}
	// A replay can have a new req_id. Keep the durable message unchanged.
	s.remember(target, m.ID, f.Headers.ID)
	return c.Receive(ctx, target, imMessage{EventID: m.ID, MessageID: m.ID, SenderID: m.From.ID, Text: m.Text.Content, ReplyTo: m.ID, Direct: direct, Mentioned: !direct})
}
func (d *weComDriver) Send(ctx context.Context, c *imConnection, source assistant.ProjectSource, e assistant.SourceEffect) (string, error) {
	d.mu.Lock()
	s := d.session
	d.mu.Unlock()
	if s == nil {
		return "", errIMNotConnected
	}
	text := strings.TrimSpace(imDeliveryText(e))
	target := effectiveIMTarget(source, e)
	if text == "" || target == "" {
		return "", errors.New("missing WeCom destination or text")
	}
	sendDirect := func() (string, error) {
		id := "send." + rand.Text()
		body := map[string]any{"chatid": target, "msgtype": "markdown", "markdown": map[string]string{"content": assistant.TruncateUTF8Bytes(text, 2048)}}
		if err := s.request(ctx, "aibot_send_msg", id, body); err != nil {
			return "", err
		}
		return id, nil
	}
	if request := s.replyHandle(target, e.ExternalID); e.Event == "turn_reply" && request != "" {
		body := map[string]any{"msgtype": "stream", "stream": map[string]any{"id": "reply." + rand.Text(), "content": assistant.TruncateUTF8Bytes(text, 20480), "finish": true}}
		if err := s.request(ctx, "aibot_respond_msg", request, body); err == nil {
			return request, nil
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return sendDirect()
	}
	return sendDirect()
}
