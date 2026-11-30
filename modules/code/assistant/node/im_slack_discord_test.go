package assistantnode

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
)

type chatHTTPFixture func(*http.Request) (*http.Response, error)

func (f chatHTTPFixture) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func chatFixtureResponse(body string) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func chatFixtureSocket(t *testing.T) (chan *websocket.Conn, func(context.Context, string) (*websocket.Conn, error)) {
	t.Helper()
	peers := make(chan *websocket.Conn, 1)
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		peers <- conn
	}))
	t.Cleanup(srv.Close)
	return peers, func(ctx context.Context, _ string) (*websocket.Conn, error) {
		conn, _, err := websocket.DefaultDialer.DialContext(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
		return conn, err
	}
}
func chatPeer(t *testing.T, peers chan *websocket.Conn, done chan error) *websocket.Conn {
	t.Helper()
	select {
	case ws := <-peers:
		ws.SetReadDeadline(time.Now().Add(4 * time.Second))
		t.Cleanup(func() { ws.Close() })
		return ws
	case err := <-done:
		t.Fatalf("gateway setup: %v", err)
	case <-time.After(4 * time.Second):
		t.Fatal("gateway did not connect")
	}
	return nil
}
func writeChatFixture(t *testing.T, ws *websocket.Conn, raw string) {
	t.Helper()
	if err := ws.WriteMessage(websocket.TextMessage, []byte(raw)); err != nil {
		t.Fatal(err)
	}
}
func readChatFixture(t *testing.T, ws *websocket.Conn) map[string]any {
	t.Helper()
	var p map[string]any
	if err := ws.ReadJSON(&p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSlackSocketRoutesAndReplies(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	peers, dial := chatFixtureSocket(t)
	var messages []imMessage
	ready := 0
	c := &imConnection{Driver: "slack", Config: map[string]string{"app_token": "socket-fixture", "bot_token": "bot-fixture"}, Bindings: []assistant.ProjectSource{{Target: "C1"}, {Target: "D1"}}, DialSocket: dial, onConnect: func() { ready++ },
		OnReceive: func(_ context.Context, target string, m imMessage) error {
			if target != "C1" && target != "D1" {
				return fmt.Errorf("unbound Slack route %s", target)
			}
			messages = append(messages, m)
			return nil
		}}
	c.HTTPClient = &http.Client{Transport: chatHTTPFixture(func(r *http.Request) (*http.Response, error) {
		want := "Bearer bot-fixture"
		if r.URL.Path == "/api/apps.connections.open" {
			want = "Bearer socket-fixture"
		}
		if r.Header.Get("Authorization") != want || r.URL.Host != "slack.com" {
			return nil, fmt.Errorf("wrong Slack credential or origin")
		}
		switch r.URL.Path {
		case "/api/auth.test":
			return chatFixtureResponse(`{"ok":true,"user_id":"U42","team_id":"T1"}`)
		case "/api/apps.connections.open":
			return chatFixtureResponse(`{"ok":true,"url":"wss://wss-primary.slack.com/link"}`)
		case "/api/users.info":
			if r.URL.Query().Get("user") != "U1" || r.Method != "GET" {
				return nil, fmt.Errorf("invalid Slack profile request")
			}
			return chatFixtureResponse(`{"ok":true,"user":{"profile":{"display_name":"Riley","image_72":"https://avatars.slack-edge.com/riley.png"}}}`)
		case "/api/chat.postMessage":
			var b struct {
				Channel string
				Thread  string `json:"thread_ts"`
				Text    string
				Blocks  []struct{ Text struct{ Type, Text string } }
			}
			if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
				return nil, err
			}
			if b.Channel != "C1" || b.Thread != "123.001" || b.Text != "Result" || len(b.Blocks) != 1 || b.Blocks[0].Text.Type != "plain_text" {
				return nil, fmt.Errorf("invalid Slack post: %+v", b)
			}
			return chatFixtureResponse(`{"ok":true,"channel":"C1","ts":"126.001"}`)
		}
		return nil, fmt.Errorf("unexpected Slack call: %s", r.URL.Path)
	})}
	driver := newSlackDriver()
	done := make(chan error, 1)
	go func() { done <- driver.Run(ctx, c) }()
	ws := chatPeer(t, peers, done)
	writeChatFixture(t, ws, `{"type":"hello"}`)
	for i, e := range []string{
		`{"type":"message","channel":"C1","user":"U1","text":"<@U42> review","ts":"124.001","thread_ts":"123.001"}`,
		`{"type":"message","channel":"C2","user":"U1","text":"other","ts":"124.002"}`,
		`{"type":"message","channel":"C1","user":"U42","text":"self","ts":"124.003"}`,
		`{"type":"message","channel":"D1","channel_type":"im","user":"U1","text":"Direct","ts":"124.004"}`,
	} {
		writeChatFixture(t, ws, fmt.Sprintf(`{"type":"events_api","envelope_id":"env%d","payload":{"type":"event_callback","team_id":"T1","event":%s}}`, i, e))
		if got := readChatFixture(t, ws)["envelope_id"]; got != fmt.Sprintf("env%d", i) {
			t.Fatal(got)
		}
	}
	writeChatFixture(t, ws, `{"type":"disconnect","reason":"refresh_requested"}`)
	if err := <-done; err == nil {
		t.Fatal("disconnect did not request a new socket")
	}
	if ready != 1 || len(messages) != 2 || !messages[0].Mentioned || messages[0].Text != "review" || messages[0].ThreadID != "123.001" || messages[0].ReplyTo != "124.001" || messages[0].EventID != "124.001" || messages[0].Name != "Riley" || messages[0].AvatarURL == "" || !messages[1].Direct {
		t.Fatalf("ready=%d messages=%+v", ready, messages)
	}
	id, err := driver.Send(ctx, c, c.Bindings[0], assistant.SourceEffect{Event: "turn_reply", Summary: "Result", ThreadID: "123.001", ReplyTo: "124.001"})
	if err != nil || id != "126.001" {
		t.Fatalf("Slack receipt=%q err=%v", id, err)
	}
}

func TestDiscordGatewayResumesAndRepliesToThreads(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	peers, dial := chatFixtureSocket(t)
	var addresses []string
	var messages []imMessage
	ready := 0
	c := &imConnection{Driver: "discord", Config: map[string]string{"bot_token": "fixture"}, Bindings: []assistant.ProjectSource{{Target: "100"}, {Target: "999"}},
		DialSocket: func(ctx context.Context, address string) (*websocket.Conn, error) {
			addresses = append(addresses, address)
			return dial(ctx, address)
		}, onConnect: func() { ready++ },
		OnReceive: func(_ context.Context, target string, m imMessage) error {
			if target != "100" && target != "999" {
				return fmt.Errorf("wrong Discord binding: %s", target)
			}
			messages = append(messages, m)
			return nil
		}}
	c.HTTPClient = &http.Client{Transport: chatHTTPFixture(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bot fixture" || r.URL.Host != "discord.com" {
			return nil, fmt.Errorf("wrong Discord credential or origin")
		}
		switch r.URL.Path {
		case "/api/v10/gateway/bot":
			return chatFixtureResponse(`{"url":"wss://gateway.discord.gg"}`)
		case "/api/v10/channels/110":
			return chatFixtureResponse(`{"id":"110","type":11,"parent_id":"100"}`)
		case "/api/v10/channels/120":
			return chatFixtureResponse(`{"id":"120","type":11,"parent_id":"300"}`)
		case "/api/v10/channels/110/messages":
			var b struct {
				Reference struct {
					Message string `json:"message_id"`
					Channel string `json:"channel_id"`
				} `json:"message_reference"`
				Embeds  []struct{ Description string }
				Nonce   string
				Enforce bool                     `json:"enforce_nonce"`
				Allowed struct{ Parse []string } `json:"allowed_mentions"`
			}
			if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
				return nil, err
			}
			if b.Reference.Message != "51" || b.Reference.Channel != "110" || b.Nonce != "effect" || !b.Enforce || len(b.Embeds) != 1 || b.Embeds[0].Description != "Result" || b.Allowed.Parse == nil || len(b.Allowed.Parse) != 0 {
				return nil, fmt.Errorf("invalid Discord post: %+v", b)
			}
			return chatFixtureResponse(`{"id":"59","channel_id":"110"}`)
		}
		return nil, fmt.Errorf("unexpected Discord call %s", r.URL.Path)
	})}
	driver := newDiscordDriver()
	done := make(chan error, 1)
	run := func() *websocket.Conn { go func() { done <- driver.Run(ctx, c) }(); return chatPeer(t, peers, done) }
	ws := run()
	// Server requests a heartbeat explicitly; tolerate the jittered initial one.
	receive := func(ws *websocket.Conn, op int) map[string]any {
		t.Helper()
		for {
			result := readChatFixture(t, ws)
			v := int(result["op"].(float64))
			if v == op {
				return result
			}
			if v != 1 {
				t.Fatalf("unexpected opcode %d", v)
			}
			writeChatFixture(t, ws, `{"op":11}`)
		}
	}
	writeChatFixture(t, ws, `{"op":10,"d":{"heartbeat_interval":45000}}`)
	if identify := receive(ws, 2)["d"].(map[string]any); identify["token"] != "fixture" || int(identify["intents"].(float64))&32768 == 0 {
		t.Fatal("invalid Discord Identify")
	}
	writeChatFixture(t, ws, `{"op":0,"s":1,"t":"READY","d":{"session_id":"one","resume_gateway_url":"wss://resume.discord.gg","user":{"id":"41","bot":true}}}`)
	writeChatFixture(t, ws, `{"op":0,"s":2,"t":"GUILD_CREATE","d":{"threads":[{"id":"110","type":11,"parent_id":"100"}]}}`)
	writeChatFixture(t, ws, `{"op":0,"s":3,"t":"MESSAGE_CREATE","d":{"id":"51","guild_id":"8","channel_id":"110","type":0,"author":{"id":"42","global_name":"Riley","avatar":"a_abcdef"},"mentions":[{"id":"41"}],"content":"<@41> review"}}`)
	writeChatFixture(t, ws, `{"op":0,"s":4,"t":"MESSAGE_CREATE","d":{"id":"52","channel_id":"100","type":0,"author":{"id":"41","bot":true},"content":"self"}}`)
	writeChatFixture(t, ws, `{"op":0,"s":5,"t":"MESSAGE_CREATE","d":{"id":"53","channel_id":"999","type":0,"author":{"id":"42"},"content":"DM"}}`)
	writeChatFixture(t, ws, `{"op":1,"d":null}`)
	if beat := receive(ws, 1); beat["d"] != float64(5) {
		t.Errorf("heartbeat=%v", beat)
	}
	writeChatFixture(t, ws, `{"op":11}`)
	writeChatFixture(t, ws, `{"op":7}`)
	if err := <-done; err == nil {
		t.Fatal("expected reconnect")
	}
	ws = run()
	writeChatFixture(t, ws, `{"op":10,"d":{"heartbeat_interval":45000}}`)
	if resume := receive(ws, 6)["d"].(map[string]any); resume["seq"] != float64(5) || resume["session_id"] != "one" {
		t.Fatalf("resume=%v", resume)
	}
	writeChatFixture(t, ws, `{"op":0,"s":6,"t":"RESUMED","d":{}}`)
	writeChatFixture(t, ws, `{"op":9,"d":false}`)
	if err := <-done; err == nil {
		t.Fatal("invalidated session remained active")
	}
	if ready != 2 || len(addresses) != 2 || !strings.Contains(addresses[1], "resume.discord.gg") || len(messages) != 2 || !messages[0].Mentioned || messages[0].EventID != "51" || messages[0].Text != "review" || messages[0].ThreadID != "110" || messages[0].AvatarURL == "" || !messages[1].Direct {
		t.Fatalf("ready=%d urls=%v messages=%+v", ready, addresses, messages)
	}
	e := assistant.SourceEffect{ID: "effect", Event: "turn_reply", Summary: "Result", ThreadID: "110", ReplyTo: "51"}
	if got, err := driver.Send(ctx, c, c.Bindings[0], e); err != nil || got != "59" {
		t.Fatalf("receipt=%q err=%v", got, err)
	}
	e.ThreadID = "120"
	if _, err := driver.Send(ctx, c, c.Bindings[0], e); err == nil {
		t.Fatal("wrote to a foreign thread")
	}
}
