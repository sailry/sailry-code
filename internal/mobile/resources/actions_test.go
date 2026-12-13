package resources

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func accept(t *testing.T, v *View) {
	t.Helper()
	if v.ask == nil || v.busy {
		t.Fatal("missing confirmation")
	}
	apply := v.ask.apply
	v.ask = nil
	apply()
}

func TestTrashSafeguards(t *testing.T) {
	v, h := open(t, "files", object{"kind": "directory", "data": object{"path": ""}})
	rev, stamp := strings.Repeat("a", 64), strings.Repeat("c", 64)
	name := "src/notes.md"
	h.result = object{"kind": "file_content", "data": object{"path": name, "text": "same", "revision": rev, "truncated": false}}
	v.openFile(name)
	h.receive(t)
	v.draft = "draft"
	v.trash()
	if v.busy || v.ask != nil {
		t.Fatal("trashing while unsaved")
	}
	v.draft = "same"
	desc := object{"path": name, "worktree": v.tree, "stream": "id", "size": 4, "revision": strings.Repeat("b", 64), "stamp": stamp}
	h.result = object{"kind": "file_download", "data": desc}
	v.trash()
	h.receive(t)
	if v.ask != nil || v.issue == "" || h.calls[len(h.calls)-1]["kind"] != "cancel_file_transfer" {
		t.Fatal("stale stamp accepted or stream leaked")
	}
	desc["revision"] = rev
	v.trash()
	h.receive(t)
	v.draft = "new edits"
	accept(t, v)
	if v.busy {
		t.Fatal("lost edits while confirming")
	}
	v.draft = "same"
	v.trash()
	h.receive(t)
	if !v.Back() || v.ask != nil || v.busy || v.file == nil {
		t.Fatal("back should cancel")
	}
	v.trash()
	h.receive(t)
	h.err = errors.New("host refused")
	accept(t, v)
	v.trash()
	h.receive(t)
	call := h.last(t, "trash_file")
	if call["path"] != name || call["expected_revision"] != rev || call["expected_stamp"] != stamp || v.file == nil || v.issue == "" {
		t.Fatal(call)
	}
}

func TestProjectWorktreeScopes(t *testing.T) {
	project, source, target, foreign := protocol.NewWorktreeID().String(), protocol.NewWorktreeID().String(), protocol.NewWorktreeID().String(), protocol.NewWorktreeID().String()
	current := object{"project": project, "id": source, "main": true, "path": "/source"}
	other := object{"project": "other", "id": foreign, "path": "/foreign"}
	scope := object{"id": project, "worktree": source, "worktrees": []object{current, current, other}}
	out := object{"kind": "native_module_result", "data": object{"output": object{"kind": "ready", "head": "0123456789012345678901234567890123456789", "index_revision": "index"}}}
	h := &host{updates: make(chan func(), 5), result: out}
	v := New(t.Context(), h, scope, "git", func(f func()) { h.updates <- f }, func() {})
	defer v.Close()
	h.receive(t)
	v.switchTree(foreign)
	if v.tree != source || len(v.trees) != 1 || v.busy {
		t.Fatal("foreign tree selected")
	}
	v.newBranch = "topic"
	v.createWorktree()
	h.result = object{"kind": "worktree", "data": object{"id": target, "project": project, "path": "/target"}}
	accept(t, v)
	h.receive(t)
	h.receive(t)
	cmd := h.calls[1]
	if err := json.Unmarshal([]byte(wire.Encode(cmd)), &protocol.Command{}); err != nil {
		t.Fatal(err)
	}
	data := cmd["data"].(object)
	if cmd["kind"] != "create_managed_worktree" || data["project"] != project || data["source"] != source || data["include_changes"] != false || data["expected_index"] != "index" || data["branch"] != "topic" || len(v.trees) != 2 {
		t.Fatal(cmd, v.trees)
	}
	v.file, v.draft = object{"text": "saved"}, "edits"
	v.switchTree(target)
	if v.tree != source || !v.dirty() {
		t.Fatal("worktree switch lost edits")
	}
	v.leaveFile()
	h.result = out
	v.switchTree(target)
	h.receive(t)
	if v.tree != target || h.last(t, "call_native_module")["input"].(object)["worktree"] != target {
		t.Fatal("old scope in use")
	}
}

