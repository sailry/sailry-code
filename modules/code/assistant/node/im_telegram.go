package assistantnode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
)

type telegramDriver struct{}

func newTelegramDriver() imDriver { return telegramDriver{} }

var telegramToken = regexp.MustCompile(`^[1-9][0-9]*:[A-Za-z0-9_-]+$`)

type telegramUser struct {
	ID              int64    `json:"id"`
	FirstName       string   `json:"first_name"`
	LastName        string   `json:"last_name"`
	Username        string   `json:"username"`
	ActiveUsernames []string `json:"active_usernames"`
	Bot             bool     `json:"is_bot"`
}
type telegramEntity struct {
	Type   string       `json:"type"`
	Offset int          `json:"offset"`
	Length int          `json:"length"`
	User   telegramUser `json:"user"`
}
type telegramMessage struct {
	ID     int64 `json:"message_id"`
	Thread int64 `json:"message_thread_id"`
	Reply  *struct {
		ID   int64        `json:"message_id"`
		From telegramUser `json:"from"`
	} `json:"reply_to_message"`
	Chat struct {
		ID   int64  `json:"id"`
		Type string `json:"type"`
	} `json:"chat"`
	From       telegramUser     `json:"from"`
	SenderChat *struct{}        `json:"sender_chat"`
	Text       string           `json:"text"`
	Entities   []telegramEntity `json:"entities"`
}
type telegramUpdate struct {
	ID      int64            `json:"update_id"`
	Message *telegramMessage `json:"message"`
}

func telegramAPI[T any](ctx context.Context, c *imConnection, method string, input any) (T, error) {
	var result struct {
		OK   bool `json:"ok"`
		Code int  `json:"error_code"`
		Data T    `json:"result"`
	}
	token := c.Config["bot_token"]
	if !telegramToken.MatchString(token) {
		return result.Data, errors.New("invalid Telegram bot token")
	}
	err := c.JSON(ctx, http.MethodPost, "https://api.telegram.org/bot"+token+"/"+method, nil, input, &result)
	if err != nil {
		if ctx.Err() != nil {
			return result.Data, ctx.Err()
		}
		// Transport errors can contain the full URL, whose path includes the bot token.
		return result.Data, fmt.Errorf("Telegram %s request failed", method)
	}
	if !result.OK {
		return result.Data, fmt.Errorf("Telegram %s rejected the request (%d)", method, result.Code)
	}
	return result.Data, nil
}

// Telegram entity ranges are in UTF-16 code units, even for JSON encoded as UTF-8.
func telegramAddressed(m *telegramMessage, me telegramUser) bool {
	if m.Reply != nil && m.Reply.From.ID == me.ID {
		return true
	}
	if len(m.Entities) == 0 {
		return false
	}
	units := utf16.Encode([]rune(m.Text))
	for _, e := range m.Entities {
		if e.Offset < 0 || e.Offset > len(units) || e.Length <= 0 || e.Length > len(units)-e.Offset {
			continue
		}
		if e.Type == "text_mention" && e.User.ID == me.ID {
			return true
		}
		if e.Type != "mention" && e.Type != "bot_command" {
			continue
		}
		text := string(utf16.Decode(units[e.Offset : e.Offset+e.Length]))
		if e.Type == "bot_command" {
			_, text, _ = strings.Cut(text, "@")
		} else {
			text = strings.TrimPrefix(text, "@")
		}
		if text != "" && (strings.EqualFold(text, me.Username) || slices.ContainsFunc(me.ActiveUsernames, func(name string) bool { return strings.EqualFold(name, text) })) {
			return true
		}
	}
	return false
}

func telegramReceive(ctx context.Context, c *imConnection, update telegramUpdate, me telegramUser) error {
	m := update.Message
	if m == nil || m.ID <= 0 || m.From.ID <= 0 || m.From.Bot || m.SenderChat != nil || strings.TrimSpace(m.Text) == "" || m.Chat.ID == 0 {
		return nil
	}
	target := strconv.FormatInt(m.Chat.ID, 10)
	if !c.HasTarget(target) {
		return nil
	}
	if m.Chat.Type != "private" && m.Chat.Type != "group" && m.Chat.Type != "supergroup" {
		return nil
	}
	name := strings.TrimSpace(m.From.FirstName + " " + m.From.LastName)
	if name == "" {
		name = m.From.Username
	}
	msg := imMessage{EventID: strconv.FormatInt(update.ID, 10), MessageID: strconv.FormatInt(m.ID, 10), SenderID: strconv.FormatInt(m.From.ID, 10), Name: assistant.TruncateUTF8Bytes(compactLine(name, 128), 128), Text: m.Text, Direct: m.Chat.Type == "private", Mentioned: telegramAddressed(m, me)}
	if m.Thread > 0 {
		msg.ThreadID = strconv.FormatInt(m.Thread, 10)
	}
	msg.ReplyTo = msg.MessageID
	return c.Receive(ctx, target, msg)
}

