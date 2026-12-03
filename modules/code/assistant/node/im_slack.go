package assistantnode

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
)

type slackDriver struct{}

func newSlackDriver() imDriver { return &slackDriver{} }

type slackProfile struct {
	Name   string `json:"display_name"`
	Real   string `json:"real_name"`
	Avatar string `json:"image_72"`
}
type slackEnvelope struct {
	ID      string `json:"envelope_id"`
	Type    string `json:"type"`
	Payload struct {
		Type  string
		Team  string `json:"team_id"`
		Event struct {
			Type, Subtype, User, Channel, Text, Ts string
			ChannelType                            string       `json:"channel_type"`
			BotID                                  string       `json:"bot_id"`
			Thread                                 string       `json:"thread_ts"`
			Profile                                slackProfile `json:"user_profile"`
		}
	}
}
type slackAPIResult struct {
	OK      bool `json:"ok"`
	Error   string
	URL     string
	TS      string
	Channel string
	Team    string `json:"team_id"`
	UserID  string `json:"user_id"`
	User    struct{ Profile slackProfile }
}

func callSlack(ctx context.Context, c *imConnection, method, path, token string, in any) (slackAPIResult, error) {
	var out slackAPIResult
	err := c.JSON(ctx, method, "https://slack.com/api/"+path, map[string]string{"Authorization": "Bearer " + token}, in, &out)
	if err != nil {
		return out, err
	}
	if !out.OK {
		return out, fmt.Errorf("Slack API rejected the request (%s)", compactLine(out.Error, 80))
	}
	return out, nil
}

func (d *slackDriver) Run(ctx context.Context, c *imConnection) error {
	botToken := c.Config["bot_token"]
	var me struct {
		OK     bool   `json:"ok"`
		Error  string `json:"error"`
		Team   string `json:"team_id"`
		UserID string `json:"user_id"`
		User   string `json:"user"`
	}
	if err := c.JSON(ctx, http.MethodPost, "https://slack.com/api/auth.test", map[string]string{"Authorization": "Bearer " + botToken}, struct{}{}, &me); err != nil {
		return err
	}
	if !me.OK {
		return fmt.Errorf("Slack API rejected the request (%s)", compactLine(me.Error, 80))
	}
	if me.UserID == "" || me.Team == "" {
		return errors.New("Slack bot identity unavailable")
	}
	c.SetBotName(me.User)
	socket, err := callSlack(ctx, c, http.MethodPost, "apps.connections.open", c.Config["app_token"], struct{}{})
	if err != nil {
		return err
	}
	ws, err := c.Dial(ctx, socket.URL)
	if err != nil {
		return err
	}
	defer ws.Close()
	stop := context.AfterFunc(ctx, func() { _ = ws.Close() })
	defer stop()
	ws.SetReadLimit(2 << 20)
	_ = ws.SetReadDeadline(time.Now().Add(45 * time.Second))
	ws.SetPongHandler(func(string) error {
		return ws.SetReadDeadline(time.Now().Add(45 * time.Second))
	})
	pingCtx, stopPing := context.WithCancel(ctx)
	pingDone := make(chan struct{})
	go func() {
		defer close(pingDone)
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-pingCtx.Done():
				return
			case <-ticker.C:
				if err := ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)); err != nil {
					_ = ws.Close()
					return
				}
			}
		}
	}()
	defer func() { stopPing(); _ = ws.Close(); <-pingDone }()
	for {
		var env slackEnvelope
		if err := ws.ReadJSON(&env); err != nil {
			return err
		}
		_ = ws.SetReadDeadline(time.Now().Add(45 * time.Second))
		if env.Type == "hello" {
			c.Connected()
		}
		if env.Type == "disconnect" {
			return errors.New("Slack requested a new socket")
		}
		if env.ID == "" {
			continue
		}
		if env.Type == "events_api" && env.Payload.Type == "event_callback" && env.Payload.Team == me.Team {
			if err := receiveSlack(ctx, c, env, me.UserID); err != nil {
				return err
			}
		}
		// Slack retries unacknowledged envelopes. Persist admission before acknowledging.
		_ = ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if err := ws.WriteJSON(map[string]string{"envelope_id": env.ID}); err != nil {
			return err
		}
	}
}

func receiveSlack(ctx context.Context, c *imConnection, env slackEnvelope, bot string) error {
	e := env.Payload.Event
	if (e.Type != "message" && e.Type != "app_mention") || e.BotID != "" || e.Subtype != "" || e.User == "" || e.User == bot || !slackTimestamp.MatchString(e.Ts) || !c.HasTarget(e.Channel) {
		return nil
	}
	mention := "<@" + bot + ">"
	text := strings.TrimSpace(strings.ReplaceAll(e.Text, mention, ""))
	if text == "" {
		return nil
	}
	profile := e.Profile
	if profile.Avatar == "" || profile.Name == "" {
		// users:read is optional. Preserve time for the Socket Mode acknowledgement.
		lookup, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
		result, err := callSlack(lookup, c, http.MethodGet, "users.info?user="+url.QueryEscape(e.User), c.Config["bot_token"], nil)
		cancel()
		if err == nil {
			profile = result.User.Profile
		}
	}
	if profile.Name == "" {
		profile.Name = profile.Real
	}
	profile.Name = assistant.TruncateUTF8Bytes(compactLine(profile.Name, 128), 128)
	if !assistant.ValidSenderAvatar(profile.Avatar) {
		profile.Avatar = ""
	}
	thread := e.Thread
	if thread == "" {
		thread = e.Ts
	}
	return c.Receive(ctx, e.Channel, imMessage{EventID: e.Ts, MessageID: e.Ts, SenderID: e.User, Name: profile.Name, AvatarURL: profile.Avatar,
		Text: assistant.TruncateUTF8Bytes(text, 65536), ThreadID: thread, ReplyTo: e.Ts, Mentioned: strings.Contains(e.Text, mention), Direct: e.ChannelType == "im" || strings.HasPrefix(e.Channel, "D")})
}

var slackTimestamp = regexp.MustCompile(`^[0-9]+\.[0-9]+$`)

func (d *slackDriver) Send(ctx context.Context, c *imConnection, s assistant.ProjectSource, e assistant.SourceEffect) (string, error) {
	thread := e.ThreadID
	if thread == "" {
		thread = e.ReplyTo
	}
	if thread == "" {
		thread = e.ExternalID
	}
	if !slackTimestamp.MatchString(thread) {
		return "", errors.New("Slack delivery has no valid thread timestamp")
	}
	text := imDeliveryText(e)
	chars := []rune(text)
	var blocks []map[string]any
	for len(chars) > 0 {
		n := min(len(chars), 2900)
		blocks = append(blocks, map[string]any{"type": "section", "text": map[string]any{"type": "plain_text", "text": string(chars[:n]), "emoji": false}})
		chars = chars[n:]
	}
	target := effectiveIMTarget(s, e)
	if target == "" {
		return "", errors.New("Slack delivery requires a channel")
	}
	body := map[string]any{"channel": target, "thread_ts": thread, "text": text, "blocks": blocks, "mrkdwn": false, "unfurl_links": false, "unfurl_media": false}
	out, err := callSlack(ctx, c, http.MethodPost, "chat.postMessage", c.Config["bot_token"], body)
	if err != nil {
		return "", err
	}
	if out.Channel != target || !slackTimestamp.MatchString(out.TS) {
		return "", errors.New("Slack message receipt unavailable")
	}
	return out.TS, nil
}
