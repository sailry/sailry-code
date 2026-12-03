package assistantnode

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
)

const dingAPI = "https://api.dingtalk.com/v1.0"
const dingRobotTopic = "/v1.0/im/bot/messages/get"

type dingTalkDriver struct{}

func newDingTalkDriver() imDriver { return dingTalkDriver{} }

func (dingTalkDriver) Run(ctx context.Context, c *imConnection) error {
	app, secret := c.Config["app_id"], c.Config["app_secret"]
	var discovery struct {
		Endpoint string `json:"endpoint"`
		Ticket   string `json:"ticket"`
	}
	handshake := map[string]any{"clientId": app, "clientSecret": secret, "ua": "Sailry/DingTalkStream", "subscriptions": []map[string]string{{"type": "CALLBACK", "topic": dingRobotTopic}}}
	if err := c.JSON(ctx, "POST", dingAPI+"/gateway/connections/open", map[string]string{"Accept": "application/json"}, handshake, &discovery); err != nil {
		return err
	}
	u, err := url.Parse(discovery.Endpoint)
	if err != nil || discovery.Ticket == "" {
		return errors.New("invalid DingTalk stream discovery response")
	}
	q := u.Query()
	q.Set("ticket", discovery.Ticket)
	u.RawQuery = q.Encode()
	conn, err := c.Dial(ctx, u.String())
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetReadLimit(1 << 20)
	stopClose := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopClose()
	const interval = 45 * time.Second
	deferPing, stopPing := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		tick := time.NewTicker(interval)
		defer tick.Stop()
		for {
			select {
			case <-deferPing.Done():
				return
			case <-tick.C:
				if conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)) != nil {
					_ = conn.Close()
					return
				}
			}
		}
	}()
	defer func() { stopPing(); <-stopped }()
	conn.SetPongHandler(func(string) error { return conn.SetReadDeadline(time.Now().Add(3 * interval)) })
	c.Connected()
	for {
		_ = conn.SetReadDeadline(time.Now().Add(3 * interval))
		kind, raw, err := conn.ReadMessage()
		if err != nil {
			return errors.New("DingTalk stream disconnected")
		}
		if kind != websocket.TextMessage {
			continue
		}
		var f dingTalkFrame
		if json.Unmarshal(raw, &f) != nil {
			return errors.New("invalid DingTalk stream envelope")
		}
		topic := f.Headers["topic"]
		var ack any
		switch {
		case f.Type == "SYSTEM" && (topic == "ping" || topic == "disconnect"):
			ack = dingTalkACK(f.Headers, f.Data)
		case f.Type == "CALLBACK" && topic == dingRobotTopic && f.Headers["messageId"] != "":
			target, msg := dingTalkMessage(app, f.Data)
			if target != "" && c.HasTarget(target) {
				if err := c.Receive(ctx, target, msg); err != nil {
					return err
				}
			}
			// A callback is acknowledged after the report is durable. Stream can
			// redeliver with a new envelope ID but preserves the robot message ID.
			ack = dingTalkACK(map[string]string{"contentType": "application/json", "messageId": f.Headers["messageId"]}, `{"success":true}`)
		default:
			continue
		}
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if err := conn.WriteJSON(ack); err != nil {
			return errors.New("DingTalk stream acknowledgement failed")
		}
		if f.Type == "SYSTEM" && topic == "disconnect" {
			return errors.New("DingTalk requested reconnection")
		}
	}
}

type dingTalkFrame struct {
	Type    string            `json:"type"`
	Headers map[string]string `json:"headers"`
	Data    string            `json:"data"`
}

func dingTalkACK(headers map[string]string, data string) any {
	return map[string]any{"code": 200, "message": "OK", "headers": headers, "data": data}
}

