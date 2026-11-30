package assistantnode

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
)

func TestNativeFeishuAuthenticatedStreamAndThreadReply(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	peers, dial := chatFixtureSocket(t)
	const endpoint = "wss://msg-frontier.feishu.cn/ws?service_id=15"
	var got []imMessage
	var ready bool
	cfg := &imConnection{Driver: "feishu", Config: map[string]string{"app_id": "cli_app", "app_secret": "fixture"}, Bindings: []assistant.ProjectSource{{Target: "oc_group"}}, onConnect: func() { ready = true }}
	cfg.DialSocket = func(ctx context.Context, raw string) (*websocket.Conn, error) {
		if raw != endpoint {
			return nil, fmt.Errorf("unexpected endpoint")
		}
		return dial(ctx, raw)
	}
	cfg.OnReceive = func(_ context.Context, target string, m imMessage) error {
		if target != "oc_group" {
			return fmt.Errorf("unexpected chat")
		}
		got = append(got, m)
		return nil
	}
	cfg.HTTPClient = &http.Client{Transport: chatHTTPFixture(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "open.feishu.cn" {
			return nil, fmt.Errorf("wrong Feishu origin")
		}
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal", "/callback/ws/endpoint":
			var b map[string]string
			if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
				return nil, err
			}
			if r.Method != "POST" || r.Header.Get("Authorization") != "" {
				return nil, fmt.Errorf("unexpected authentication metadata")
			}
			if r.URL.Path == "/callback/ws/endpoint" {
				if b["AppID"] != "cli_app" || b["AppSecret"] != "fixture" {
					return nil, fmt.Errorf("invalid stream credentials")
				}
				return chatFixtureResponse(fmt.Sprintf(`{"code":0,"data":{"URL":%q,"ClientConfig":{"PingInterval":120}}}`, endpoint))
			}
			if b["app_id"] != "cli_app" || b["app_secret"] != "fixture" {
				return nil, fmt.Errorf("invalid tenant credentials")
			}
			return chatFixtureResponse(`{"code":0,"tenant_access_token":"tenant-fixture","expire":7200}`)
		}
		if r.Header.Get("Authorization") != "Bearer tenant-fixture" {
			return nil, fmt.Errorf("missing tenant authorization")
		}
		switch r.URL.Path {
		case "/open-apis/bot/v3/info":
			return chatFixtureResponse(`{"code":0,"bot":{"open_id":"ou_bot"}}`)
		case "/open-apis/contact/v3/users/ou_owner":
			return chatFixtureResponse(`{"code":0,"data":{"user":{"name":"Alice","avatar":{"avatar_72":"https://example.org/avatar.png"}}}}`)
		case "/open-apis/im/v1/messages/om_incoming/reply":
			var b struct {
				Kind    string `json:"msg_type"`
				Content string
				Thread  bool `json:"reply_in_thread"`
				UUID    string
			}
			var content struct{ Text string }
			if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
				return nil, err
			}
			if r.Method != "POST" || b.Kind != "text" || !b.Thread || b.UUID != "delivery-1" || json.Unmarshal([]byte(b.Content), &content) != nil || content.Text != "Result" {
				return nil, fmt.Errorf("wrong Feishu reply")
			}
			return chatFixtureResponse(`{"code":0,"data":{"message_id":"om_reply"}}`)
		}
		return nil, fmt.Errorf("unknown API")
	})}
	driver := newFeishuDriver()
	done := make(chan error, 1)
	go func() { done <- driver.Run(ctx, cfg) }()
	peer := chatPeer(t, peers, done)
	event := `{"schema":"2.0","header":{"app_id":"cli_app","event_type":"im.message.receive_v1","event_id":"ev1"},"event":{"sender":{"sender_type":"user","sender_id":{"open_id":"ou_owner"}},"message":{"chat_id":"oc_group","chat_type":"group","message_type":"text","message_id":"om_incoming","thread_id":"omt_topic","content":"{\"text\":\"@_user_1 check\"}","mentions":[{"key":"@_user_1","id":{"open_id":"ou_bot"}}]}}}`
	for i, raw := range []string{event, strings.Replace(event, "ev1", "redelivery", 1), strings.Replace(event, `"sender_type":"user"`, `"sender_type":"app"`, 1), strings.Replace(event, "ou_owner", "ou_bot", 1), strings.Replace(event, "ou_bot", "ou_other", 1), strings.Replace(event, "oc_group", "oc_other", 1)} {
		frame := feishuFrame{number: [4]uint64{uint64(i + 1), 21, 15, 1}, headers: map[string]string{"type": "event"}, payload: []byte(raw)}
		if err := peer.WriteMessage(websocket.BinaryMessage, frame.marshal()); err != nil {
			t.Fatal(err)
		}
		kind, data, err := peer.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		ack, err := parseFeishuFrame(data)
		var result struct{ Code int }
		if kind != websocket.BinaryMessage || err != nil || ack.number != frame.number || json.Unmarshal(ack.payload, &result) != nil || result.Code != 200 {
			t.Fatal("unexpected Feishu acknowledgement")
		}
	}
	cancel()
	<-done
	if !ready || len(got) != 2 || got[0] != got[1] || got[0].ThreadID != "omt_topic" || got[0].ReplyTo != "om_incoming" || got[0].Text != "check" || got[0].SenderID != "ou_owner" || got[0].Name != "Alice" || !got[0].Mentioned {
		t.Fatalf("unexpected Feishu messages: %+v", got)
	}
	id, err := driver.Send(t.Context(), cfg, cfg.Bindings[0], assistant.SourceEffect{ID: "delivery-1", ThreadID: got[0].ThreadID, ReplyTo: got[0].ReplyTo, Event: "turn_reply", Summary: "Result"})
	if err != nil || id != "om_reply" {
		t.Fatalf("Feishu receipt %s: %v", id, err)
	}
}