func TestDiscardVerifiesReviewedFile(t *testing.T) {
	entry := object{"path": "README.md", "unstaged": "modified", "untracked": false, "conflicted": false}
	status := object{"index_revision": "index", "branch": "main", "head": "0123456789012345678901234567890123456789", "entries": []object{entry}}
	reply := func(data object) object {
		return object{"kind": "native_module_result", "data": object{"output": data}}
	}
	v, h := open(t, "git", reply(status))
	d := sampleDiff()
	d["binary"], d["truncated"] = false, false
	v.showDiff(d)
	for _, key := range []string{"conflicted", "staged"} {
		entry[key] = true
		v.discard()
		if v.ask != nil {
			t.Fatal("unsafe discard", key)
		}
		entry[key] = false
	}
	delete(entry, "staged")
	changed := sampleDiff()
	changed["text"] = "new edits"
	changed["binary"], changed["truncated"] = false, false
	h.result = reply(changed)
	v.discard()
	accept(t, v)
	h.receive(t)
	if v.issue == "" || v.busy || h.last(t, "call_native_module")["action"] != "read_git_diff" {
		t.Fatal("stale diff discarded")
	}
	h.result = reply(d)
	v.discard()
	accept(t, v)
	h.receive(t)
	h.receive(t)
	h.receive(t)
	data := h.calls[len(h.calls)-2]["data"].(object)
	input := data["input"].(object)
	if err := json.Unmarshal([]byte(wire.Encode(input)), &protocol.CommandRunGitActionPayload{}); err != nil {
		t.Fatal(err)
	}
	if data["action"] != "run_git_action" || input["expected_index"] != "index" || wire.Encode(input["action"]) != `{"discard":{"paths":["README.md"]}}` {
		t.Fatal(data)
	}
}

func TestNarrowFileEditorAndConfirmation(t *testing.T) {
	v, h := open(t, "files", object{"kind": "directory", "data": object{"path": ""}})
	h.result = object{"kind": "file_content", "data": object{"path": "notes.md", "text": "hello", "truncated": false, "revision": "rev"}}
	v.openFile("notes.md")
	h.receive(t)
	tt := ui.NewTester(v.Draw, 320, 350)
	tt.SetDark(true)
	tt.Frame()
	touch := func(label string) {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok || r.X < 0 || r.Y < 0 || r.X+r.W > 320 || r.Y+r.H > 350 {
			t.Fatalf("%s clipped: %v", label, r)
		}
		x, y := r.X+r.W/2, r.Y+r.H/2
		tt.FingerDown(x, y)
		tt.FingerUp(x, y)
		tt.Frame()
	}
	touch("More")
	touch("Edit")
	tt.ClickAt(40, 100)
	tt.Type("x")
	tt.Frame()
	if !v.dirty() {
		t.Fatalf("editor inactive: %v", tt.Texts())
	}
	h.result = object{"kind": "file_written", "data": object{"path": "notes.md", "revision": "rev2"}}
	touch("Save")
	h.receive(t)
	if v.dirty() || v.editing {
		t.Fatal("save failed")
	}
	v.confirm("Proceed?", strings.Repeat("a very long line\n", 150), func() { t.Fatal("unintended confirm") })
	tt.Frame()
	touch("Cancel")
	if v.ask != nil {
		t.Fatal("confirmation not cancelled")
	}
}

func TestDisplayLongLines(t *testing.T) {
	s := strings.Repeat("long 🌐", 100000)
	lines := displayLines(s)
	for _, l := range lines {
		if !utf8.ValidString(l) || len(l) > 1024 {
			t.Fatalf("invalid chunk %v", len(l))
		}
	}
	if strings.Join(lines, "") != s {
		t.Fatal("lost display text")
	}
}
