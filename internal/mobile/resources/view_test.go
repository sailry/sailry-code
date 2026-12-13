package resources

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type host struct {
	wire.Client
	calls     []object
	result    object
	err       error
	resolved  string
	forwarded context.Context
	downloads int
	updates   chan func()
}

func (h *host) Command(ctx context.Context, cmd object) (object, error) {
	h.calls = append(h.calls, cmd)
	return h.result, h.err
}
func (h *host) Resolve(ctx context.Context, id string) (object, error) {
	h.resolved = id
	return h.result, h.err
}
func (h *host) Forward(ctx context.Context, port int) (int, error) {
	h.forwarded = ctx
	return 51234, nil
}
func (h *host) Download(ctx context.Context, desc object, w io.Writer) error {
	h.downloads++
	return nil
}
func (h *host) receive(t *testing.T) {
	t.Helper()
	select {
	case update := <-h.updates:
		update()
	case <-time.After(3 * time.Second):
		t.Fatal("missing update")
	}
}
func (h *host) last(t *testing.T, kind string) object {
	t.Helper()
	call := h.calls[len(h.calls)-1]
	if err := json.Unmarshal([]byte(wire.Encode(call)), &protocol.Command{}); err != nil || call["kind"] != kind {
		t.Fatalf("invalid command %v, err=%v", call, err)
	}
	return call["data"].(object)
}
func open(t *testing.T, section string, result object) (*View, *host) {
	h := &host{updates: make(chan func(), 5), result: result}
	v := New(t.Context(), h, object{"worktree": protocol.NewWorktreeID().String()}, section, func(update func()) { h.updates <- update }, func() {})
	t.Cleanup(v.Close)
	if v.busy {
		h.receive(t)
	}
	return v, h
}

func TestDemoNavigation(t *testing.T) {
	for _, section := range []string{"files", "git", "ports"} {
		t.Run(section, func(t *testing.T) {
			v := New(t.Context(), nil, nil, section, nil, func() {})
			defer v.Close()
			screen := ui.NewTester(v.Draw, 375, 720)
			screen.SetDark(true)
			screen.Frame()
			click := func(label string) {
				t.Helper()
				if err := screen.Click(label); err != nil {
					t.Fatalf("%s: %v (%v)", label, err, screen.Texts())
				}
				screen.Frame()
			}
			switch section {
			case "files":
				click("README.md")
				if v.file == nil || v.editable() || !v.Back() {
					t.Fatal("demo file was missing or editable")
				}
			case "git":
				click("History")
				click("Update documentation")
				click("README.md")
				if v.diff == nil || v.commit == nil || v.writable() || !v.Back() || v.diff != nil || v.commit == nil || !v.Back() {
					t.Fatal("invalid commit navigation")
				}
			}
			if v.Back() {
				t.Fatal("expected to exit")
			}
		})
	}
}
func TestFileSaveAndResolve(t *testing.T) {
	v, h := open(t, "files", object{"kind": "directory", "data": object{"path": ""}})
	h.last(t, "list_directory")
	v.openFile("../outside")
	if v.busy {
		t.Fatal("invalid path opened")
	}
	h.result = object{"kind": "file_content", "data": object{"path": "notes", "text": "start\n", "revision": "rev", "truncated": false}}
	v.openFile("notes")
	h.receive(t)
	h.last(t, "read_file")
	if !v.editable() || v.dirty() {
		t.Fatal(v.file)
	}
	v.draft = "submitted"
	if !v.Back() || v.ask == nil || !v.Back() {
		t.Fatal("edits discarded without confirmation")
	}
	h.err = &wire.CommandError{Fault: protocol.Fault{Code: "outcome_unknown"}, Request: "lookup"}
	v.save()
	v.save()
	if !v.Back() || !v.writing {
		t.Fatal("write cancelled by navigation")
	}
	v.draft = "next"
	h.receive(t)
	data := h.last(t, "write_file")
	if data["expected_revision"] != "rev" || data["text"] != "submitted" || v.pending == nil {
		t.Fatal(data)
	}
	v.save()
	if v.busy {
		t.Fatal("pending save replayed")
	}
	h.err = nil
	h.result = object{"kind": "file_written", "data": object{"path": "notes", "revision": "rev2"}}
	v.check()
	h.receive(t)
	if len(h.calls) != 3 || h.resolved != "lookup" || !v.dirty() || v.file["text"] != "submitted" || v.file["revision"] != "rev2" {
		t.Fatal(v.file)
	}
	v.file["truncated"] = true
	v.save()
	if v.busy || v.editable() {
		t.Fatal("partial file may not be saved")
	}
	v.leaveFile()
	h.result = object{"kind": "search_results", "data": object{"matches": []object{{"path": "notes"}}}}
	v.query = "notes"
	v.search()
	h.receive(t)
	h.last(t, "search_files")
}

