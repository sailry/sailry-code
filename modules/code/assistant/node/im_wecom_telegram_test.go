package assistantnode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
)

func TestWeComSocketRoutesAndAcknowledgesMessages(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	peers, dial := chatFixtureSocket(t)
	source := assistant.ProjectSource{Target: "room"}
	messages := make(chan imMessage, 4)
	c := &imConnection{Driver: "wecom", Config: map[string]string{"bot_id": "robot", "secret": "fixture-secret"}, Bindings: []assistant.ProjectSource{source, {Target: "owner"}}, DialSocket: dial,
		OnReceive: func(_ context.Context, target string, m imMessage) error {
			if target != "room" && target != "owner" {
				return fmt.Errorf("unexpected target %s", target)
			}
			messages <- m
			return nil
		}}
	d := newWeComDriver()
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx, c) }()
	ws := chatPeer(t, peers, done)
	auth := readChatFixture(t, ws)
	id := auth["headers"].(map[string]any)["req_id"].(string)
	if auth["cmd"] != "aibot_subscribe" || auth["body"].(map[string]any)["secret"] != "fixture-secret" {
		t.Fatal("invalid subscribe frame")
	}
	writeChatFixture(t, ws, fmt.Sprintf(`{"headers":{"req_id":%q},"errcode":0}`, id))
	for _, target := range []string{"unbound", "room", "room"} {
		writeChatFixture(t, ws, fmt.Sprintf(`{"cmd":"aibot_msg_callback","headers":{"req_id":"callback"},"body":{"msgid":"message-1","aibotid":"robot","chatid":%q,"chattype":"group","msgtype":"text","from":{"userid":"owner"},"text":{"content":"check"}}}`, target))
	}
	writeChatFixture(t, ws, `{"cmd":"aibot_msg_callback","headers":{"req_id":"dm-req"},"body":{"msgid":"message-2","aibotid":"robot","chattype":"single","msgtype":"text","from":{"userid":"owner"},"text":{"content":"direct"}}}`)
	for i := range 3 {
		select {
		case m := <-messages:
			if m.SenderID != "owner" || m.Direct != (i == 2) || m.Mentioned != (i != 2) || (i != 2 && (m.MessageID != "message-1" || m.ReplyTo != "message-1")) {
				t.Fatalf("message %d: %+v", i, m)
			}
		case <-ctx.Done():
			t.Fatal("message missing")
		}
	}
	type deliveryResult struct {
		receipt string
		err     error
	}
	for _, tc := range []struct {
		event, external, want string
		code                  int
	}{
		{"turn_reply", "message-1", "aibot_respond_msg", 0},
		{"turn_reply", "old-message", "aibot_send_msg", 0},
		{"accepted", "message-1", "aibot_send_msg", 404},
	} {
		result := make(chan deliveryResult, 1)
		go func() {
			receipt, err := d.Send(ctx, c, source, assistant.SourceEffect{Event: tc.event, ExternalID: tc.external, ReplyTo: tc.external, Summary: "group reply", Title: "Work"})
			result <- deliveryResult{receipt, err}
		}()
		post := readChatFixture(t, ws)
		rid := post["headers"].(map[string]any)["req_id"].(string)
		body := post["body"].(map[string]any)
		if post["cmd"] != tc.want || rid == "" {
			t.Fatal(post)
		}
		if tc.want == "aibot_respond_msg" && (rid != "callback" || body["stream"].(map[string]any)["finish"] != true) {
			t.Fatal(post)
		}
		if tc.want == "aibot_send_msg" && (body["chatid"] != "room" || body["markdown"] == nil) {
			t.Fatal(post)
		}
		writeChatFixture(t, ws, fmt.Sprintf(`{"headers":{"req_id":%q},"errcode":%d}`, rid, tc.code))
		res := <-result
		if (res.err != nil) != (tc.code != 0) || (res.err == nil && res.receipt != rid) {
			t.Fatalf("delivery: %+v", res)
		}
	}
	// A socket close after the write leaves an uncertain delivery. No second
	// message should be sent on the same connection to compensate.
	failed := make(chan error, 1)
	go func() {
		_, err := d.Send(ctx, c, source, assistant.SourceEffect{Event: "turn_reply", ExternalID: "message-1", Summary: "again"})
		failed <- err
	}()
	readChatFixture(t, ws)
	_ = ws.Close()
	if err := <-failed; err == nil {
		t.Fatal("lost acknowledgement counted as success")
	}
	if err := <-done; err == nil {
		t.Fatal("disconnection was not reported")
	}
}

