package resources

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestFileEditConflictKeepsDraftUntilReload(t *testing.T) {
	v, h := open(t, "files", object{"kind": "directory", "data": object{"path": ""}})
	h.result = object{"kind": "file_content", "data": object{"path": "notes.md", "text": "Before", "revision": "v1", "truncated": false}}
	v.openFile("notes.md")
	h.receive(t)
	v.editing, v.draft = true, "Local edit"
	h.err = &wire.CommandError{Fault: protocol.Fault{Code: "revision_conflict"}, Released: true}
	v.save()
	h.receive(t)
	if v.ask == nil || v.ask.button != "Reload" || v.pending != nil || v.issue != "" {
		t.Fatalf("unexpected state on conflict: %+v %q", v.ask, v.issue)
	}
	tt := ui.NewTester(v.Draw, 390, 844)
	tt.SetInsets(48, 0, 34, 0)
	tt.Frame()
	tt.Advance(350 * time.Millisecond)
	if !tt.HasText("File changed on the computer") || !tt.HasText("Save") {
		t.Fatal("conflict did not overlay the editor", tt.Texts())
	}
	if !v.Back() || !v.editing || !v.dirty() || v.draft != "Local edit" {
		t.Fatal("cancelling conflict lost local edits")
	}
	v.save()
	h.receive(t)
	h.err = &wire.CommandError{Fault: protocol.Fault{Code: "unavailable"}}
	accept(t, v)
	h.receive(t)
	h.last(t, "read_file")
	if !v.dirty() || !v.editing || v.draft != "Local edit" || v.issue == "" {
		t.Fatal("failed reload discarded edits")
	}
	v.editConflict()
	h.err = nil
	h.result = object{"kind": "file_content", "data": object{"path": "notes.md", "text": "Host edit", "revision": "v2", "truncated": false}}
	accept(t, v)
	h.receive(t)
	if v.dirty() || v.editing || v.draft != "Host edit" || v.file["revision"] != "v2" {
		t.Fatalf("bad reload: %v", v.file)
	}
}

func TestSampleConcurrentDocumentEditors(t *testing.T) {
	project := object{"id": "atlas", "sample": object{}}
	openEditor := func() *View {
		v := New(t.Context(), nil, project, "files", nil, func() {})
		t.Cleanup(v.Close)
		v.openFile("README.md")
		v.editing = true
		return v
	}
	first, second := openEditor(), openEditor()
	first.draft, second.draft = "first", "second"
	first.save()
	second.save()
	if second.ask == nil || second.draft != "second" || first.draft != "first" {
		t.Fatal("concurrent save overwrote another view")
	}
	accept(t, second)
	if second.editing || second.dirty() || second.draft != "first" {
		t.Fatal("reload did not read the current revision")
	}
}

func TestUnavailableFilesRetryAndBinarySize(t *testing.T) {
	v, h := open(t, "files", object{"kind": "directory", "data": object{"path": ""}})
	v.listing = nil
	h.err = &wire.CommandError{Fault: protocol.Fault{Code: "not_found"}}
	v.directory("", nil)
	h.receive(t)
	tt := ui.NewTester(v.Draw, 390, 844)
	tt.Frame()
	if !tt.HasText("Cannot read files") {
		t.Fatalf("missing unavailable state: %v", tt.Texts())
	}
	h.err = nil
	h.result = object{"kind": "directory", "data": object{"path": "", "entries": []object{{"name": "archive.zip", "kind": "file", "size": 8192}}}}
	if err := tt.Click("Retry"); err != nil {
		t.Fatal(err)
	}
	h.receive(t)
	tt.Frame()
	if err := tt.Click("archive.zip"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(350 * time.Millisecond)
	if v.file["binary"] != true || v.busy || v.issue != "" || !tt.HasText("8 KB") || !tt.HasText("Preview unavailable") {
		t.Fatal("unsupported file attempted a download or missing type and size", tt.Texts())
	}
	if h.last(t, "list_directory")["path"] != "" || h.downloads != 0 {
		t.Fatal("preview unexpectedly downloaded the binary")
	}
}
