package assistantnode

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
)

var errWeixinPollTimeout = errors.New("WeChat ClawBot long-poll timed out")

type weixinHTTPStatusError struct {
	statusCode int
}

func (e weixinHTTPStatusError) Error() string {
	return fmt.Sprintf("WeChat ClawBot API returned HTTP %d", e.statusCode)
}

const (
	defaultWeixinBaseURL   = "https://ilinkai.weixin.qq.com"
	weixinChannelVersion   = "1.0.3"
	weixinAppID            = "bot"
	weixinAppClientVersion = "65536"
	weixinMaxChunkRunes    = 3800
	weixinMaxContextTokens = 64
)

// weixinDriver implements Tencent's iLink Bot HTTP long-poll protocol for
// WeChat (ClawBot). Context tokens from inbound messages are kept in memory
// and persisted in the IM cursor so replies survive Node restarts.
type weixinDriver struct {
	mu        sync.Mutex
	ctxTokens map[string]string
	ctxOrder  []string
}

func newWeixinDriver() imDriver { return &weixinDriver{} }

type weixinCursor struct {
	Buf       string            `json:"buf,omitempty"`
	CtxTokens map[string]string `json:"ctx_tokens,omitempty"`
}

type weixinBaseInfo struct {
	ChannelVersion string `json:"channel_version"`
}

type weixinTextItem struct {
	Text string `json:"text"`
}

type weixinMsgItem struct {
	Type     int             `json:"type"`
	TextItem *weixinTextItem `json:"text_item,omitempty"`
}

type weixinIncomingMsg struct {
	Seq          int64           `json:"seq"`
	MessageID    int64           `json:"message_id"`
	FromUserID   string          `json:"from_user_id"`
	ToUserID     string          `json:"to_user_id"`
	CreateTimeMs int64           `json:"create_time_ms"`
	MessageType  int             `json:"message_type"`
	ContextToken string          `json:"context_token"`
	ItemList     []weixinMsgItem `json:"item_list"`
}

func weixinBaseURL(raw string) (string, error) {
	u := strings.TrimRight(strings.TrimSpace(raw), "/")
	if u == "" {
		u = defaultWeixinBaseURL
	}
	if !imEndpoint(u, "https", imHTTPHosts["weixin"]) {
		return "", errors.New("invalid WeChat ClawBot API endpoint")
	}
	return u, nil
}

func weixinUIN() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	n := binary.BigEndian.Uint32(b[:])
	return base64.StdEncoding.EncodeToString([]byte(strconv.FormatUint(uint64(n), 10)))
}

func weixinHeaders(token string) map[string]string {
	h := map[string]string{
		"Content-Type":            "application/json",
		"AuthorizationType":       "ilink_bot_token",
		"X-WECHAT-UIN":            weixinUIN(),
		"iLink-App-Id":            weixinAppID,
		"iLink-App-ClientVersion": weixinAppClientVersion,
	}
	if token != "" {
		h["Authorization"] = "Bearer " + token
	}
	return h
}

