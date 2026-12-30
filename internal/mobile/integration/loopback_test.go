//go:build integration

// Run with the same native storage library as the Code node tests:
// go test -tags=integration ./internal/mobile/integration -count=1
package integration_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sailry/sailry-code/internal/assembly/codehost"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/local"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-code/internal/product"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	"github.com/sailry/sailry-harness/sdk/mobile"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

type obj = wire.Object

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Substitute only the PIN redemption service. The node issues a real single-use
// remote invitation, and both endpoints authenticate over ephemeral loopback ports.
func pair(t *testing.T, ctx context.Context, node *native.Node, path string) {
	t.Helper()
	offer, err := node.Link().InviteForRole(ctx, "remote")
	check(t, err)
	defer offer.Close()
	n, err := rand.Int(rand.Reader, big.NewInt(700000))
	check(t, err)
	code := fmt.Sprintf("%06d", 100000+n.Int64())
	var redeemed atomic.Bool
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Code string
			ID   string `json:"request_id"`
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v1/codes/redeem" || json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&body) != nil || body.Code != code || body.ID == "" || redeemed.Swap(true) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(obj{"ticket": offer.Ticket(), "expires_at_ms": offer.ExpiresAtMS()})
	}))
	defer relay.Close()
	pin, origin, err := wire.ParseQR("sailry://pair?role=remote&code=" + code + "&origin=" + url.QueryEscape(relay.URL))
	check(t, err)
	ctrl, err := wire.OpenLocal(ctx, path, product.Version)
	check(t, err)
	defer ctrl.Close()
	if _, err = ctrl.Pair(ctx, pin, origin); err != nil {
		t.Fatal("local pairing failed")
	}
	check(t, offer.Paired(ctx))
}

