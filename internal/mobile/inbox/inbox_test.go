package inbox

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type record = wire.Object

type script struct {
	views    []record
	watch    record
	commands []record
	reply    record
	fail     error
	lookup   string
}

func (s *script) Watch(ctx context.Context, args record, receive func(record)) error {
	s.watch = args
	for _, v := range s.views {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		receive(v)
	}
	return ctx.Err()
}

func (s *script) Command(ctx context.Context, cmd record) (record, error) {
	s.commands = append(s.commands, cmd)
	return s.reply, s.fail
}

func (s *script) Resolve(ctx context.Context, request string) (record, error) {
	s.lookup = request
	return s.reply, nil
}

func TestOverview(t *testing.T) {
	view := record{"connected": true, "session_lanes": record{"p": "waiting"}, "snapshot": record{
		"projects":  []record{{"id": "root", "name": "Root"}},
		"worktrees": []record{{"id": "other", "project": "root"}, {"id": "main", "project": "root", "main": true}},
		"teams":     []record{{"id": "team", "name": "Ops", "revision": 3}},
		"roles":     []record{{"id": "team", "name": "Individual", "revision": 2}},
		"sessions": []record{
			{"id": "p", "project": "root", "config": record{"silent": true}},
			{"id": "hidden", "archived": true},
			{"id": "child", "delegation": record{}},
			{"id": "review", "association": record{"namespace": "sailry-code", "kind": "owner_approval"}},
			{"id": "resource", "config": record{"resource": record{}}},
			{"id": "silent", "config": record{"silent": true}},
			{"id": "chat", "association": record{"namespace": "sailry-code", "kind": "squad_desk", "id": "team"},
				"activity": record{"attention": record{"unread": true}, "run": record{"turn": "t", "finished_ms": float64(1788767123698)}}},
			{"id": "chat"},
		},
	}}
	client := &script{views: []record{view, {"snapshot_unchanged": true, "connected": true}, view, {"connected": false}},
		reply: record{"data": []record{{"session": "chat", "turn": "t", "text": "last response"}}}}
	var views []Overview
	if err := Watch(t.Context(), client, func(o Overview) { views = append(views, o) }); err != nil {
		t.Fatal(err)
	}
	if len(views) != 4 || len(client.commands) != 1 || client.commands[0]["kind"] != "read_activity" {
		t.Fatalf("views %d, commands %#v", len(views), client.commands)
	}
	if views[0].Chats[0].Preview != "" {
		t.Fatal("published overview mutated")
	}
	last := views[len(views)-1]
	if last.Connected || len(last.Chats) != 2 || len(last.Bots) != 2 || last.Projects[0]["worktree"] != "main" {
		t.Fatalf("overview %#v", last)
	}
	chat, project := last.Chats[0], last.Chats[1]
	if !chat.Group || chat.Title != "Ops" || chat.BotID != "team:team" || chat.Pending || !chat.Unread || chat.Updated.UnixMilli() != 1788767123698 || chat.Preview != "last response" || project.Unread || !project.Pending {
		t.Fatalf("chat %#v, project %#v", chat, project)
	}
}

func TestReadMarker(t *testing.T) {
	view := record{"connected": true, "snapshot": record{"page": record{"session": "chat"}}}
	client := &script{views: []record{{"connected": true}, view, view}}
	updates := 0
	err := Conversation(t.Context(), client, Chat{ID: "chat", Unread: true, attention: 12}, func([]Message) { updates++ })
	if err != nil || updates != 2 {
		t.Fatalf("observation returned %v after %d updates", err, updates)
	}
	if len(client.commands) != 0 {
		t.Fatal("an observer alone cannot tell if the user has seen the page")
	}
	if err := MarkRead(t.Context(), client, Chat{ID: "chat", Unread: true, attention: 12}); err != nil {
		t.Fatal(err)
	}
	if client.watch["session"] != "chat" || len(client.commands) != 1 || object(client.commands[0], "data")["expected_revision"] != int64(12) {
		t.Fatalf("%#v", client)
	}
}

