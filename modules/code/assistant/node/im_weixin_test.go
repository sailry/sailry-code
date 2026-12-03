package assistantnode

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
)

type weixinRoundTrip func(*http.Request) (*http.Response, error)

func (fn weixinRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestWeixinQRLoginAndBaseURLValidation(t *testing.T) {
	pollCount := 0
	client := &http.Client{Transport: weixinRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("iLink-App-Id") != weixinAppID || r.Header.Get("X-WECHAT-UIN") == "" {
			t.Errorf("missing WeChat iLink headers: %v", r.Header)
		}
		switch r.URL.Path {
		case "/ilink/bot/get_bot_qrcode":
			return chatFixtureResponse(`{"qrcode":"qrc_123","qrcode_img_content":"https://liteapp.weixin.qq.com/q/abc"}`)
		case "/ilink/bot/get_qrcode_status":
			pollCount++
			if pollCount == 1 {
				return chatFixtureResponse(`{"status":"wait"}`)
			}
			return chatFixtureResponse(`{"status":"confirmed","bot_token":"tok_secret","ilink_bot_id":"bot@im.bot","ilink_user_id":"user_owner@im.wechat","baseurl":"https://ilinkai.weixin.qq.com"}`)
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
			return nil, nil
		}
	})}

	qrToken, qrURL, err := startWeixinQRLogin(t.Context(), client)
	if err != nil || qrToken != "qrc_123" || qrURL != "https://liteapp.weixin.qq.com/q/abc" {
		t.Fatalf("startWeixinQRLogin = %q, %q, %v", qrToken, qrURL, err)
	}
	status, cfg, err := pollWeixinQRStatus(t.Context(), client, qrToken)
	if err != nil || status != "wait" || cfg != nil {
		t.Fatalf("poll 1 = %q, %+v, %v", status, cfg, err)
	}
	status, cfg, err = pollWeixinQRStatus(t.Context(), client, qrToken)
	if err != nil || status != "confirmed" || cfg["bot_token"] != "tok_secret" || cfg["bot_id"] != "bot@im.bot" || cfg["owner_external_id"] != "user_owner@im.wechat" || cfg["base_url"] != "https://ilinkai.weixin.qq.com" {
		t.Fatalf("poll 2 = %q, %+v, %v", status, cfg, err)
	}
	if _, err := weixinBaseURL("https://evil.example.com"); err == nil {
		t.Fatal("accepted non-weixin base URL")
	}
}

func TestWeixinLongPollReceivesAndRepliesWithContextToken(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var savedCursor string
	var received []imMessage
	var sentPayloads []map[string]any
	pollNum := 0

	client := &http.Client{Transport: weixinRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("AuthorizationType") != "ilink_bot_token" || r.Header.Get("Authorization") != "Bearer tok_1" {
			t.Errorf("unexpected auth headers: %v", r.Header)
		}
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/ilink/bot/getupdates":
			pollNum++
			if pollNum == 1 {
				return chatFixtureResponse(`{"ret":0,"get_updates_buf":"buf_2","msgs":[{"seq":1,"message_id":9001,"from_user_id":"user_a@im.wechat","message_type":1,"context_token":"ctx_tok_99","item_list":[{"type":1,"text_item":{"text":"你好 ClawBot"}}]}]}`)
			}
			cancel()
			return chatFixtureResponse(`{"ret":0,"get_updates_buf":"buf_2","msgs":[]}`)
		case "/ilink/bot/sendmessage":
			var p map[string]any
			_ = json.Unmarshal(body, &p)
			sentPayloads = append(sentPayloads, p)
			return chatFixtureResponse(`{"ret":0}`)
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
			return nil, nil
		}
	})}

	src := assistant.ProjectSource{
		Kind:            assistant.SourceKindChannel,
		Driver:          "weixin",
		TargetRecipient: "team:dev",
		Enabled:         true,
		Config:          map[string]string{"bot_token": "tok_1", "bot_id": "bot@im.bot"},
	}
	connected := 0
	c := &imConnection{
		Driver:     "weixin",
		Config:     src.Config,
		Bindings:   []assistant.ProjectSource{src},
		HTTPClient: client,
		readCursor: func() (string, error) { return savedCursor, nil },
		saveCursor: func(v string) error { savedCursor = v; return nil },
		onConnect:  func() { connected++ },
		OnReceive: func(_ context.Context, target string, msg imMessage) error {
			if target != "user_a@im.wechat" {
				t.Errorf("unexpected target %q", target)
			}
			received = append(received, msg)
			return nil
		},
	}

	drv := newWeixinDriver()
	_ = drv.Run(ctx, c)

	if connected != 1 || len(received) != 1 || received[0].Text != "你好 ClawBot" || !received[0].Direct || received[0].Name != "" || received[0].SenderID != "user_a@im.wechat" {
		t.Fatalf("connected=%d received=%+v", connected, received)
	}
	if !strings.Contains(savedCursor, "buf_2") || !strings.Contains(savedCursor, "ctx_tok_99") {
		t.Fatalf("cursor did not persist buf and context token: %q", savedCursor)
	}

	receipt, err := drv.Send(t.Context(), c, src, assistant.SourceEffect{
		Target:  "user_a@im.wechat",
		Event:   "turn_reply",
		Summary: "收到，马上处理。",
	})
	if err != nil || receipt == "" || len(sentPayloads) != 1 {
		t.Fatalf("Send = %q, %v, payloads=%+v", receipt, err, sentPayloads)
	}
	msgObj := sentPayloads[0]["msg"].(map[string]any)
	if msgObj["to_user_id"] != "user_a@im.wechat" || msgObj["context_token"] != "ctx_tok_99" {
		t.Fatalf("sendmessage payload missing target or context_token: %+v", msgObj)
	}
}

func TestWeixinLongPollTimeoutAndTransientRetryStayConnected(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	pollNum := 0
	client := &http.Client{Transport: weixinRoundTrip(func(r *http.Request) (*http.Response, error) {
		pollNum++
		switch pollNum {
		case 1:
			// First poll times out cleanly on idle long-poll: should mark connected and continue.
			return nil, context.DeadlineExceeded
		case 2:
			// Single transient network glitch while connected: should retry in-place without disconnecting.
			return nil, errors.New("temporary reset")
		case 3:
			// Recovery succeeds.
			return chatFixtureResponse(`{"ret":0,"get_updates_buf":"buf_3","msgs":[]}`)
		default:
			// Session expired (-14) should disconnect immediately.
			return chatFixtureResponse(`{"ret":-14}`)
		}
	})}

	connected, disconnected := 0, 0
	c := &imConnection{
		Driver:       "weixin",
		Config:       map[string]string{"bot_token": "tok_1"},
		HTTPClient:   client,
		readCursor:   func() (string, error) { return "", nil },
		saveCursor:   func(string) error { return nil },
		onConnect:    func() { connected++ },
		onDisconnect: func() { disconnected++ },
	}
	err := newWeixinDriver().Run(ctx, c)
	if err == nil || !strings.Contains(err.Error(), "session expired") {
		t.Fatalf("Run err = %v, want session expired", err)
	}
	if pollNum != 4 || connected != 1 || disconnected != 1 {
		t.Fatalf("pollNum=%d connected=%d disconnected=%d, want 4, 1, 1", pollNum, connected, disconnected)
	}
}
