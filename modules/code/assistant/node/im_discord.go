package assistantnode

import (
	"context"
	"encoding/json"
	"errors"

	"math/rand/v2"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
)

// The gateway state is owned by Run across reconnects. Send uses only the
// immutable binding and HTTP transport and may run while a socket is active.
type discordDriver struct {
	session, resume, bot string
	seq                  *int64
	parents              map[string]string
}

func newDiscordDriver() imDriver { return &discordDriver{} }

type discordFrame struct {
	Op int
	D  json.RawMessage
	S  *int64
	T  string
}

type discordChannel struct {
	ID     string
	Type   int
	Parent string `json:"parent_id"`
}
type discordUser struct {
	ID       string
	Bot      bool
	Username string
	Name     string `json:"global_name"`
	Avatar   string
}
type discordMessage struct {
	ID, Content string
	Type        int
	Guild       string `json:"guild_id"`
	Channel     string `json:"channel_id"`
	Webhook     string `json:"webhook_id"`
	Author      discordUser
	Member      struct{ Nick string }
	Mentions    []struct{ ID string }
}

var discordSnowflake = regexp.MustCompile(`^[0-9]{1,20}$`)
var discordAvatar = regexp.MustCompile(`^(a_)?[0-9a-f]+$`)

func callDiscord(ctx context.Context, c *imConnection, method, path string, in, out any) error {
	return c.JSON(ctx, method, "https://discord.com/api/v10"+path, map[string]string{"Authorization": "Bot " + c.Config["bot_token"]}, in, out)
}

func (d *discordDriver) Run(ctx context.Context, c *imConnection) error {
	base := d.resume
	if base == "" {
		var gate struct{ URL string }
		if err := callDiscord(ctx, c, http.MethodGet, "/gateway/bot", nil, &gate); err != nil {
			return err
		}
		base = gate.URL
	}
	ws, err := c.Dial(ctx, strings.TrimRight(base, "/")+"/?v=10&encoding=json")
	if err != nil {
		d.resume = ""
		return err
	}
	ws.SetReadLimit(2 << 20)
	live, cancel := context.WithCancel(ctx)
	type result struct {
		frame discordFrame
		err   error
	}
	frames := make(chan result)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			var f discordFrame
			err := ws.ReadJSON(&f)
			select {
			case frames <- result{f, err}:
			case <-live.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	defer func() { cancel(); ws.Close(); <-done }()
	write := func(op int, data any) error {
		_ = ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return ws.WriteJSON(map[string]any{"op": op, "d": data})
	}
	tick := time.NewTimer(15 * time.Second)
	defer tick.Stop()
	var interval time.Duration
	waiting := false
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			if interval == 0 {
				return errors.New("Discord did not send Hello")
			}
			if waiting {
				return errors.New("Discord heartbeat acknowledgement missing")
			}
			if err := write(1, d.seq); err != nil {
				return err
			}
			waiting = true
			tick.Reset(interval)
		case result := <-frames:
			if result.err != nil {
				if websocket.IsCloseError(result.err, 4004, 4007, 4009, 4010, 4011, 4012, 4013, 4014) {
					d.reset()
				}
				return result.err
			}
			f := result.frame
			switch f.Op {
			case 10:
				var hello struct {
					Interval int `json:"heartbeat_interval"`
				}
				if json.Unmarshal(f.D, &hello) != nil || hello.Interval < 1 || hello.Interval > 600000 {
					return errors.New("invalid Discord heartbeat interval")
				}
				interval = time.Duration(hello.Interval) * time.Millisecond
				tick.Reset(time.Duration(rand.Int64N(int64(interval))))
				token := c.Config["bot_token"]
				if d.session != "" && d.seq != nil {
					err = write(6, map[string]any{"token": token, "session_id": d.session, "seq": d.seq})
				} else {
					// GUILDS, GUILD_MESSAGES, DIRECT_MESSAGES and MESSAGE_CONTENT.
					err = write(2, map[string]any{"token": token, "intents": 1 | 512 | 4096 | 32768, "properties": map[string]string{"os": "sailry", "browser": "sailry", "device": "sailry"}})
				}
				if err != nil {
					return err
				}
			case 11:
				waiting = false
			case 1:
				if err := write(1, d.seq); err != nil {
					return err
				}
				waiting = true
				if interval > 0 {
					tick.Reset(interval)
				}
			case 7:
				return errors.New("Discord requested a reconnect")
			case 9:
				var resumable bool
				if json.Unmarshal(f.D, &resumable) != nil || !resumable {
					d.reset()
				}
				return errors.New("Discord gateway session invalidated")
			case 0:
				if err := d.dispatch(ctx, c, f); err != nil {
					return err
				}
				if f.S != nil {
					d.seq = f.S
				}
			}
		}
	}
}

func (d *discordDriver) reset() { *d = discordDriver{} }
func (d *discordDriver) remember(c *imConnection, ch discordChannel) {
	if !discordSnowflake.MatchString(ch.ID) {
		return
	}
	if c.HasTarget(ch.Parent) && (ch.Type == 10 || ch.Type == 11 || ch.Type == 12) {
		if d.parents == nil || len(d.parents) > 2048 {
			d.parents = map[string]string{}
		}
		d.parents[ch.ID] = ch.Parent
	} else {
		delete(d.parents, ch.ID)
	}
}