func TestNativeDingTalkStreamAndSourceConversation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	peers, dial := chatFixtureSocket(t)
	var got []imMessage
	targets := []string{}
	cfg := &imConnection{Driver: "dingtalk", Config: map[string]string{"app_id": "client", "app_secret": "fixture"}, Bindings: []assistant.ProjectSource{{Target: "cid123"}, {Target: "dm:123"}}}
	cfg.DialSocket = func(ctx context.Context, address string) (*websocket.Conn, error) {
		if address != "wss://wss-open-connection.dingtalk.com/connect?ticket=t%2B1" {
			return nil, fmt.Errorf("unexpected ticket or endpoint")
		}
		return dial(ctx, address)
	}
	cfg.OnReceive = func(_ context.Context, target string, m imMessage) error {
		targets = append(targets, target)
		got = append(got, m)
		return nil
	}
	cfg.HTTPClient = &http.Client{Transport: chatHTTPFixture(func(r *http.Request) (*http.Response, error) {
		if r.Method != "POST" || r.URL.Host != "api.dingtalk.com" {
			return nil, fmt.Errorf("wrong DingTalk method or origin")
		}
		var b map[string]any
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			return nil, err
		}
		switch r.URL.Path {
		case "/v1.0/gateway/connections/open":
			topics, ok := b["subscriptions"].([]any)
			if !ok || len(topics) != 1 || topics[0].(map[string]any)["topic"] != dingRobotTopic || b["clientId"] != "client" || b["clientSecret"] != "fixture" {
				return nil, fmt.Errorf("invalid DingTalk subscription")
			}
			return chatFixtureResponse(`{"endpoint":"wss://wss-open-connection.dingtalk.com/connect","ticket":"t+1"}`)
		case "/v1.0/oauth2/accessToken":
			if b["appKey"] != "client" || b["appSecret"] != "fixture" {
				return nil, fmt.Errorf("invalid app credentials")
			}
			return chatFixtureResponse(`{"accessToken":"access-fixture"}`)
		case "/v1.0/robot/oToMessages/batchSend", "/v1.0/robot/groupMessages/send":
			text, _ := b["msgParam"].(string)
			var content struct{ Content string }
			if r.Header.Get("x-acs-dingtalk-access-token") != "access-fixture" || b["robotCode"] != "client" || b["msgKey"] != "sampleText" || json.Unmarshal([]byte(text), &content) != nil || content.Content != "Result" {
				return nil, fmt.Errorf("wrong reply payload")
			}
			if strings.HasSuffix(r.URL.Path, "batchSend") {
				ids, ok := b["userIds"].([]any)
				if !ok || len(ids) != 1 || ids[0] != "123" {
					return nil, fmt.Errorf("wrong direct recipient")
				}
			} else if b["openConversationId"] != "cid123" {
				return nil, fmt.Errorf("wrong group recipient")
			}
			return chatFixtureResponse(`{"processQueryKey":"process-7"}`)
		}
		return nil, fmt.Errorf("unknown API")
	})}
	driver := newDingTalkDriver()
	done := make(chan error, 1)
	go func() { done <- driver.Run(ctx, cfg) }()
	peer := chatPeer(t, peers, done)
	event := `{"robotCode":"client","chatbotUserId":"bot","chatbotCorpId":"corp","conversationId":"cid123","conversationType":"2","senderCorpId":"corp","senderStaffId":"123","senderId":"user","senderNick":"Alice","msgId":"msg1","msgtype":"text","text":{"content":"check"},"isInAtList":true}`
	for i, raw := range []string{event, event, strings.Replace(event, `"2"`, `"1"`, 1), strings.Replace(event, `"user"`, `"bot"`, 1), strings.Replace(event, `"client"`, `"other"`, 1), strings.Replace(event, `true`, `false`, 1)} {
		id := fmt.Sprintf("envelope-%d", i)
		if err := peer.WriteJSON(dingTalkFrame{Type: "CALLBACK", Headers: map[string]string{"topic": dingRobotTopic, "messageId": id}, Data: raw}); err != nil {
			t.Fatal(err)
		}
		ack := readChatFixture(t, peer)
		header, ok := ack["headers"].(map[string]any)
		if !ok || ack["code"] != float64(200) || header["messageId"] != id {
			t.Fatal("invalid DingTalk acknowledgement")
		}
	}
	cancel()
	<-done
	if len(got) != 3 || got[0] != got[1] || got[0].EventID != "msg1" || got[0].SenderID != "123" || !got[0].Mentioned || !got[2].Direct || targets[0] != "cid123" || targets[2] != "dm:123" {
		t.Fatalf("unexpected DingTalk messages: %+v in %v", got, targets)
	}
	for _, src := range cfg.Bindings {
		id, err := driver.Send(t.Context(), cfg, src, assistant.SourceEffect{Event: "turn_reply", Summary: "Result"})
		if err != nil || id != "process-7" {
			t.Fatalf("DingTalk receipt %q: %v", id, err)
		}
	}
}