func overview(t *testing.T, ctx context.Context, c *wire.Connection) inbox.Overview {
	t.Helper()
	watch, cancel := context.WithCancel(ctx)
	defer cancel()
	var result inbox.Overview
	err := inbox.Watch(watch, c, func(v inbox.Overview) {
		if v.Connected && len(v.Projects) > 0 {
			result = v
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || !result.Connected {
		t.Fatalf("missing overview: %v", err)
	}
	return result
}

const (
	rounds  = 55 // Exercise more than one older page.
	content = "Local fixture\n"
)

func TestMobileConversation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	steps := []nodetest.Step{
		{ID: "ask", Tool: "ask_user", Arguments: nodetest.Arguments(obj{"prompt": "Choose", "input": obj{"kind": "choice", "options": []string{"One", "Two"}, "multiple": false}})},
		{ID: "write", Tool: "write_file", Arguments: nodetest.Arguments(obj{"path": "temporary.txt", "text": "hello"})},
		{ID: "discover", Tool: "tool_search", Arguments: nodetest.Arguments(obj{"query": "select:write_brief"})},
		{ID: "skill", Tool: "load_skill", Arguments: nodetest.Arguments(obj{"skill": "brief:brief"})},
		{ID: "brief", Tool: "write_brief", Arguments: nodetest.Arguments(obj{"title": "Review notes", "html": "<p>Saved brief</p>"})},
		{ID: "publish", Tool: "present_files", Arguments: nodetest.Arguments(obj{"paths": []string{"index.html", "notes.md", "preview.png"}})},
	}
	for i := range rounds {
		steps = append(steps, nodetest.Step{Text: fmt.Sprintf("Reply %d", i)})
	}
	script := nodetest.NewScript(steps...)
	n := nodetest.Start(t, filepath.Join(t.TempDir(), "node"), script, native.Options{
		Assembly: codehost.Assembly(), SoftwareVersion: product.Version, Network: &sdktest.NetworkScope{Bind: "127.0.0.1:0"},
	})
	defer n.Stop(context.Background())
	nodetest.SeedDefaults(t, n, nodetest.SessionConfig(t, n, 200000, protocol.PermissionAsk))
	workspace := t.TempDir()
	project := nodetest.Do[protocol.Project](t, n, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Mobile", Path: workspace, Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})

	phone := filepath.Join(t.TempDir(), "phone")
	pair(t, ctx, n, phone)
	ctrl, err := wire.OpenLocal(ctx, phone, product.Version)
	check(t, err)
	defer ctrl.Close()
	saved, err := ctrl.Saved(ctx)
	check(t, err)
	if len(saved) != 1 {
		t.Fatal("missing saved peer")
	}
	directory, err := ctrl.Peers(ctx)
	check(t, err)
	peers := wire.MergePeers(saved, nil, directory)
	if len(peers) == 0 || !wire.Direct(peers[0]) || wire.RouteKey(peers[0]) != wire.RouteKey(saved[0]) {
		t.Fatal("missing authenticated entry after discovery")
	}
	chat := sendMessages(t, ctx, ctrl, peers[0], project.ID.String(), workspace)
	if got := len(script.Requests()); got != len(steps) {
		t.Fatalf("model received %d requests, want %d", got, len(steps))
	}
	conn, err := ctrl.Connect(ctx, saved[0])
	check(t, err)
	defer conn.Close()
	root := t.TempDir()
	openCache := func() *inbox.Repository {
		db, err := local.Open(root, wire.RouteKey(saved[0]), make([]byte, 32))
		check(t, err)
		return inbox.NewRepository(db)
	}
	r := openCache()
	hostCtx, stop := context.WithCancel(ctx)
	defer stop()
	err = r.Watch(hostCtx, conn, func(v inbox.Overview) {
		if v.Connected && len(v.Chats) > 0 {
			stop()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("live directory: %v", err)
	}
	restoreHistory(t, ctx, conn, chat, r)
	check(t, r.Close())
	check(t, conn.Close())
	next, err := ctrl.Connect(ctx, saved[0])
	check(t, err)
	defer next.Close()
	r = openCache()
	defer r.Close()
	cached := r.Restore(ctx, next)
	if cached.Connected || len(cached.Chats) != 1 || cached.Chats[0].ID != chat.ID {
		t.Fatal("cold directory did not restore")
	}
	coldCtx, done := context.WithCancel(ctx)
	defer done()
	cachedHistory, live := false, false
	err = r.Follow(coldCtx, next, chat, func(v inbox.Timeline) {
		checkTimeline(t, v.Items)
		if !v.Connected {
			cachedHistory = true
			return
		}
		if !cachedHistory {
			t.Fatal("network won the race against local history")
		}
		live = true
		done()
	})
	if !live || !errors.Is(err, context.Canceled) {
		t.Fatalf("cold reconnect: %v", err)
	}
}

// Thumbnail receipts retain the original's metadata. Both bridge paths must
// check the smaller stream against the thumbnail size and digest.
func checkPreviews(t *testing.T, ctx context.Context, conn *wire.Connection, tree, workspace string) {
	t.Helper()
	var original, preview bytes.Buffer
	check(t, png.Encode(&original, image.NewRGBA(image.Rect(0, 0, 960, 540))))
	const name = "preview.png"
	path := filepath.Join(workspace, name)
	check(t, os.WriteFile(path, original.Bytes(), 0600))
	verify := func(width int) {
		t.Helper()
		cfg, err := png.DecodeConfig(bytes.NewReader(preview.Bytes()))
		check(t, err)
		if cfg.Width != width || cfg.Height != width*9/16 {
			t.Fatalf("unexpected preview dimensions %dx%d", cfg.Width, cfg.Height)
		}
		preview.Reset()
	}
	result, err := conn.Command(ctx, obj{"kind": "download_file", "data": obj{"worktree": tree, "path": name, "thumbnail_edge": 320}})
	check(t, err)
	check(t, conn.Download(ctx, mobile.ObjectAt(result, "data"), &preview))
	verify(320)
	item, err := conn.Upload(ctx, tree, path)
	check(t, err)
	check(t, conn.Attachment(ctx, "", item, nil, true, &preview))
	verify(480)
	check(t, conn.Attachment(ctx, "", item, nil, false, &preview))
	if !bytes.Equal(preview.Bytes(), original.Bytes()) {
		t.Fatal("explicit download did not return the original")
	}
	check(t, wire.Discard(ctx, conn, item))
}

func sendMessages(t *testing.T, ctx context.Context, ctrl *wire.Controller, peer obj, project, workspace string) inbox.Chat {
	t.Helper()
	conn, err := ctrl.Connect(ctx, peer)
	check(t, err)
	defer conn.Close()
	host := overview(t, ctx, conn)
	tree := wire.String(host.Project(project), "worktree")
	checkPreviews(t, ctx, conn, tree, workspace)
	check(t, os.WriteFile(filepath.Join(workspace, "index.html"), []byte("<h1>Release</h1>"), 0600))
	check(t, os.WriteFile(filepath.Join(workspace, "notes.md"), []byte("## Notes\n[Example](index.html)"), 0600))
	path := filepath.Join(t.TempDir(), "notes.txt")
	check(t, os.WriteFile(path, []byte(content), 0600))
	file, err := conn.Upload(ctx, tree, path)
	check(t, err)
	chat, err := inbox.Start(ctx, conn, host, inbox.Chat{ProjectID: project}, inbox.Draft{Text: "Message 0", Files: []inbox.Attachment{{Item: file}}})
	check(t, err)
	obs, err := conn.Observe(ctx, obj{"session": chat.ID, "recent": true})
	check(t, err)
	defer obs.Close()
	tracked := ""
	answered, approved := false, false
	for i := 0; i < rounds; {
		view, err := obs.Next(ctx)
		if err != nil {
			t.Fatalf("turn %d, answered %t, approved %t: %v", i, answered, approved, err)
		}
		for _, call := range wire.Objects(view, "calls") {
			q, a := mobile.ObjectAt(call, "question"), mobile.ObjectAt(call, "approval")
			question := !answered && q["session"] == chat.ID && mobile.ObjectAt(q, "state")["kind"] == "pending"
			approval := !approved && a["session"] == chat.ID && a["state"] == "pending"
			if !question && !approval {
				continue
			}
			src := mobile.ObjectAt(call, "source")
			if key := wire.Encode(src); approval && key != tracked {
				check(t, obs.Track(ctx, []obj{{"entry": src["entry"], "index": src["index"]}}))
				tracked = key
			}
			if approval && mobile.ObjectAt(call, "detail_state")["kind"] != "ready" {
				continue
			}
			if question {
				// Cross the real mobile bridge with an outstanding question and
				// an open conversation. The existing observer and approval must
				// survive repeated foreground events without another model turn.
				for range 2 {
					check(t, ctrl.NetworkChanged(ctx))
				}
				choice := obj{"kind": "choices", "data": obj{"selected": []int{1}, "other": nil}}
				reply, err := conn.Command(ctx, obj{"kind": "resolve_question", "data": obj{"session": chat.ID, "question": q["id"], "response": obj{"kind": "answer", "data": choice}}})
				check(t, err)
				if mobile.ObjectAt(mobile.ObjectAt(reply, "data"), "state")["kind"] != "answered" {
					t.Fatal("question unresolved")
				}
				answered = true
			} else {
				if !answered || call["name"] != "write_file" {
					t.Fatal("unexpected approval")
				}
				checkToolLabel(t, call)
				if _, err := os.Stat(filepath.Join(workspace, "temporary.txt")); !os.IsNotExist(err) {
					t.Fatal("write was not gated by approval")
				}
				reply, err := conn.Command(ctx, obj{"kind": "resolve_approval", "data": obj{"session": chat.ID, "approval": a["id"], "decision": "approve"}})
				check(t, err)
				if mobile.ObjectAt(reply, "data")["state"] != "approved" {
					t.Fatal("approval unresolved")
				}
				approved = true
			}
		}
		items := mobile.Messages(view)
		if len(items) == 0 {
			continue
		}
		last := items[len(items)-1]
		if last.User || last.Running || last.Text != fmt.Sprintf("Reply %d", i) {
			continue
		}
		if i == 0 {
			verifyDeliveries(t, ctx, conn, tree, workspace, last.Deliveries)
			catalog, err := document.Artifacts(ctx, conn, chat.ID)
			check(t, err)
			if len(catalog) != 1 || catalog[0].Name != "Review notes" || catalog[0].Revision != 1 {
				t.Fatalf("missing artifact listing: %+v", catalog)
			}
			brief, err := document.Read(ctx, conn, catalog[0])
			check(t, err)
			if brief.Format != document.HTML || !strings.Contains(brief.Text, "Saved brief") {
				t.Fatal("wrong artifact content")
			}
			skill := false
			for _, m := range mobile.ConciseMessages(view) {
				for _, step := range m.Activity {
					if step.Kind == "load_skill" && step.Skill == "brief:brief" {
						skill = true
					}
				}
			}
			if !skill {
				t.Fatal("skill name missing from the conversation")
			}
			if !answered || !approved {
				t.Fatal("missing pending request")
			}
			data, err := os.ReadFile(filepath.Join(workspace, "temporary.txt"))
			check(t, err)
			if string(data) != "hello" {
				t.Fatal("unexpected WriteFile output")
			}
			chats := overview(t, ctx, conn).Chats
			if len(chats) != 1 || chats[0].ID != chat.ID {
				t.Fatal("missing project conversation after first reply")
			}
			chat = chats[0]
		}
		i++
		if i == 1 {
			db, err := local.Open(t.TempDir(), wire.RouteKey(peer), make([]byte, 32))
			check(t, err)
			r := inbox.NewRepository(db)
			defer r.Close()
			q := r.StartOutbox(ctx, conn, nil)
			defer q.Close()
			if !q.Enqueue(chat, "Message 1", false) {
				t.Fatal("enqueue failed")
			}
			q.Sync(inbox.Overview{Connected: true, Chats: []inbox.Chat{chat}})
		} else if i < rounds {
			check(t, inbox.Send(ctx, conn, chat, fmt.Sprintf("Message %d", i)))
		}
	}
	return chat
}

func checkToolLabel(t *testing.T, call obj) {
	t.Helper()
	defer i18n.Set("en")
	display := mobile.ObjectAt(mobile.ObjectAt(call, "row"), "label")
	labels := mobile.ObjectAt(display, "locales")
	if i18n.Label(display) != "Write file" {
		t.Fatal("missing English tool label in the mobile observation")
	}
	i18n.Set("zh-CN")
	if translated := i18n.Label(display); translated == "" || translated == "Write file" || translated != labels["zh-CN"] {
		t.Fatal("the same observation did not supply the alternate tool label")
	}
	if call["name"] != "write_file" {
		t.Fatal("the display language changed the original tool name")
	}
}

func restoreHistory(t *testing.T, ctx context.Context, conn *wire.Connection, chat inbox.Chat, r *inbox.Repository) {
	t.Helper()
	watch, stop := context.WithCancel(ctx)
	defer stop()
	requested, complete := 0, false
	err := r.Follow(watch, conn, chat, func(v inbox.Timeline) {
		if v.Failed {
			t.Fatal("history load failed")
		}
		if v.Older && len(v.Items) > requested && !v.Loading {
			requested = len(v.Items)
			check(t, v.Observer.LoadOlder(ctx))
		}
		if v.Older || v.Loading || len(v.Items) == 0 {
			return
		}
		if requested == 0 {
			t.Fatal("expected paged conversation")
		}
		checkTimeline(t, v.Items)
		if len(v.Items[2].Deliveries) != 4 {
			t.Fatal("published documents missing after pagination")
		}
		if len(v.Items[0].Files) != 1 {
			t.Fatal("missing attachment")
		}
		var dst bytes.Buffer
		check(t, conn.Attachment(ctx, chat.ID, v.Items[0].Files[0].Item, nil, false, &dst))
		if dst.String() != content {
			t.Fatal("incorrect download")
		}
		complete = true
		stop()
	})
	if !errors.Is(err, context.Canceled) || !complete {
		t.Fatalf("history did not complete: %v", err)
	}
}

func checkTimeline(t *testing.T, items []inbox.Message) {
	t.Helper()
	seen := map[string]bool{}
	var activity, count int
	for _, m := range items {
		if m.ID == "" || seen[m.ID] || len(m.Calls)+len(m.Tools) > 0 {
			t.Fatalf("duplicate, missing identity or retained tool details: %q", m.ID)
		}
		seen[m.ID] = true
		if len(m.Activity) > 0 {
			if m.Text != "" || m.User || m.Turn != items[0].Turn {
				t.Fatal("misplaced tool summary")
			}
			activity++
			continue
		}
		expected := "Message %d"
		if count%2 == 1 {
			expected = "Reply %d"
		}
		if m.Text != fmt.Sprintf(expected, count/2) || m.User != (count%2 == 0) {
			t.Fatalf("unexpected turn %d: %q (%s)", count, m.Text, m.ID)
		}
		count++
	}
	if count != rounds*2 || activity != 1 {
		t.Fatalf("restored %d transcript rows, %d activity rows", count, activity)
	}
}

func verifyDeliveries(t *testing.T, ctx context.Context, c *wire.Connection, tree, workspace string, items []inbox.Publication) {
	t.Helper()
	if len(items) != 4 {
		t.Fatalf("wanted three delivered files and one artifact, got %+v", items)
	}
	seen := map[document.Format]bool{}
	var md document.Source
	for _, item := range items {
		if item.ArtifactID != "" {
			if item.Name != "Review notes" || item.Revision != 1 {
				t.Fatal("wrong artifact reference")
			}
			continue
		}
		if item.Worktree != tree || item.FileRevision == "" {
			t.Fatal("missing location or revision")
		}
		body, err := document.Read(ctx, c, item)
		check(t, err)
		seen[body.Format] = true
		switch body.Format {
		case document.Markdown:
			md = item
			if body.Text != "## Notes\n[Example](index.html)" {
				t.Fatal("unexpected Markdown")
			}
			link, ok := document.Resolve(document.Origin{Worktree: tree, Path: item.Path}, "index.html")
			if !ok || link.File.Path != "index.html" {
				t.Fatal("relative link lost")
			}
		case document.HTML:
			if body.Text != "<h1>Release</h1>" {
				t.Fatal("incomplete HTML")
			}
		case document.Image:
			if body.Bitmap == nil {
				t.Fatal("missing picture")
			}
		}
	}
	if !seen[document.Markdown] || !seen[document.Image] || !seen[document.HTML] {
		t.Fatal(seen)
	}
	check(t, os.WriteFile(filepath.Join(workspace, md.Path), []byte("new revision"), 0600))
	if _, err := document.Read(ctx, c, md); !errors.Is(err, wire.ErrFileChanged) {
		t.Fatalf("stale publication returned %v", err)
	}
}

// A second controller must retain the mode even when the first one
// started the run, and stopping produced no final assistant message.
func TestMobileStopsRemoteLongTask(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	script := nodetest.NewScript(nodetest.Step{ID: "wait", Tool: "ask_user", Arguments: nodetest.Arguments(obj{"prompt": "Choose", "input": obj{"kind": "choice", "options": []string{"One", "Two"}, "multiple": false}})})
	n := nodetest.Start(t, filepath.Join(t.TempDir(), "node"), script, native.Options{Assembly: codehost.Assembly(), SoftwareVersion: product.Version, Network: &sdktest.NetworkScope{Bind: "127.0.0.1:0"}})
	defer n.Stop(context.Background())
	nodetest.SeedDefaults(t, n, nodetest.SessionConfig(t, n, 200000, protocol.PermissionAsk))
	project := nodetest.Do[protocol.Project](t, n, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Remote", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})
	connect := func() *wire.Connection {
		dir := filepath.Join(t.TempDir(), "controller")
		pair(t, ctx, n, dir)
		ctrl, err := wire.OpenLocal(ctx, dir, product.Version)
		check(t, err)
		t.Cleanup(func() { ctrl.Close() })
		saved, err := ctrl.Saved(ctx)
		check(t, err)
		conn, err := ctrl.Connect(ctx, saved[0])
		check(t, err)
		t.Cleanup(func() { conn.Close() })
		return conn
	}
	sender, phone := connect(), connect()
	chat, err := inbox.Start(ctx, sender, overview(t, ctx, sender), inbox.Chat{ProjectID: project.ID.String()}, inbox.Draft{Text: "Please ask", LongTask: true})
	check(t, err)
	watch, done := context.WithCancel(ctx)
	defer done()
	var stopped string
	settled := false
	err = inbox.Follow(watch, phone, chat, func(v inbox.Timeline) {
		if !v.Connected {
			return
		}
		if stopped == "" {
			if v.Question.ID == "" {
				return
			}
			if !v.LastTask.Long || v.LastTask.Turn != v.Question.Turn {
				t.Fatalf("missing running long task: %+v", v.LastTask)
			}
			stopped = v.LastTask.Turn
			check(t, inbox.Stop(ctx, phone, chat, stopped))
			return
		}
		for _, m := range v.Items {
			if m.Running {
				return
			}
		}
		if !v.LastTask.Long || v.LastTask.Turn != stopped {
			t.Fatalf("lost mode on stop: %+v", v.LastTask)
		}
		settled = true
		done()
	})
	if !settled || !errors.Is(err, context.Canceled) {
		t.Fatalf("missing stopped task: %q %v", stopped, err)
	}
	for _, ch := range overview(t, ctx, phone).Chats {
		if ch.ID == chat.ID && ch.LastTask.Long && ch.LastTask.Turn == stopped {
			return
		}
	}
	t.Fatal("mode missing when reopening from the directory")
}
