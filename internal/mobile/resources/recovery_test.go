package resources

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func unknownWrite(released bool) error {
	return &wire.CommandError{Fault: protocol.Fault{Code: "outcome_unknown"}, Request: "original", Released: released}
}

func fileContent(text, revision string) object {
	return object{"kind": "file_content", "data": object{"path": "src/main.go", "revision": revision, "truncated": false, "text": text}}
}

func openSource(t *testing.T) (*View, *host) {
	t.Helper()
	v, h := open(t, "files", object{"kind": "directory", "data": object{"path": ""}})
	h.result = fileContent("old", strings.Repeat("a", 64))
	v.openFile("src/main.go")
	h.receive(t)
	return v, h
}

func TestUnknownSaveRequiresFreshRead(t *testing.T) {
	v, h := openSource(t)
	v.draft = "sent"
	h.err = unknownWrite(false)
	v.save()
	v.draft = "typed later"
	h.receive(t)
	h.err = unknownWrite(true)
	v.check()
	h.receive(t)
	if v.pending == nil || v.pending.request != "" || v.pending.apply != nil || h.resolved != "original" {
		t.Fatal("released request or callback retained")
	}
	h.resolved = ""
	p := v.pending
	v.save()
	v.openFile("other.md")
	if v.busy || !v.Back() || v.ask == nil || !v.Back() || v.pending != p {
		t.Fatal("stale write allowed or dismissal unlocked the editor")
	}
	v.check()
	h.receive(t)
	if v.pending != p || v.issue == "" || h.resolved != "" || h.last(t, "read_file")["path"] != v.path {
		t.Fatal("failed refresh cleared the original verification requirement")
	}
	h.err = nil
	h.result = fileContent("sent", "new")
	h.result["data"].(object)["truncated"] = true
	v.check()
	h.receive(t)
	if v.pending != p || v.draft != "typed later" {
		t.Fatal("accepted incomplete file")
	}
	h.result = fileContent("sent", "new")
	screen := ui.NewTester(v.Draw, 320, 600)
	screen.SetInsets(32, 0, 260, 0)
	screen.Frame()
	screen.Advance(320 * time.Millisecond)
	screen.Frame()
	screen.Advance(320 * time.Millisecond)
	screen.Frame()
	button, ok := screen.AccessByRole(ui.RoleButton, "Verified, refresh")
	if !ok || button.Disabled || button.Bounds.Y+button.Bounds.H > 340 {
		t.Fatalf("refresh hidden by keyboard: %v", button)
	}
	screen.ClickAt(button.Bounds.X+button.Bounds.W/2, button.Bounds.Y+button.Bounds.H/2)
	screen.Frame()
	h.receive(t)
	if v.pending != nil || v.draft != "typed later" || v.file["text"] != "sent" || v.file["revision"] != "new" || !v.dirty() || !v.editing {
		t.Fatal("verification lost newer edits or did not refresh the revision")
	}
	if len(h.calls) != 6 || h.last(t, "read_file")["worktree"] != v.tree || h.resolved != "" {
		t.Fatal("unnecessary command or stale receipt lookup")
	}
}

func TestUnknownSaveConflict(t *testing.T) {
	v, h := openSource(t)
	h.err = unknownWrite(true)
	v.draft = "local"
	v.save()
	h.receive(t)
	h.err = nil
	h.result = fileContent("changed elsewhere", "new")
	v.check()
	h.receive(t)
	if v.pending == nil || v.ask == nil || !v.Back() || v.draft != "local" || v.file["revision"] == "new" {
		t.Fatal("draft silently rebased on an unrelated edit")
	}
	v.save()
	if v.busy {
		t.Fatal("save enabled during conflict")
	}
	v.check()
	h.receive(t)
	accept(t, v)
	if v.pending != nil || v.draft != "changed elsewhere" || v.dirty() || v.file["revision"] != "new" {
		t.Fatal("explicit reload did not accept computer version")
	}
}

func TestUnknownDeleteRefreshesParent(t *testing.T) {
	v, h := openSource(t)
	h.result = object{"kind": "file_download", "data": object{"path": v.path, "worktree": v.tree, "size": 3, "revision": v.file["revision"], "stamp": strings.Repeat("c", 64), "stream": "stream"}}
	v.trash()
	h.receive(t)
	h.err = unknownWrite(true)
	accept(t, v)
	h.receive(t)
	v.trash()
	if v.pending == nil || v.canTrash() || v.busy || v.ask != nil {
		t.Fatal("delete allowed a second time")
	}
	h.err = nil
	h.result = object{"kind": "directory", "data": object{"path": "src", "entries": []object{}}}
	v.check()
	h.receive(t)
	if v.folder != "src" || v.pending != nil || v.file != nil || h.last(t, "list_directory")["path"] != "src" || h.resolved != "" {
		t.Fatal("delete did not refresh the actual parent directory")
	}
}