type telegramCursor struct {
	Offset int64 `json:"offset"`
	At     int64 `json:"at"`
}

func (telegramDriver) Run(ctx context.Context, c *imConnection) error {
	me, err := telegramAPI[telegramUser](ctx, c, "getMe", struct{}{})
	if err != nil {
		return err
	}
	prefix, _, _ := strings.Cut(c.Config["bot_token"], ":")
	if !me.Bot || me.ID <= 0 || strconv.FormatInt(me.ID, 10) != prefix {
		return errors.New("unexpected Telegram bot identity")
	}
	if name := strings.TrimSpace(me.FirstName); name != "" {
		c.SetBotName(name)
	} else {
		c.SetBotName(me.Username)
	}
	saved, err := c.Cursor()
	if err != nil {
		return err
	}
	var cursor telegramCursor
	if saved != "" && (json.Unmarshal([]byte(saved), &cursor) != nil || cursor.Offset < 0 || cursor.At <= 0) {
		return errors.New("invalid Telegram update cursor")
	}
	ready := false
	for ctx.Err() == nil {
		// After a week of inactivity the platform chooses a random update ID again.
		if time.Since(time.Unix(cursor.At, 0)) >= 7*24*time.Hour {
			cursor.Offset = 0
		}
		updates, err := telegramAPI[[]telegramUpdate](ctx, c, "getUpdates", map[string]any{"offset": cursor.Offset, "timeout": 10, "limit": 50, "allowed_updates": []string{"message"}})
		if err != nil {
			return err
		}
		if updates == nil {
			return errors.New("invalid Telegram update batch")
		}
		if !ready {
			c.Connected()
			ready = true
		}
		if len(updates) == 0 {
			continue
		}
		for _, u := range updates {
			if u.ID < 0 {
				return errors.New("invalid Telegram update ID")
			}
			if err := telegramReceive(ctx, c, u, me); err != nil {
				return err
			}
			cursor.Offset = max(cursor.Offset, u.ID+1)
		}
		cursor.At = time.Now().Unix()
		raw, _ := json.Marshal(cursor)
		if err := c.SaveCursor(string(raw)); err != nil {
			return err
		}
	}
	return ctx.Err()
}
func (telegramDriver) Send(ctx context.Context, c *imConnection, s assistant.ProjectSource, e assistant.SourceEffect) (string, error) {
	text := []rune(strings.TrimSpace(imDeliveryText(e)))
	if len(text) == 0 {
		return "", errors.New("empty Telegram delivery")
	}
	chat, err := strconv.ParseInt(effectiveIMTarget(s, e), 10, 64)
	if err != nil || chat == 0 {
		return "", errors.New("invalid Telegram chat ID")
	}
	data := map[string]any{"chat_id": chat, "text": string(text[:min(len(text), 4096)])}
	if id, err := strconv.ParseInt(e.ThreadID, 10, 64); err == nil && id > 0 {
		data["message_thread_id"] = id
	}
	reply := e.ExternalID
	if reply == "" {
		reply = e.ReplyTo
	}
	if id, err := strconv.ParseInt(reply, 10, 64); err == nil && id > 0 {
		data["reply_parameters"] = map[string]any{"message_id": id, "allow_sending_without_reply": true}
	}
	// Apply emphasis without interpreting user or model text as Markdown markup.
	if e.Event != "turn_reply" {
		first, _, _ := strings.Cut(data["text"].(string), "\n")
		length := len(utf16.Encode([]rune(first)))
		if length > 0 {
			data["entities"] = []map[string]any{{"type": "bold", "offset": 0, "length": length}}
		}
	}
	sent, err := telegramAPI[telegramMessage](ctx, c, "sendMessage", data)
	if err != nil {
		return "", err
	}
	if sent.ID <= 0 || sent.Chat.ID != chat {
		return "", errors.New("invalid Telegram delivery receipt")
	}
	return strconv.FormatInt(sent.ID, 10), nil
}