func TestAdmissionAndStop(t *testing.T) {
	client := &script{fail: &wire.CommandError{Fault: protocol.Fault{Code: "outcome_unknown"}, Request: "original"}, reply: record{"kind": "queued_turn", "data": record{"id": "turn", "session": "chat", "revision": json.Number("9007199254740993")}}}
	overview := Overview{Bots: []Bot{{ID: "role:x", Name: "Test", revision: 3}}}
	chat, err := Create(t.Context(), client, overview, "role:x", "", "first")
	if err != nil || chat.ID != "chat" || client.lookup != "original" || len(client.commands) != 1 {
		t.Fatalf("create %#v, %v: %#v", chat, err, client)
	}
	start := object(client.commands[0], "data")
	if client.commands[0]["kind"] != "start_session" || object(start, "association")["kind"] != "bot_desk" || object(start, "role")["revision"] != int64(3) || object(start, "message")["text"] != "first" {
		t.Fatalf("start %#v", start)
	}
	client.fail = nil
	if err := Send(t.Context(), client, chat, "next"); err != nil {
		t.Fatal(err)
	}
	data := object(client.commands[1], "data")
	if client.commands[1]["kind"] != "queue_turn" || data["auto_start"] != true || data["expected_revision"] != int64(9007199254740993) {
		t.Fatalf("send %#v", client.commands[1])
	}
	if err := Stop(t.Context(), client, chat, "active", "active"); err != nil {
		t.Fatal(err)
	}
	if len(client.commands) != 3 || client.commands[2]["kind"] != "stop_turn" || object(client.commands[2], "data")["turn"] != "active" {
		t.Fatalf("stop %#v", client.commands)
	}
	if _, err := Create(t.Context(), client, overview, "", "missing", "first"); err == nil || len(client.commands) != 3 {
		t.Fatal("missing workspace submitted")
	}
	chat.status = "completed"
	client.fail = &wire.CommandError{Request: "different", Released: true}
	if err := Send(t.Context(), client, chat, "another"); !errors.Is(err, client.fail) || client.lookup != "original" || client.commands[3]["kind"] != "submit_turn" {
		t.Fatal("rejected submission retried")
	}
}

// Round-trip the controller payloads through the actual Harness codec. It
// selects a dedicated wire variant for directory conversations.
func TestHarnessCommands(t *testing.T) {
	const id = "0a415537-b569-4609-82aa-9bd0153b75b9"
	client := &script{reply: record{"kind": "queued_turn", "data": record{"id": id, "session": id, "revision": 3}}}
	overview := Overview{
		Bots:     []Bot{{ID: "role:" + id, revision: 2}, {ID: "team:" + id, Group: true, revision: 2}},
		Projects: []record{{"id": id, "worktree": id}},
	}
	for _, bot := range overview.Bots {
		if _, err := Create(t.Context(), client, overview, bot.ID, "", "Hi"); err != nil {
			t.Fatal(err)
		}
	}
	chat, err := Create(t.Context(), client, overview, "", id, "Hi")
	if err != nil {
		t.Fatal(err)
	}
	if err = Send(t.Context(), client, chat, "Second"); err != nil {
		t.Fatal(err)
	}
	chat.status = "completed"
	if err = Send(t.Context(), client, chat, "Third"); err != nil {
		t.Fatal(err)
	}
	if err = Stop(t.Context(), client, chat, id); err != nil {
		t.Fatal(err)
	}
	for i, cmd := range client.commands {
		var decoded protocol.Command
		if err := json.Unmarshal([]byte(wire.Encode(cmd)), &decoded); err != nil {
			t.Fatalf("%v: %v", cmd, err)
		}
		var encoded record
		if err := json.Unmarshal([]byte(wire.Encode(decoded)), &encoded); err != nil {
			t.Fatal(err)
		}
		if i < 2 && encoded["kind"] != "start_directory_session" {
			t.Fatalf("lost directory scope in %#v", encoded)
		}
	}
}

func TestReconnectRequiresExplicitSnapshotReuse(t *testing.T) {
	directory := record{"sessions": []record{{"id": "one", "revision": 3}}}
	client := &script{views: []record{
		{"connected": true, "snapshot": directory},
		{"connected": false},
		{"connected": true},
		{"connected": true, "snapshot_unchanged": true},
	}}
	var states []bool
	if err := Watch(t.Context(), client, func(v Overview) { states = append(states, v.Connected) }); err != nil {
		t.Fatal(err)
	}
	if len(states) != 3 || !states[0] || states[1] || !states[2] {
		t.Fatal("directory reuse requires an explicit confirmation", states)
	}
}