func TestUnknownIndexChangeInvalidatesDiff(t *testing.T) {
	status := func(kind, index string) object {
		return object{"kind": "native_module_result", "data": object{"output": object{"kind": kind, "branch": "main", "index_revision": index}}}
	}
	v, h := open(t, "git", status("ready", "old"))
	v.showDiff(sampleDiff())
	h.err = unknownWrite(true)
	v.stage()
	accept(t, v)
	h.receive(t)
	v.stage()
	v.inspect()
	if v.pending == nil || v.writable() || v.ask != nil || v.busy {
		t.Fatal("unverified index was actionable")
	}
	h.err = nil
	h.result = status("ready", "")
	v.check()
	h.receive(t)
	if v.pending == nil || v.writable() {
		t.Fatal("accepted invalid index")
	}
	h.result = status("unborn", "new")
	v.check()
	h.receive(t)
	latest := h.last(t, "call_native_module")
	if latest["action"] != "inspect_git" || latest["read_only"] != true || len(h.calls) != 4 || v.detailOpen() || !v.writable() || v.guard()["expected_index"] != "new" {
		t.Fatal("old diff or guard reused after verification")
	}
}

func TestAbsentRequestLeavesDraftEditable(t *testing.T) {
	v, h := openSource(t)
	v.draft = "draft"
	h.err = unknownWrite(false)
	v.save()
	h.receive(t)
	h.err = &wire.CommandError{Fault: protocol.Fault{Code: "unavailable"}, Released: true}
	v.check()
	h.receive(t)
	if v.pending != nil || !v.dirty() || len(h.calls) != 3 || h.resolved != "original" {
		t.Fatal("not-admitted request must not be replayed or leave a verification gate")
	}
}

type failedForward struct{ *host }

func (h failedForward) Forward(ctx context.Context, _ int) (int, error) {
	h.forwarded = ctx
	return 0, errors.New("listener unavailable")
}

func TestForwardFailuresReleaseOnlyTheirListener(t *testing.T) {
	v, h := open(t, "ports", nil)
	v.port = "3000"
	v.forward()
	h.receive(t)
	first := h.forwarded
	v.client = failedForward{h}
	v.port = "8000"
	v.forward()
	v.forward()
	h.receive(t)
	if v.pending != nil || v.busy || len(v.mappings) != 1 || first.Err() != nil || h.forwarded.Err() == nil || v.issue == "" {
		t.Fatal("failed forwarding left a pending command or cancelled the existing port")
	}
	v.stopMapping(v.mappings[0])
	accept(t, v)
	if first.Err() == nil || len(v.mappings) != 0 || len(h.calls) != 0 {
		t.Fatal("forwarding did not close independently of command receipts")
	}
}

// A successful catalog refresh alone is not a new index guard.
func TestUnknownWorktreeChecksCatalogAndIndex(t *testing.T) {
	project, source, target := protocol.NewWorktreeID().String(), protocol.NewWorktreeID().String(), protocol.NewWorktreeID().String()
	tree := func(id, dir string) object { return object{"id": id, "project": project, "path": dir} }
	output := func(data object) object {
		return object{"kind": "native_module_result", "data": object{"output": data}}
	}
	v, h := open(t, "git", output(object{"kind": "ready", "head": strings.Repeat("a", 40), "index_revision": "old"}))
	v.project, v.tree, v.tab, v.menu, v.newBranch = project, source, 3, "gitTree", "requested"
	v.register(tree(source, "/main"))
	h.err = unknownWrite(true)
	v.createWorktree()
	accept(t, v)
	h.receive(t)
	h.err = nil
	h.result = object{"kind": "project_catalog", "data": object{"worktrees": []object{tree(source, "/main"), tree(target, "/second"), {"id": "foreign", "project": "other"}}}}
	v.check()
	// Install the next response after the previous command has reached the
	// UI queue, before its callback can issue another read.
	next := func(reply object) {
		t.Helper()
		select {
		case update := <-h.updates:
			h.result = reply
			update()
			if !v.busy || v.pending == nil || v.writable() {
				t.Fatal("released write gate before refresh finished")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("missing verification read")
		}
	}
	next(output(object{"entries": []object{{"path": "/second", "branch": "actual"}}}))
	next(output(object{"kind": "ready", "index_revision": "updated"}))
	h.receive(t)
	if len(v.trees) != 2 || v.trees[1]["branch"] != "actual" || v.newBranch != "" || v.detailOpen() || v.tab != 3 || v.guard()["expected_index"] != "updated" {
		t.Fatal("unverified worktree label, project leak or stale creation form")
	}
	if len(h.calls) != 5 || h.calls[2]["kind"] != "read_worktree_catalog" || h.calls[3]["data"].(object)["read_only"] != true || h.last(t, "call_native_module")["read_only"] != true {
		t.Fatal("creation was replayed or refresh was not read-only")
	}
}
