package assistantnode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
)

// A driver owns the provider session and translates its events and replies.
// Code retains the binding, authorization, conversation history and delivery receipt.
type imDriver interface {
	Run(context.Context, *imConnection) error
	Send(context.Context, *imConnection, assistant.ProjectSource, assistant.SourceEffect) (string, error)
}

type imMessage struct {
	EventID, MessageID, SenderID, Name, AvatarURL, Text, ThreadID, ReplyTo string
	Mentioned, Direct, OpaqueSenderID                                      bool
}

var errIMNotConnected = errors.New("channel has no authenticated connection")

type imConnection struct {
	Driver       string
	Config       map[string]string
	Bindings     []assistant.ProjectSource
	HTTPClient   *http.Client
	DialSocket   func(context.Context, string) (*websocket.Conn, error)
	OnReceive    func(context.Context, string, imMessage) error
	onConnect    func()
	onDisconnect func()
	onBotName    func(string)
	readCursor   func() (string, error)
	saveCursor   func(string) error
}

func (c *imConnection) HasTarget(target string) bool {
	for _, binding := range c.Bindings {
		if binding.Target == "" || binding.Target == target {
			return true
		}
	}
	return false
}

func effectiveIMTarget(source assistant.ProjectSource, e assistant.SourceEffect) string {
	if source.Target != "" {
		return source.Target
	}
	return e.Target
}

func (c *imConnection) Connected() {
	if c.onConnect != nil {
		c.onConnect()
	}
}

func (c *imConnection) Disconnected() {
	if c.onDisconnect != nil {
		c.onDisconnect()
	}
}

func (c *imConnection) SetBotName(name string) {
	if c.onBotName == nil {
		return
	}
	name = strings.TrimSpace(compactLine(name, 128))
	if name != "" {
		c.onBotName(name)
	}
}

func (c *imConnection) Receive(ctx context.Context, target string, message imMessage) error {
	if c.OnReceive == nil {
		return errors.New("channel receiver is unavailable")
	}
	return c.OnReceive(ctx, target, message)
}

func (c *imConnection) Cursor() (string, error)       { return c.readCursor() }
func (c *imConnection) SaveCursor(value string) error { return c.saveCursor(value) }

var imHTTPHosts = map[string][]string{
	"feishu": {"open.feishu.cn"}, "dingtalk": {"api.dingtalk.com"}, "telegram": {"api.telegram.org"},
	"discord": {"discord.com"}, "slack": {"slack.com"}, "wecom": {"qyapi.weixin.qq.com"},
	"weixin": {".weixin.qq.com"},
}
var imSocketHosts = map[string][]string{
	"feishu": {".feishu.cn", ".larksuite.com"}, "dingtalk": {".dingtalk.com"},
	"discord": {".discord.gg"}, "slack": {".slack.com", ".slack-msgs.com"}, "wecom": {"openws.work.weixin.qq.com"},
}

func imEndpoint(rawURL, scheme string, allowed []string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != scheme || u.User != nil || u.Fragment != "" || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, name := range allowed {
		if host == name || strings.HasPrefix(name, ".") && strings.HasSuffix(host, name) {
			return true
		}
	}
	return false
}

func (c *imConnection) JSON(ctx context.Context, method, address string, headers map[string]string, input, out any) error {
	if !imEndpoint(address, "https", imHTTPHosts[c.Driver]) {
		return errors.New("invalid channel API endpoint")
	}
	var body io.Reader
	if input != nil {
		b, err := json.Marshal(input)
		if err != nil {
			return errors.New("invalid channel request")
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return errors.New("invalid channel request")
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	client := http.Client{Timeout: 45 * time.Second}
	if c.HTTPClient != nil {
		client = *c.HTTPClient
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("channel API connection failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("channel API returned HTTP %d", resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	const limit = 2 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(raw) > limit || json.Unmarshal(raw, out) != nil {
		return errors.New("invalid channel API response")
	}
	return nil
}

func (c *imConnection) Dial(ctx context.Context, address string) (*websocket.Conn, error) {
	if !imEndpoint(address, "wss", imSocketHosts[c.Driver]) {
		return nil, errors.New("invalid channel socket endpoint")
	}
	if c.DialSocket != nil {
		return c.DialSocket(ctx, address)
	}
	dialer := *websocket.DefaultDialer
	dialer.HandshakeTimeout = 15 * time.Second
	conn, resp, err := dialer.DialContext(ctx, address, nil)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		return nil, errors.New("channel socket handshake failed")
	}
	conn.SetReadLimit(2 << 20)
	return conn, nil
}

func imDeliveryText(effect assistant.SourceEffect) string {
	if effect.Event == "turn_reply" {
		return formatIMPlainText(effect.Summary, nil)
	}
	text := effect.Title
	if effect.Event != "" {
		text += " (" + effect.Event + ")"
	}
	if detail := strings.TrimSpace(effect.Detail); detail != "" {
		text += "\n" + detail
	} else if effect.Summary != "" {
		text += "\n" + effect.Summary
	}
	return formatIMPlainText(text, nil)
}