func weixinHTTPGet(ctx context.Context, client *http.Client, endpoint string, out any) error {
	if !imEndpoint(endpoint, "https", imHTTPHosts["weixin"]) {
		return errors.New("invalid WeChat ClawBot API endpoint")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return errors.New("invalid WeChat ClawBot request")
	}
	for k, v := range weixinHeaders("") {
		req.Header.Set(k, v)
	}
	hc := http.Client{Timeout: 40 * time.Second}
	if client != nil {
		hc = *client
	}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := hc.Do(req)
	if err != nil {
		return errors.New("WeChat ClawBot connection failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("WeChat ClawBot API returned HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return errors.New("failed to read WeChat ClawBot response")
	}
	if err := json.Unmarshal(data, out); err != nil {
		return errors.New("invalid WeChat ClawBot response")
	}
	return nil
}

func startWeixinQRLogin(ctx context.Context, client *http.Client) (string, string, error) {
	var resp struct {
		QRCode           string `json:"qrcode"`
		QRCodeImgContent string `json:"qrcode_img_content"`
	}
	endpoint := defaultWeixinBaseURL + "/ilink/bot/get_bot_qrcode?bot_type=3"
	if err := weixinHTTPGet(ctx, client, endpoint, &resp); err != nil {
		return "", "", err
	}
	qrToken := strings.TrimSpace(resp.QRCode)
	qrURL := strings.TrimSpace(resp.QRCodeImgContent)
	if qrToken == "" || qrURL == "" {
		return "", "", errors.New("WeChat ClawBot did not return a QR code")
	}
	return qrToken, qrURL, nil
}

func pollWeixinQRStatus(ctx context.Context, client *http.Client, qrToken string) (string, map[string]string, error) {
	var resp struct {
		Status      string `json:"status"`
		BotToken    string `json:"bot_token"`
		ILinkBotID  string `json:"ilink_bot_id"`
		ILinkUserID string `json:"ilink_user_id"`
		BaseURL     string `json:"baseurl"`
	}
	endpoint := defaultWeixinBaseURL + "/ilink/bot/get_qrcode_status?qrcode=" + url.QueryEscape(qrToken)
	if err := weixinHTTPGet(ctx, client, endpoint, &resp); err != nil {
		return "", nil, err
	}
	status := strings.TrimSpace(resp.Status)
	if status == "" {
		status = "wait"
	}
	if status != "confirmed" {
		return status, nil, nil
	}
	token := strings.TrimSpace(resp.BotToken)
	if token == "" {
		return "", nil, errors.New("WeChat ClawBot confirmation did not include a bot token")
	}
	base, err := weixinBaseURL(resp.BaseURL)
	if err != nil {
		return "", nil, err
	}
	cfg := map[string]string{
		"bot_token": token,
		"base_url":  base,
	}
	if botID := strings.TrimSpace(resp.ILinkBotID); botID != "" {
		cfg["bot_id"] = botID
	}
	if userID := strings.TrimSpace(resp.ILinkUserID); userID != "" {
		cfg["owner_external_id"] = userID
	}
	return status, cfg, nil
}

func (d *weixinDriver) loadContexts(tokens map[string]string) {
	if len(tokens) == 0 {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ctxTokens == nil {
		d.ctxTokens = make(map[string]string, len(tokens))
	}
	for k, v := range tokens {
		if k != "" && v != "" {
			if _, exists := d.ctxTokens[k]; !exists {
				d.ctxOrder = append(d.ctxOrder, k)
			}
			d.ctxTokens[k] = v
		}
	}
}

func (d *weixinDriver) rememberContext(user, token string) bool {
	user, token = strings.TrimSpace(user), strings.TrimSpace(token)
	if user == "" || token == "" {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ctxTokens == nil {
		d.ctxTokens = make(map[string]string)
	}
	if d.ctxTokens[user] == token {
		return false
	}
	if _, exists := d.ctxTokens[user]; !exists {
		d.ctxOrder = append(d.ctxOrder, user)
		for len(d.ctxOrder) > weixinMaxContextTokens {
			oldest := d.ctxOrder[0]
			d.ctxOrder = d.ctxOrder[1:]
			delete(d.ctxTokens, oldest)
		}
	}
	d.ctxTokens[user] = token
	return true
}

func (d *weixinDriver) snapshotContexts() map[string]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.ctxTokens) == 0 {
		return nil
	}
	out := make(map[string]string, len(d.ctxTokens))
	for k, v := range d.ctxTokens {
		out[k] = v
	}
	return out
}

func (d *weixinDriver) contextToken(user string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ctxTokens[user]
}

func weixinPollPost(ctx context.Context, c *imConnection, endpoint string, headers map[string]string, input, out any, timeout time.Duration) error {
	if !imEndpoint(endpoint, "https", imHTTPHosts["weixin"]) {
		return errors.New("invalid WeChat ClawBot API endpoint")
	}
	b, err := json.Marshal(input)
	if err != nil {
		return errors.New("invalid WeChat ClawBot request")
	}
	pollCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(pollCtx, http.MethodPost, endpoint, bytes.NewReader(b))
	if err != nil {
		return errors.New("invalid WeChat ClawBot request")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	hc := http.Client{Timeout: timeout + 10*time.Second}
	if c.HTTPClient != nil {
		hc = *c.HTTPClient
	}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var netErr net.Error
		if errors.Is(err, context.DeadlineExceeded) || pollCtx.Err() == context.DeadlineExceeded || (errors.As(err, &netErr) && netErr.Timeout()) {
			return errWeixinPollTimeout
		}
		return errors.New("WeChat ClawBot connection failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return weixinHTTPStatusError{statusCode: resp.StatusCode}
	}
	const limit = 2 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var netErr net.Error
		if errors.Is(err, context.DeadlineExceeded) || pollCtx.Err() == context.DeadlineExceeded || (errors.As(err, &netErr) && netErr.Timeout()) {
			return errWeixinPollTimeout
		}
		return errors.New("failed to read WeChat ClawBot response")
	}
	if len(raw) > limit || json.Unmarshal(raw, out) != nil {
		return errors.New("invalid WeChat ClawBot response")
	}
	return nil
}

func (d *weixinDriver) Run(ctx context.Context, c *imConnection) error {
	token := strings.TrimSpace(c.Config["bot_token"])
	if token == "" {
		return errors.New("WeChat ClawBot token is required")
	}
	base, err := weixinBaseURL(c.Config["base_url"])
	if err != nil {
		return err
	}
	botID := strings.TrimSpace(c.Config["bot_id"])

	var cursor weixinCursor
	if raw, err := c.Cursor(); err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &cursor)
		d.loadContexts(cursor.CtxTokens)
	}

	saveCursor := func() {
		cursor.CtxTokens = d.snapshotContexts()
		if raw, err := json.Marshal(cursor); err == nil && len(raw) <= 8192 {
			_ = c.SaveCursor(string(raw))
		}
	}

	var connectMu sync.Mutex
	connected := false
	markConnected := func() {
		connectMu.Lock()
		if connected || ctx.Err() != nil {
			connectMu.Unlock()
			return
		}
		connected = true
		connectMu.Unlock()
		c.Connected()
	}
	isConnected := func() bool {
		connectMu.Lock()
		defer connectMu.Unlock()
		return connected
	}
	defer func() {
		if isConnected() {
			c.Disconnected()
		}
	}()

	pollTimeout := 45 * time.Second
	consecutiveErrs := 0

	for ctx.Err() == nil {
		var resp struct {
			Ret                  int                 `json:"ret"`
			ErrCode              int                 `json:"errcode"`
			ErrMsg               string              `json:"errmsg"`
			Msgs                 []weixinIncomingMsg `json:"msgs"`
			GetUpdatesBuf        string              `json:"get_updates_buf"`
			LongpollingTimeoutMs int                 `json:"longpolling_timeout_ms"`
		}
		reqBody := map[string]any{
			"get_updates_buf": cursor.Buf,
			"base_info":       weixinBaseInfo{ChannelVersion: weixinChannelVersion},
		}
		// Tencent's iLink getupdates rejects invalid tokens immediately and holds
		// authenticated long-polls open for ~35s. Mark connected if the first poll
		// stays open cleanly for 1.5s so status does not remain dark for 35s.
		var pollDone bool
		var readyTimer *time.Timer
		if !isConnected() {
			readyTimer = time.AfterFunc(1500*time.Millisecond, func() {
				connectMu.Lock()
				stillPolling := !pollDone && !connected && ctx.Err() == nil
				if stillPolling {
					connected = true
				}
				connectMu.Unlock()
				if stillPolling {
					c.Connected()
				}
			})
		}
		pollErr := weixinPollPost(ctx, c, base+"/ilink/bot/getupdates", weixinHeaders(token), reqBody, &resp, pollTimeout)
		if readyTimer != nil {
			connectMu.Lock()
			pollDone = true
			connectMu.Unlock()
			readyTimer.Stop()
		}
		if pollErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(pollErr, errWeixinPollTimeout) {
				consecutiveErrs = 0
				markConnected()
				continue
			}
			var statusErr weixinHTTPStatusError
			if errors.As(pollErr, &statusErr) && (statusErr.statusCode == http.StatusUnauthorized || statusErr.statusCode == http.StatusForbidden) {
				return pollErr
			}
			if !isConnected() {
				return pollErr
			}
			consecutiveErrs++
			if consecutiveErrs >= 3 {
				return pollErr
			}
			backoff := time.NewTimer(time.Duration(consecutiveErrs) * time.Second)
			select {
			case <-ctx.Done():
				backoff.Stop()
				return ctx.Err()
			case <-backoff.C:
			}
			continue
		}
		code := resp.Ret
		if code == 0 {
			code = resp.ErrCode
		}
		if code == -14 {
			return errors.New("WeChat ClawBot session expired; scan QR code again")
		}
		if code != 0 {
			return fmt.Errorf("WeChat ClawBot getupdates failed (%d)", code)
		}
		consecutiveErrs = 0
		markConnected()
		if resp.LongpollingTimeoutMs > 0 {
			next := time.Duration(resp.LongpollingTimeoutMs)*time.Millisecond + 10*time.Second
			pollTimeout = min(max(next, 30*time.Second), 90*time.Second)
		}
		cursorDirty := false
		if resp.GetUpdatesBuf != "" && resp.GetUpdatesBuf != cursor.Buf {
			cursor.Buf = resp.GetUpdatesBuf
			cursorDirty = true
		}
		for _, m := range resp.Msgs {
			if m.MessageType != 0 && m.MessageType != 1 {
				continue
			}
			from := strings.TrimSpace(m.FromUserID)
			if from == "" || (botID != "" && from == botID) {
				continue
			}
			if d.rememberContext(from, m.ContextToken) {
				cursorDirty = true
			}
			if !c.HasTarget(from) {
				continue
			}
			var parts []string
			for _, item := range m.ItemList {
				if item.Type == 1 && item.TextItem != nil {
					if t := strings.TrimSpace(item.TextItem.Text); t != "" {
						parts = append(parts, t)
					}
				}
			}
			text := strings.TrimSpace(strings.Join(parts, "\n"))
			if text == "" {
				continue
			}
			eventID := ""
			if m.MessageID != 0 {
				eventID = strconv.FormatInt(m.MessageID, 10)
			} else {
				eventID = fmt.Sprintf("%d-%d", m.Seq, m.CreateTimeMs)
			}
			if err := c.Receive(ctx, from, imMessage{
				EventID:        eventID,
				MessageID:      eventID,
				SenderID:       from,
				Name:           "",
				Text:           text,
				ReplyTo:        eventID,
				Direct:         true,
				OpaqueSenderID: true,
			}); err != nil {
				return err
			}
		}
		if cursorDirty {
			saveCursor()
		}
	}
	return ctx.Err()
}

