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
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"google.golang.org/protobuf/encoding/protowire"
)

const feishuAPI = "https://open.feishu.cn"

func feishuJSON(ctx context.Context, method, path, token string, input, out any) error {
	var body io.Reader
	if input != nil {
		raw, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, feishuAPI+path, body)
	if err != nil {
		return errors.New("invalid Feishu request")
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("Feishu API connection failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("Feishu API returned HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return errors.New("Feishu API response unavailable")
	}
	return parseFeishuResponse(raw, out)
}

func parseFeishuResponse(raw []byte, out any) error {
	var status struct {
		Code *int `json:"code"`
	}
	if json.Unmarshal(raw, &status) != nil || status.Code == nil || *status.Code != 0 || json.Unmarshal(raw, out) != nil {
		return errors.New("Feishu rejected the application or returned an invalid response")
	}
	return nil
}

type feishuFrame struct {
	number  [4]uint64
	headers map[string]string
	payload []byte
}

// Feishu's pbbp2 protocol uses required varint fields 1–4, repeated key/value
// headers at 5, and event/ack payload bytes at 8.
func parseFeishuFrame(raw []byte) (feishuFrame, error) {
	f := feishuFrame{headers: map[string]string{}}
	var seen uint8
	for len(raw) > 0 {
		num, typ, n := protowire.ConsumeTag(raw)
		if n < 0 {
			return f, errors.New("invalid Feishu frame")
		}
		raw = raw[n:]
		size := protowire.ConsumeFieldValue(num, typ, raw)
		if size < 0 {
			return f, errors.New("invalid Feishu field")
		}
		switch {
		case num >= 1 && num <= 4 && typ == protowire.VarintType:
			v, _ := protowire.ConsumeVarint(raw)
			f.number[num-1] = v
			seen |= 1 << (num - 1)
		case num == 5 && typ == protowire.BytesType:
			h, _ := protowire.ConsumeBytes(raw)
			var kv [2]string
			for len(h) > 0 {
				i, t, j := protowire.ConsumeTag(h)
				if j < 0 {
					return f, errors.New("invalid Feishu header")
				}
				h = h[j:]
				k := protowire.ConsumeFieldValue(i, t, h)
				if k < 0 {
					return f, errors.New("invalid Feishu header")
				}
				if i >= 1 && i <= 2 && t == protowire.BytesType {
					b, _ := protowire.ConsumeBytes(h)
					kv[i-1] = string(b)
				}
				h = h[k:]
			}
			f.headers[kv[0]] = kv[1]
		case num == 8 && typ == protowire.BytesType:
			f.payload, _ = protowire.ConsumeBytes(raw)
		}
		raw = raw[size:]
	}
	if seen != 15 {
		return f, errors.New("incomplete Feishu frame")
	}
	return f, nil
}

func (f feishuFrame) marshal() []byte {
	var raw []byte
	for i, v := range f.number {
		raw = protowire.AppendTag(raw, protowire.Number(i+1), protowire.VarintType)
		raw = protowire.AppendVarint(raw, v)
	}
	for k, v := range f.headers {
		h := protowire.AppendTag(nil, 1, protowire.BytesType)
		h = protowire.AppendString(h, k)
		h = protowire.AppendTag(h, 2, protowire.BytesType)
		h = protowire.AppendString(h, v)
		raw = protowire.AppendTag(raw, 5, protowire.BytesType)
		raw = protowire.AppendBytes(raw, h)
	}
	if len(f.payload) > 0 {
		raw = protowire.AppendTag(raw, 8, protowire.BytesType)
		raw = protowire.AppendBytes(raw, f.payload)
	}
	return raw
}

type feishuFragments struct {
	pieces [][]byte
	size   int
	until  time.Time
}
type feishuParts map[string]*feishuFragments

func (parts feishuParts) assemble(f feishuFrame, now time.Time) ([]byte, error) {
	sum, err := strconv.Atoi(f.headers["sum"])
	if f.headers["sum"] == "" {
		sum, err = 1, nil
	}
	if err != nil || sum < 1 || sum > 32 {
		return nil, errors.New("invalid Feishu fragment count")
	}
	if sum == 1 {
		return f.payload, nil
	}
	index, err := strconv.Atoi(f.headers["seq"])
	key := f.headers["message_id"]
	if err != nil || index < 0 || index >= sum || key == "" {
		return nil, errors.New("invalid Feishu fragment")
	}
	for id, p := range parts {
		if now.After(p.until) {
			delete(parts, id)
		}
	}
	p := parts[key]
	if p == nil {
		if len(parts) >= 8 {
			return nil, errors.New("too many incomplete Feishu messages")
		}
		p = &feishuFragments{pieces: make([][]byte, sum), until: now.Add(time.Minute)}
		parts[key] = p
	}
	if len(p.pieces) != sum {
		return nil, errors.New("inconsistent Feishu fragments")
	}
	if old := p.pieces[index]; old == nil {
		p.pieces[index] = bytes.Clone(f.payload)
		p.size += len(f.payload)
	} else if !bytes.Equal(old, f.payload) {
		return nil, errors.New("conflicting Feishu fragment")
	}
	if p.size > 1<<20 {
		return nil, errors.New("oversized Feishu event")
	}
	for _, piece := range p.pieces {
		if piece == nil {
			return nil, nil
		}
	}
	delete(parts, key)
	return bytes.Join(p.pieces, nil), nil
}

func readFeishuSecret(app string) (string, error) {
	path := os.Getenv("SAILRY_FEISHU_APP_SECRET_FILE_" + strings.ToUpper(app))
	if path == "" {
		return "", errors.New("Feishu application credential file is not configured on this Node")
	}
	pre, err := os.Stat(path)
	if err != nil || !pre.Mode().IsRegular() {
		return "", errors.New("Feishu credential must be a private regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return "", errors.New("Feishu application credential file is unavailable")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return "", errors.New("Feishu credential must be a private regular file")
	}
	data, err := io.ReadAll(io.LimitReader(file, 4097))
	secret := strings.TrimRight(string(data), "\r\n")
	if err != nil || len(data) > 4096 || secret == "" || strings.ContainsAny(secret, "\r\n\x00") {
		return "", errors.New("invalid Feishu application credential file")
	}
	return secret, nil
}

func feishuConnect(ctx context.Context, app string, event func(context.Context, string, []byte) error) error {
	secret, err := readFeishuSecret(app)
	if err != nil {
		return err
	}
	return openFeishuStream(ctx, app, secret, feishuJSON, dialLegacyFeishu, nil, event)
}

type feishuAPICall func(context.Context, string, string, string, any, any) error

func feishuAccessToken(ctx context.Context, app, secret string, call feishuAPICall) (string, error) {
	var auth struct {
		Token string `json:"tenant_access_token"`
	}
	if err := call(ctx, "POST", "/open-apis/auth/v3/tenant_access_token/internal", "", map[string]string{"app_id": app, "app_secret": secret}, &auth); err != nil {
		return "", err
	}
	if auth.Token == "" {
		return "", errors.New("Feishu application authentication failed")
	}
	return auth.Token, nil
}

func openFeishuStream(ctx context.Context, app, secret string, call feishuAPICall, dial func(context.Context, string) (*websocket.Conn, error), ready func(), event func(context.Context, string, []byte) error) error {
	token, err := feishuAccessToken(ctx, app, secret, call)
	if err != nil {
		return err
	}
	var bot struct {
		Bot struct {
			ID string `json:"open_id"`
		} `json:"bot"`
	}
	if err := call(ctx, "GET", "/open-apis/bot/v3/info", token, nil, &bot); err != nil {
		return err
	}
	if bot.Bot.ID == "" {
		return errors.New("Feishu bot identity is unavailable")
	}
	var bootstrap struct {
		Data struct {
			URL    string `json:"URL"`
			Config struct {
				Ping int `json:"PingInterval"`
			} `json:"ClientConfig"`
		} `json:"data"`
	}
	if err := call(ctx, "POST", "/callback/ws/endpoint", "", map[string]string{"AppID": app, "AppSecret": secret}, &bootstrap); err != nil {
		return err
	}
	u, err := url.Parse(bootstrap.Data.URL)
	if err != nil || u.Scheme != "wss" || u.User != nil || u.Port() != "" && u.Port() != "443" || !(strings.HasSuffix(u.Hostname(), ".feishu.cn") || strings.HasSuffix(u.Hostname(), ".larksuite.com")) {
		return errors.New("Feishu returned an invalid socket endpoint")
	}
	service, err := strconv.ParseUint(u.Query().Get("service_id"), 10, 32)
	if err != nil {
		return errors.New("invalid Feishu WebSocket service")
	}
	ws, err := dial(ctx, u.String())
	if err != nil {
		return err
	}
	defer ws.Close()
	if ready != nil {
		ready()
	}
	return serveFeishuSocket(ctx, ws, service, bot.Bot.ID, time.Duration(bootstrap.Data.Config.Ping)*time.Second, event)
}

func dialLegacyFeishu(ctx context.Context, rawURL string) (*websocket.Conn, error) {
	d := websocket.Dialer{HandshakeTimeout: 15 * time.Second}
	ws, resp, err := d.DialContext(ctx, rawURL, nil)
	if err != nil {
		if resp != nil && resp.Body != nil {
			resp.Body.Close()
		}
		return nil, errors.New("Feishu WebSocket handshake failed")
	}
	return ws, nil
}

func serveFeishuSocket(ctx context.Context, ws *websocket.Conn, service uint64, bot string, interval time.Duration, event func(context.Context, string, []byte) error) error {
	ws.SetReadLimit(1 << 20)
	if interval <= 0 || interval > 10*time.Minute {
		interval = 2 * time.Minute
	}
	var mu sync.Mutex
	write := func(f feishuFrame) error {
		mu.Lock()
		defer mu.Unlock()
		_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return ws.WriteMessage(websocket.BinaryMessage, f.marshal())
	}
	live, stop := context.WithCancel(ctx)
	var ping sync.WaitGroup
	ping.Add(1)
	go func() {
		defer ping.Done()
		tick := time.NewTicker(interval)
		defer tick.Stop()
		for {
			select {
			case <-live.Done():
				_ = ws.Close()
				return
			case <-tick.C:
				if write(feishuFrame{number: [4]uint64{0, 0, service, 0}, headers: map[string]string{"type": "ping"}}) != nil {
					_ = ws.Close()
					return
				}
			}
		}
	}()
	defer func() { stop(); ping.Wait() }()
	parts := feishuParts{}
	for {
		_ = ws.SetReadDeadline(time.Now().Add(3 * interval))
		kind, raw, err := ws.ReadMessage()
		if err != nil {
			return errors.New("Feishu WebSocket disconnected")
		}
		if kind != websocket.BinaryMessage {
			continue
		}
		frame, err := parseFeishuFrame(raw)
		if err != nil {
			return err
		}
		if frame.number[3] != 1 || frame.headers["type"] != "event" {
			continue
		}
		payload, err := parts.assemble(frame, time.Now())
		if err != nil {
			return err
		}
		if payload == nil {
			continue
		}
		started := time.Now()
		code := 200
		if event(ctx, bot, payload) != nil {
			code = 500
		}
		frame.headers["biz_rt"] = strconv.FormatInt(time.Since(started).Milliseconds(), 10)
		frame.payload = []byte(fmt.Sprintf(`{"code":%d,"headers":null,"data":null}`, code))
		if err := write(frame); err != nil {
			return errors.New("Feishu acknowledgment failed")
		}
	}
}
