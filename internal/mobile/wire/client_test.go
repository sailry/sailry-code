package wire

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRemoteInvitation(t *testing.T) {
	const code = "sailry://pair?role=remote&code="
	pin, origin, err := ParseQR(code + "001234&origin=https%3A%2F%2Fpair.example")
	if err != nil || pin != "001234" || origin != "https://pair.example" {
		t.Fatalf("remote invitation = %q, %q, %v", pin, origin, err)
	}
	for _, qr := range []string{
		"sailry://pair?role=host&code=001234", "sailry://pair/path?role=remote&code=001234",
		code + DemoPIN, code + "001234&origin=http://example.com", code + "001234&origin=https://user:pass@example.com", code + "001234&unknown=value",
		code + "001234#", code + "001234&role=remote", code + "001234&code=001234", code + "12345x", code + strings.Repeat("0", 2050),
	} {
		if _, _, err := ParseQR(qr); err == nil {
			t.Errorf("accepted invalid invitation %q", qr)
		}
	}
	// A zero controller has no transport. A demo PIN must not attempt one.
	if _, err := new(Controller).Pair(t.Context(), DemoPIN, ""); err == nil {
		t.Fatal("sent demo PIN")
	}
}

func TestStartupHint(t *testing.T) {
	path := t.TempDir()
	if HasSavedPeers(path) {
		t.Fatal("fresh profile triggered networking")
	}
	for body, want := range map[string]bool{
		`{"peers":[]}`: false, `{"peers":[{"removed":true}]}`: false, `{"peers":[{"removed":true},{"removed":false}]}`: true, "broken": true,
	} {
		if err := os.WriteFile(filepath.Join(path, "peers.json"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if HasSavedPeers(path) != want {
			t.Errorf("unexpected startup hint for %s", body)
		}
	}
}

func TestControllerLifecycle(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	args := Object{"path": filepath.Join(t.TempDir(), "controller"), "bind": "127.0.0.1:0", "internet": false}
	controller, err := open(ctx, args)
	if err != nil {
		t.Fatal(err)
	}
	defer controller.Close()
	if peers, err := controller.Saved(ctx); err != nil || len(peers) != 0 {
		t.Fatalf("saved peers = %v, %v", peers, err)
	}
	conn, err := controller.Connect(ctx, Object{"id": strings.Repeat("01", 32), "addrs": []string{}})
	if err != nil {
		t.Fatal(err)
	}
	watchCtx, stop := context.WithCancel(ctx)
	defer stop()
	views := 0
	err = conn.Watch(watchCtx, nil, func(view Object) {
		views++
		if view["connected"] == true {
			t.Error("untrusted peer was connected")
		}
		stop()
	})
	if !errors.Is(err, context.Canceled) || views != 1 {
		t.Fatalf("watch delivered %d views, err %v", views, err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := controller.Close(); err != nil {
		t.Fatal(err)
	}
	// The previous controller must have released the profile lock.
	again, err := open(ctx, args)
	if err != nil {
		t.Fatal(err)
	}
	again.Close()
}

func TestPairingCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	controller, err := open(ctx, Object{"path": filepath.Join(t.TempDir(), "controller"), "bind": "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer controller.Close()
	pairCtx, stop := context.WithCancel(ctx)
	defer stop()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body Object
		if r.Method != http.MethodPost || r.URL.Path != "/v1/codes/redeem" || json.NewDecoder(r.Body).Decode(&body) != nil || body["code"] != "001234" || String(body, "request_id") == "" {
			t.Error("invalid pairing request")
		}
		stop()
		select {
		case <-r.Context().Done():
		case <-ctx.Done():
			t.Error("pairing request was not cancelled")
		}
	}))
	defer server.Close()
	pin, origin, err := ParseQR("sailry://pair?role=remote&code=001234&origin=" + url.QueryEscape(server.URL))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := controller.Pair(pairCtx, pin, origin); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled pairing = %v", err)
	}
	if peers, err := controller.Saved(ctx); err != nil || len(peers) != 0 {
		t.Fatalf("saved peers after cancellation = %v, %v", peers, err)
	}
}

type script struct {
	methods []string
	closed  bool
}

func (*script) Close() error { return nil }
func (s *script) Call(ctx context.Context, id uint64, method string, args, dest any) error {
	s.methods = append(s.methods, method)
	switch method {
	case "prepare":
		*dest.(*string) = "request"
	case "execute":
		*dest.(*string) = `{"Err":{"code":"outcome_unknown","message":"waiting"}}`
	case "resolve":
		*dest.(*string) = `{"Ok":{"kind":"completed","revision":9007199254740993}}`
	case "watch_topic", "watch_conversation", "watch_usage":
		dest.(*handle).ID = 42
	case "next":
		*dest.(*Object) = Object{"connected": true}
	case "close":
		s.closed = id == 42 && ctx.Err() == nil
	default:
		return errors.New("unexpected operation")
	}
	return nil
}

type recentScript struct{ script }

func (s *recentScript) Call(ctx context.Context, id uint64, method string, args, dest any) error {
	if method == "watch_conversation" && (args.(Object)["session"] != "one" || args.(Object)["recent"] != true) {
		return errors.New("missing scope")
	}
	err := s.script.Call(ctx, id, method, args, dest)
	if method == "next" && len(s.methods) == 3 {
		(*dest.(*Object))["snapshot"] = Object{"page": Object{"session": "one"}}
	}
	return err
}

func TestRecentViewClosesOnFirstSnapshot(t *testing.T) {
	s := new(recentScript)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	view, err := (&Connection{bridge: s}).RecentView(ctx, "one")
	if err != nil || view["snapshot"] == nil || !s.closed || !slices.Equal(s.methods, []string{"watch_conversation", "next", "next", "close"}) {
		t.Fatalf("methods %v, error %v", s.methods, err)
	}
}

func TestUncertainCommandUsesLookupOnly(t *testing.T) {
	s := new(script)
	conn := &Connection{bridge: s}
	_, err := conn.Command(t.Context(), Object{"kind": "send"})
	var failure *CommandError
	if !errors.As(err, &failure) || failure.Released || failure.Request != "request" || failure.Fault.Code != "outcome_unknown" {
		t.Fatalf("uncertain command = %v", err)
	}
	view, err := conn.Resolve(t.Context(), failure.Request)
	if err != nil || view["kind"] != "completed" || view["revision"] != json.Number("9007199254740993") || !slices.Equal(s.methods, []string{"prepare", "execute", "resolve"}) {
		t.Fatalf("methods %v output %v error %v", s.methods, view, err)
	}
}

func TestWatchScope(t *testing.T) {
	for method, args := range map[string]Object{"watch_topic": {"topic": "terminal", "data": "42"}, "watch_conversation": {"session": "42", "recent": true}, "watch_usage": {"query": "{}"}} {
		s := new(script)
		conn := &Connection{bridge: s}
		ctx, cancel := context.WithCancel(t.Context())
		err := conn.Watch(ctx, args, func(Object) { cancel() })
		cancel()
		if !errors.Is(err, context.Canceled) || !s.closed || !slices.Equal(s.methods, []string{method, "next", "close"}) {
			t.Fatalf("%s called %v, error %v", method, s.methods, err)
		}
	}
}

func TestDecodeReplyIsOneDocumentWithExactRevisions(t *testing.T) {
	const peer = `{"id":"a","revision":9007199254740993}`
	var out Object
	if err := decode(peer+"\n", &out); err != nil || Encode(out) != peer {
		t.Fatalf("peer changed: %v, %v", out, err)
	}
	for _, suffix := range []string{"{}", "null", "truncated"} {
		if err := decode(peer+suffix, &out); err == nil {
			t.Fatalf("accepted trailing %q", suffix)
		}
	}
}
