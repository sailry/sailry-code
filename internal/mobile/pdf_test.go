package mobile

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func TestPDFStaging(t *testing.T) {
	root := t.TempDir()
	for _, data := range []string{"<html>untrusted", "%PD", ""} {
		file, err := stagePDF(t.Context(), root, "bad.pdf", func(_ context.Context, w io.Writer) error {
			_, err := io.WriteString(w, data)
			return err
		})
		if file != "" || err == nil {
			t.Fatal("invalid PDF was handed off")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	if _, err := stagePDF(ctx, root, "report.pdf", func(_ context.Context, w io.Writer) error {
		cancel()
		_, err := io.WriteString(w, "%PDF-1.7")
		return err
	}); err == nil {
		t.Fatal("accepted cancelled transfer")
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
		t.Fatal("leaked a failed transfer", files, err)
	}
	file, err := stagePDF(t.Context(), root, `../..\report`, func(_ context.Context, w io.Writer) error {
		_, err := io.WriteString(w, "%PDF-1.7\n")
		return err
	})
	if err != nil || filepath.Dir(filepath.Dir(file)) != root || !strings.HasPrefix(filepath.Base(filepath.Dir(file)), "sailry-pdf-") || filepath.Base(file) != "report.pdf" {
		t.Fatal(file, err)
	}
	if info, err := os.Stat(file); err != nil || info.Size() != 9 {
		t.Fatal(info, err)
	}
}

func TestPDFReconnectEnablesOpenWithoutDownloading(t *testing.T) {
	a, v := threadTester(t, 4)
	client := &attachmentClient{}
	a.client, a.demo, a.overview.Connected = client, nil, false
	file := func(revision string) inbox.Attachment {
		return inbox.Attachment{Item: wire.Object{"id": "report", "spec": wire.Object{"name": "report.pdf", "media_type": "application/pdf", "size": 20, "revision": revision}}}
	}
	live := file(strings.Repeat("a", 64))
	placeholder := file("")
	placeholder.Item["local_fingerprint"] = wire.AttachmentFingerprint(live.Item, nil)
	a.openMedia(placeholder, "turn", "tree")
	a.changed()
	v.Frame()
	check := func(disabled bool) {
		t.Helper()
		button, ok := v.AccessByRole(ui.RoleButton, "Open PDF")
		if !ok || button.Disabled != disabled || a.reader.loading || client.calls != 0 {
			t.Fatalf("open=%+v calls=%d texts=%v", button, client.calls, v.Texts())
		}
	}
	check(true)
	a.overview.Connected = true
	items := []inbox.Message{{ID: "msg", Files: []inbox.Attachment{file(strings.Repeat("b", 64))}}}
	a.thread.applyTimeline(inbox.Timeline{Connected: true, Items: items})
	a.changed()
	// A pending item cannot be rebound by incidental UI notifications.
	items[0].Files[0] = live
	for range 8 {
		a.changed()
	}
	v.Frame()
	check(true)
	parent := a.reader
	a.pushReader(parent.ctx, document.Source{Path: "child.md"})
	a.thread.applyTimeline(inbox.Timeline{Connected: true, Items: items})
	a.changed()
	if attachmentRevision(*parent.attachment) != "" {
		t.Fatal("covered reader was rebound")
	}
	a.dismissDocument()
	a.changed()
	v.Frame()
	check(false)
	tap(t, v, "Close")
	checkAppBindings(t, v)
}

func TestPDFOpenOnRequest(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	a.openThread(a.overview.Chats[4])
	a.client = &previewProbe{}
	a.overview.Connected = true
	a.openDocument(document.Source{Path: "folder/report.PDF", Worktree: "tree"}, "")
	screen := newTester(t, a.view, 320, 620)
	check := func() {
		t.Helper()
		screen.Frame()
		if a.reader == nil || a.reader.loading || a.reader.issue != nil || !screen.HasText("Open PDF") || !screen.HasText("Save attachment") {
			t.Fatal("PDF must wait for an explicit action", screen.Texts())
		}
		tap(t, screen, "Close")
		if a.reader != nil || a.thread == nil {
			t.Fatal("back did not restore the chat")
		}
	}
	check()
	f := inbox.Attachment{Item: wire.Object{"id": "report", "spec": wire.Object{"name": "report", "media_type": "application/pdf", "size": 20}}}
	a.openMedia(f, "turn", "tree")
	a.changed()
	check()
}