func TestGitGuards(t *testing.T) {
	const head = "0123456789012345678901234567890123456789"
	status := object{"kind": "ready", "branch": "main", "head": head, "index_revision": "index"}
	hresult := object{"kind": "native_module_result", "data": object{"output": status}}
	v, h := open(t, "git", hresult)
	h.last(t, "call_native_module")
	check := func(action string, payload any) object {
		t.Helper()
		if v.busy || v.ask == nil {
			t.Fatal("expected confirmation", action)
		}
		apply := v.ask.apply
		v.ask = nil
		apply()
		h.receive(t)
		h.receive(t) // refresh after a successful mutation
		d := h.calls[len(h.calls)-2]["data"].(object)
		if d["action"] != action || d["read_only"] != false {
			t.Fatal(d)
		}
		input := d["input"].(object)
		if err := json.Unmarshal([]byte(wire.Encode(input)), payload); err != nil {
			t.Fatalf("%v: %v", input, err)
		}
		if input["expected_head"] != head || input["expected_index"] != "index" || input["worktree"] != v.tree {
			t.Fatal(input)
		}
		return input
	}
	v.showDiff(sampleDiff())
	v.stage()
	check("update_git_index", &protocol.CommandUpdateGitIndexPayload{})
	v.message = " update "
	v.commitStaged()
	input := check("create_git_commit", &protocol.CommandCreateGitCommitPayload{})
	if input["expected_branch"] != "main" || input["message"] != "update" || v.message != "" {
		t.Fatal(input)
	}
	v.branch = object{"current": false, "remote": true, "commit": head, "name": "feature"}
	v.branchAction("switch", "Switch")
	if v.ask != nil {
		t.Fatal("offered remote branch switch")
	}
	v.branch["remote"] = false
	v.branchAction("switch", "Switch")
	check("switch_git_branch", &protocol.CommandSwitchGitBranchPayload{})
	v.branches = object{"current": "main", "sync": object{"upstream": "origin/main"}}
	v.syncBranch("push", "Push")
	data := check("run_git_action", &protocol.CommandRunGitActionPayload{})
	opts := data["action"].(object)["push"].(object)
	if opts["force"] != false || opts["publish"] != false {
		t.Fatal(opts)
	}
}

func TestPorts(t *testing.T) {
	v, h := open(t, "ports", nil)
	v.port = "65536"
	v.forward()
	if v.busy || v.issue == "" {
		t.Fatal("invalid port accepted")
	}
	v.port = "3000"
	v.forward()
	h.receive(t)
	if len(v.mappings) != 1 || v.mappings[0].url() != "http://127.0.0.1:51234" {
		t.Fatal(v.mappings)
	}
	v.port = "3000"
	v.forward()
	if v.busy || v.issue == "" || !v.Back() || v.ask == nil {
		t.Fatal("duplicate port or unconfirmed exit")
	}
	v.Close()
	if h.forwarded.Err() == nil {
		t.Fatal("forwarding leaked")
	}
}

func TestDownloadRejectsMismatchedFile(t *testing.T) {
	v, h := open(t, "ports", nil)
	desc := object{"worktree": v.tree, "stream": "id", "size": 12, "path": "b", "revision": strings.Repeat("a", 64)}
	h.result = object{"kind": "file_download", "data": desc}
	if _, err := v.download("a", "", io.Discard); err == nil || h.downloads != 0 || h.calls[len(h.calls)-1]["kind"] != "cancel_file_transfer" {
		t.Fatal(h.calls)
	}
	desc["path"] = "a"
	if _, err := v.download("a", "", io.Discard); err != nil || h.downloads != 1 {
		t.Fatal(err)
	}
}

func TestCancelledPageIgnoresQueuedUpdate(t *testing.T) {
	v, h := open(t, "ports", nil)
	h.result = object{"kind": "directory", "data": object{"path": "src"}}
	v.directory("src", nil)
	select {
	case apply := <-h.updates:
		v.Close()
		apply()
		if v.folder != "" {
			t.Fatal("released view updated")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("missing update")
	}
}