func dingTalkMessage(app, raw string) (string, imMessage) {
	var m struct {
		RobotCode        string `json:"robotCode"`
		ChatbotID        string `json:"chatbotUserId"`
		ChatbotCorp      string `json:"chatbotCorpId"`
		ConversationID   string `json:"conversationId"`
		ConversationType string `json:"conversationType"`
		SenderCorp       string `json:"senderCorpId"`
		StaffID          string `json:"senderStaffId"`
		SenderID         string `json:"senderId"`
		Name             string `json:"senderNick"`
		MessageID        string `json:"msgId"`
		Type             string `json:"msgtype"`
		Text             struct {
			Content string `json:"content"`
		} `json:"text"`
		InAtList bool `json:"isInAtList"`
		AtUsers  []struct {
			ID string `json:"dingtalkId"`
		} `json:"atUsers"`
	}
	if json.Unmarshal([]byte(raw), &m) != nil || m.RobotCode != app || m.MessageID == "" || m.SenderID == "" || m.SenderID == m.ChatbotID || m.Type != "text" {
		return "", imMessage{}
	}
	direct := m.ConversationType == "1"
	mentioned := m.InAtList
	for _, a := range m.AtUsers {
		if m.ChatbotID != "" && a.ID == m.ChatbotID {
			mentioned = true
		}
	}
	body := strings.TrimSpace(m.Text.Content)
	if body == "" || !direct && (m.ConversationType != "2" || !mentioned) {
		return "", imMessage{}
	}
	// Staff IDs are scoped to the sender's enterprise. An external group
	// participant is identified by the platform-issued DingTalk ID instead.
	internal := m.ChatbotCorp != "" && m.SenderCorp == m.ChatbotCorp && m.StaffID != ""
	sender := m.SenderID
	if internal {
		sender = m.StaffID
	}
	target := m.ConversationID
	if direct {
		if !internal {
			return "", imMessage{}
		}
		target = "dm:" + m.StaffID
	}
	return target, imMessage{EventID: m.MessageID, MessageID: m.MessageID, ReplyTo: m.MessageID, SenderID: sender, Name: assistant.TruncateUTF8Bytes(compactLine(m.Name, 128), 128), Text: body, Mentioned: mentioned, Direct: direct}
}

func (dingTalkDriver) Send(ctx context.Context, c *imConnection, source assistant.ProjectSource, e assistant.SourceEffect) (string, error) {
	content := imDeliveryText(e)
	target := effectiveIMTarget(source, e)
	if content == "" || target == "" {
		return "", errors.New("DingTalk delivery requires a target and text")
	}
	var token struct {
		Token string `json:"accessToken"`
	}
	app := c.Config["app_id"]
	if err := c.JSON(ctx, "POST", dingAPI+"/oauth2/accessToken", nil, map[string]string{"appKey": app, "appSecret": c.Config["app_secret"]}, &token); err != nil {
		return "", err
	}
	if token.Token == "" {
		return "", errors.New("DingTalk access token is unavailable")
	}
	param, err := json.Marshal(map[string]string{"content": content})
	if err != nil {
		return "", err
	}
	path := "/robot/groupMessages/send"
	input := map[string]any{"robotCode": app, "msgKey": "sampleText", "msgParam": string(param)}
	if user, direct := strings.CutPrefix(target, "dm:"); direct {
		if user == "" {
			return "", errors.New("missing DingTalk direct recipient")
		}
		path = "/robot/oToMessages/batchSend"
		input["userIds"] = []string{user}
	} else {
		input["openConversationId"] = target
	}
	var sent struct {
		Key     string   `json:"processQueryKey"`
		Invalid []string `json:"invalidStaffIdList"`
		Limited []string `json:"flowControlledStaffIdList"`
	}
	if err := c.JSON(ctx, "POST", dingAPI+path, map[string]string{"x-acs-dingtalk-access-token": token.Token}, input, &sent); err != nil {
		return "", err
	}
	if sent.Key == "" || len(sent.Invalid) > 0 || len(sent.Limited) > 0 {
		return "", errors.New("DingTalk did not confirm the message")
	}
	return sent.Key, nil
}