func (d *discordDriver) dispatch(ctx context.Context, c *imConnection, f discordFrame) error {
	switch f.T {
	case "READY":
		var r struct {
			Session string `json:"session_id"`
			Resume  string `json:"resume_gateway_url"`
			User    discordUser
		}
		if json.Unmarshal(f.D, &r) != nil || !discordSnowflake.MatchString(r.User.ID) || !r.User.Bot || r.Session == "" || !strings.HasPrefix(r.Resume, "wss://") {
			return errors.New("invalid Discord Ready event")
		}
		d.bot, d.resume, d.session = r.User.ID, r.Resume, r.Session
		if name := strings.TrimSpace(r.User.Name); name != "" {
			c.SetBotName(name)
		} else {
			c.SetBotName(r.User.Username)
		}
		c.Connected()
	case "RESUMED":
		c.Connected()
	case "GUILD_CREATE", "THREAD_LIST_SYNC":
		var group struct{ Threads []discordChannel }
		if err := json.Unmarshal(f.D, &group); err != nil {
			return err
		}
		for _, ch := range group.Threads {
			d.remember(c, ch)
		}
	case "THREAD_CREATE", "THREAD_UPDATE", "THREAD_DELETE":
		var ch discordChannel
		if err := json.Unmarshal(f.D, &ch); err != nil {
			return err
		}
		if f.T == "THREAD_DELETE" {
			delete(d.parents, ch.ID)
		} else {
			d.remember(c, ch)
		}
	case "MESSAGE_CREATE":
		var m discordMessage
		if err := json.Unmarshal(f.D, &m); err != nil {
			return err
		}
		if d.session == "" || (m.Type != 0 && m.Type != 19) || m.Author.Bot || m.Author.ID == d.bot || m.Webhook != "" ||
			!discordSnowflake.MatchString(m.Author.ID) || !discordSnowflake.MatchString(m.Channel) || !discordSnowflake.MatchString(m.ID) {
			return nil
		}
		parent := d.parents[m.Channel]
		if !c.HasTarget(m.Channel) && parent == "" {
			return nil
		}
		text := strings.NewReplacer("<@"+d.bot+">", "", "<@!"+d.bot+">", "").Replace(m.Content)
		if text = strings.TrimSpace(text); text == "" {
			return nil
		}
		msg := imMessage{EventID: m.ID, MessageID: m.ID, SenderID: m.Author.ID, Name: m.Member.Nick, Text: text, ThreadID: m.Channel, ReplyTo: m.ID, Direct: m.Guild == ""}
		if msg.Name == "" {
			msg.Name = m.Author.Name
		}
		if msg.Name == "" {
			msg.Name = m.Author.Username
		}
		msg.Name = assistant.TruncateUTF8Bytes(compactLine(msg.Name, 128), 128)
		msg.Text = assistant.TruncateUTF8Bytes(msg.Text, 65536)
		if discordAvatar.MatchString(m.Author.Avatar) {
			avatar := "https://cdn.discordapp.com/avatars/" + m.Author.ID + "/" + m.Author.Avatar + ".png"
			if assistant.ValidSenderAvatar(avatar) {
				msg.AvatarURL = avatar
			}
		}
		for _, mention := range m.Mentions {
			if mention.ID == d.bot {
				msg.Mentioned = true
				break
			}
		}
		if c.HasTarget(m.Channel) {
			if err := c.Receive(ctx, m.Channel, msg); err != nil {
				return err
			}
		}
		if parent != "" && c.HasTarget(parent) {
			return c.Receive(ctx, parent, msg)
		}
	}
	return nil
}

func (d *discordDriver) Send(ctx context.Context, c *imConnection, s assistant.ProjectSource, e assistant.SourceEffect) (string, error) {
	channel, reply := e.ThreadID, e.ReplyTo
	if channel == "" {
		channel = effectiveIMTarget(s, e)
	}
	if reply == "" {
		reply = e.ExternalID
	}
	if !discordSnowflake.MatchString(channel) || !discordSnowflake.MatchString(reply) {
		return "", errors.New("Discord message reference unavailable")
	}
	if s.Target != "" && channel != s.Target {
		var ch discordChannel
		if err := callDiscord(ctx, c, http.MethodGet, "/channels/"+channel, nil, &ch); err != nil {
			return "", err
		}
		if ch.ID != channel || ch.Parent != s.Target || (ch.Type != 10 && ch.Type != 11 && ch.Type != 12) {
			return "", errors.New("Discord thread is outside this binding")
		}
	}
	var embeds []map[string]string
	chars := []rune(imDeliveryText(e))
	for len(chars) > 0 {
		n := min(len(chars), 4000)
		embeds = append(embeds, map[string]string{"description": string(chars[:n])})
		chars = chars[n:]
	}
	var sent struct {
		ID      string
		Channel string `json:"channel_id"`
	}
	body := map[string]any{"embeds": embeds, "allowed_mentions": map[string]any{"parse": []string{}, "replied_user": false},
		"message_reference": map[string]any{"message_id": reply, "channel_id": channel, "fail_if_not_exists": false}, "nonce": e.ID[:min(len(e.ID), 25)], "enforce_nonce": true}
	if err := callDiscord(ctx, c, http.MethodPost, "/channels/"+channel+"/messages", body, &sent); err != nil {
		return "", err
	}
	if !discordSnowflake.MatchString(sent.ID) || sent.Channel != channel {
		return "", errors.New("Discord message receipt unavailable")
	}
	return sent.ID, nil
}