func splitWeixinChunks(text string, limit int) []string {
	runes := []rune(text)
	if len(runes) <= limit {
		return []string{text}
	}
	var chunks []string
	for len(runes) > 0 {
		if len(runes) <= limit {
			chunks = append(chunks, string(runes))
			break
		}
		cut := limit
		for i := limit - 1; i > limit/2; i-- {
			if runes[i] == '\n' {
				cut = i + 1
				break
			}
		}
		chunks = append(chunks, strings.TrimSpace(string(runes[:cut])))
		runes = runes[cut:]
	}
	return chunks
}

func (d *weixinDriver) Send(ctx context.Context, c *imConnection, source assistant.ProjectSource, e assistant.SourceEffect) (string, error) {
	token := strings.TrimSpace(c.Config["bot_token"])
	if token == "" {
		return "", errors.New("WeChat ClawBot token is required")
	}
	base, err := weixinBaseURL(c.Config["base_url"])
	if err != nil {
		return "", err
	}
	target := effectiveIMTarget(source, e)
	text := strings.TrimSpace(imDeliveryText(e))
	if target == "" || text == "" {
		return "", errors.New("missing WeChat ClawBot destination or text")
	}
	ctxToken := d.contextToken(target)
	if ctxToken == "" {
		return "", errors.New("WeChat ClawBot reply requires an active context token")
	}
	var lastReceipt string
	for _, chunk := range splitWeixinChunks(text, weixinMaxChunkRunes) {
		if chunk == "" {
			continue
		}
		clientID := "sailry-" + rand.Text()
		payload := map[string]any{
			"msg": map[string]any{
				"from_user_id":  "",
				"to_user_id":    target,
				"client_id":     clientID,
				"message_type":  2,
				"message_state": 2,
				"context_token": ctxToken,
				"item_list": []map[string]any{
					{"type": 1, "text_item": map[string]string{"text": chunk}},
				},
			},
			"base_info": weixinBaseInfo{ChannelVersion: weixinChannelVersion},
		}
		var resp struct {
			Ret     int `json:"ret"`
			ErrCode int `json:"errcode"`
		}
		if err := c.JSON(ctx, http.MethodPost, base+"/ilink/bot/sendmessage", weixinHeaders(token), payload, &resp); err != nil {
			return "", err
		}
		if resp.Ret != 0 || resp.ErrCode != 0 {
			return "", fmt.Errorf("WeChat ClawBot rejected sendmessage (%d/%d)", resp.Ret, resp.ErrCode)
		}
		lastReceipt = clientID
	}
	return lastReceipt, nil
}