func TestTelegramPollingRecoveryAndThreadReply(t *testing.T) {
	const token = "42:fixture_TG"
	var cursor string
	var offsets []int64
	var messages []imMessage
	var sendCount int
	source := assistant.ProjectSource{Target: "-55"}
	c := &imConnection{Driver: "telegram", Config: map[string]string{"bot_token": token}, Bindings: []assistant.ProjectSource{source},
		readCursor: func() (string, error) { return cursor, nil }, saveCursor: func(value string) error { cursor = value; return nil },
		OnReceive: func(_ context.Context, target string, m imMessage) error {
			if target != source.Target {
				return fmt.Errorf("unexpected target %s", target)
			}
			messages = append(messages, m)
			return nil
		}}
	c.HTTPClient = &http.Client{Transport: chatHTTPFixture(func(r *http.Request) (*http.Response, error) {
		if r.Method != "POST" || r.URL.Host != "api.telegram.org" {
			return nil, errors.New("invalid Telegram request")
		}
		switch strings.TrimPrefix(r.URL.Path, "/bot"+token+"/") {
		case "getMe":
			return chatFixtureResponse(`{"ok":true,"result":{"id":42,"is_bot":true,"username":"ourbot"}}`)
		case "getUpdates":
			var query struct {
				Offset  int64
				Timeout int
			}
			if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
				return nil, err
			}
			if query.Timeout <= 0 {
				return nil, errors.New("expected long polling")
			}
			offsets = append(offsets, query.Offset)
			if len(offsets) == 1 {
				return chatFixtureResponse(`{"ok":true,"result":[{"update_id":50,"message":{"message_id":24,"message_thread_id":12,"chat":{"id":-55,"type":"supergroup"},"from":{"id":99,"first_name":"Kai"},"text":"🙂 @ourbot","entities":[{"type":"mention","offset":3,"length":7}],"reply_to_message":{"message_id":9,"from":{"id":15}}}},{"update_id":51,"message":{"message_id":25,"chat":{"id":800,"type":"private"},"from":{"id":99},"text":"unknown target"}}]}`)
			}
			return nil, errors.New("unavailable upstream " + r.URL.String())
		case "sendMessage":
			var body struct {
				Chat   int64 `json:"chat_id"`
				Thread int64 `json:"message_thread_id"`
				Text   string
				Reply  struct {
					ID int64 `json:"message_id"`
				} `json:"reply_parameters"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				return nil, err
			}
			if body.Chat != -55 || body.Thread != 12 || body.Reply.ID != 24 || body.Text != "finished" {
				return nil, fmt.Errorf("wrong outgoing Telegram route %+v", body)
			}
			sendCount++
			return chatFixtureResponse(`{"ok":true,"result":{"message_id":60,"chat":{"id":-55}}}`)
		default:
			return nil, errors.New("unexpected operation")
		}
	})}
	d := newTelegramDriver()
	for range 2 {
		err := d.Run(t.Context(), c)
		if err == nil || strings.Contains(err.Error(), token) {
			t.Fatalf("transport error: %v", err)
		}
	}
	if len(messages) != 1 || len(offsets) != 3 || offsets[0] != 0 || offsets[1] != 52 || offsets[2] != 52 || cursor == "" {
		t.Fatalf("messages %v, offsets %v", messages, offsets)
	}
	m := messages[0]
	if !m.Mentioned || m.Direct || m.Name != "Kai" || m.EventID != "50" || m.ThreadID != "12" || m.ReplyTo != "24" {
		t.Fatal(m)
	}
	receipt, err := d.Send(t.Context(), c, source, assistant.SourceEffect{Event: "turn_reply", ExternalID: m.MessageID, ReplyTo: m.ReplyTo, ThreadID: m.ThreadID, Summary: "finished"})
	if err != nil || receipt != "60" || sendCount != 1 {
		t.Fatalf("receipt %q, %v", receipt, err)
	}
}

func TestTelegramRejectsOversizedResponseWithoutLeakingCredential(t *testing.T) {
	const token = "42:fixture-do-not-log"
	c := &imConnection{Driver: "telegram", Config: map[string]string{"bot_token": token}, HTTPClient: &http.Client{
		Transport: chatHTTPFixture(func(r *http.Request) (*http.Response, error) {
			return chatFixtureResponse(`{"ok":true,"result":{"first_name":"` + strings.Repeat("x", 2<<20) + `"}}`)
		}),
	}}
	_, err := telegramAPI[telegramUser](t.Context(), c, "getMe", struct{}{})
	if err == nil || strings.Contains(err.Error(), token) {
		t.Fatalf("unexpected result: %v", err)
	}
}

func TestWeComPrefersRecentSessionReplyHandle(t *testing.T) {
	s := &weComSession{}
	s.remember("chat", "msg", "first")
	s.remember("chat", "msg", "redelivered")
	if got := s.replyHandle("chat", "msg"); got != "redelivered" {
		t.Fatal(got)
	}
	if got := s.replyHandle("other-chat", "msg"); got != "" {
		t.Fatal(got)
	}
	for i := range s.routes {
		s.routes[i].seen = time.Now().Add(-2 * time.Minute)
	}
	if got := s.replyHandle("chat", "msg"); got != "" {
		t.Fatal(got)
	}
}
