package assistantnode

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
)

type feishuDriver struct{}

func newFeishuDriver() imDriver { return feishuDriver{} }

func feishuChannelAPI(c *imConnection) feishuAPICall {
	return func(ctx context.Context, method, path, token string, input, out any) error {
		headers := map[string]string{"Content-Type": "application/json"}
		if token != "" {
			headers["Authorization"] = "Bearer " + token
		}
		var raw json.RawMessage
		if err := c.JSON(ctx, method, feishuAPI+path, headers, input, &raw); err != nil {
			return err
		}
		return parseFeishuResponse(raw, out)
	}
}

func (feishuDriver) Run(ctx context.Context, c *imConnection) error {
	app, secret := c.Config["app_id"], c.Config["app_secret"]
	call := feishuChannelAPI(c)
	return openFeishuStream(ctx, app, secret, call, c.Dial, c.Connected, func(ctx context.Context, bot string, raw []byte) error {
		target, msg, ok := feishuChannelMessage(app, bot, raw)
		if !ok || !c.HasTarget(target) {
			return nil
		}
		// A directory lookup enriches the sender when the bot has contact access.
		// A tenant can also use the member name and avatar saved on the binding.
		lookup, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		defer cancel()
		token, err := feishuAccessToken(lookup, app, secret, call)
		if err == nil {
			var profile struct {
				Data struct {
					User struct {
						Name   string `json:"name"`
						Avatar struct {
							URL string `json:"avatar_72"`
						} `json:"avatar"`
					} `json:"user"`
				} `json:"data"`
			}
			if call(lookup, "GET", "/open-apis/contact/v3/users/"+url.PathEscape(msg.SenderID)+"?user_id_type=open_id", token, nil, &profile) == nil {
				msg.Name = assistant.TruncateUTF8Bytes(compactLine(profile.Data.User.Name, 128), 128)
				if assistant.ValidSenderAvatar(profile.Data.User.Avatar.URL) {
					msg.AvatarURL = profile.Data.User.Avatar.URL
				}
			}
		}
		return c.Receive(ctx, target, msg)
	})
}

func feishuChannelMessage(app, bot string, raw []byte) (string, imMessage, bool) {
	var ev feishuIncoming
	if json.Unmarshal(raw, &ev) != nil || ev.Schema != "2.0" || ev.Header.App != app || ev.Header.Type != "im.message.receive_v1" || ev.Header.ID == "" {
		return "", imMessage{}, false
	}
	m, sender := ev.Event.Message, ev.Event.Sender
	if m.Chat == "" || m.ID == "" || m.Type != "text" || sender.Type != "user" || sender.ID.Open == "" || sender.ID.Open == bot {
		return "", imMessage{}, false
	}
	var content struct {
		Text string `json:"text"`
	}
	if json.Unmarshal([]byte(m.Content), &content) != nil {
		return "", imMessage{}, false
	}
	direct := m.ChatType == "p2p"
	mentioned := false
	for _, mention := range m.Mentions {
		if mention.Key != "" && bot != "" && mention.ID.Open == bot && strings.Contains(content.Text, mention.Key) {
			mentioned = true
			content.Text = strings.ReplaceAll(content.Text, mention.Key, "")
		}
	}
	body := strings.TrimSpace(content.Text)
	if body == "" || !direct && (m.ChatType != "group" || !mentioned) {
		return "", imMessage{}, false
	}
	// Feishu may deliver the same message again under another event ID.
	return m.Chat, imMessage{EventID: m.ID, MessageID: m.ID, ReplyTo: m.ID, ThreadID: m.Thread, SenderID: sender.ID.Open, Text: body, Mentioned: mentioned, Direct: direct}, true
}

func (feishuDriver) Send(ctx context.Context, c *imConnection, source assistant.ProjectSource, e assistant.SourceEffect) (string, error) {
	original := e.ReplyTo
	if original == "" {
		original = e.ExternalID
	}
	text := imDeliveryText(e)
	if original == "" || text == "" {
		return "", errors.New("Feishu reply requires the original message and text")
	}
	call := feishuChannelAPI(c)
	token, err := feishuAccessToken(ctx, c.Config["app_id"], c.Config["app_secret"], call)
	if err != nil {
		return "", err
	}
	content, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		return "", err
	}
	payload := map[string]any{"msg_type": "text", "content": string(content), "reply_in_thread": e.ThreadID != "", "uuid": e.ID[:min(50, len(e.ID))]}
	var sent struct {
		Data struct {
			ID string `json:"message_id"`
		} `json:"data"`
	}
	if err := call(ctx, "POST", "/open-apis/im/v1/messages/"+url.PathEscape(original)+"/reply", token, payload, &sent); err != nil {
		return "", err
	}
	if sent.Data.ID == "" {
		return "", errors.New("Feishu omitted the sent message receipt")
	}
	return sent.Data.ID, nil
}
