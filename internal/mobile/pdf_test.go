package mobile

import (
	"context"
	"errors"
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

type pdfClient struct {
	wire.Client
	revision  string
	downloads int
}

func (c *pdfClient) Command(_ context.Context, req wire.Object) (wire.Object, error) {
	if req["kind"] == "cancel_file_transfer" {
		return nil, nil
	}
	return wire.Object{"kind": "file_download", "data": wire.Object{
		"worktree": "tree", "path": "docs/report.pdf", "size": 9, "stream": "pdf", "revision": c.revision,
	}}, nil
}

func (c *pdfClient) Download(_ context.Context, _ wire.Object, w io.Writer) error {
	c.downloads++
	_, err := io.WriteString(w, "%PDF-1.7\n")
	return err
}

func TestPDFSaveUsesOpenedRevision(t *testing.T) {
	a := newApp()
	a.host = t.Context()
	defer a.closeDocuments()
	client := &pdfClient{revision: strings.Repeat("a", 64)}
	a.client, a.overview.Connected = client, true
	a.openLink(nil, document.Origin{Worktree: "tree", Path: "docs/guide.md"}, "report.pdf")
	p := a.reader
	if p == nil || p.source.FileRevision != "" || p.loading {
		t.Fatal("expected an unopened plain PDF link")
	}
	revision, err := downloadDocument(p.ctx, client, p.source, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	a.finishPDF(p, revision, nil, func() error { return nil })
	if p.source.FileRevision != client.revision || p.issue != nil {
		t.Fatalf("PDF handoff: revision=%q issue=%v", p.source.FileRevision, p.issue)
	}
	client.revision = strings.Repeat("b", 64)
	if _, err := downloadDocument(p.ctx, client, p.source, io.Discard); !errors.Is(err, wire.ErrFileChanged) || client.downloads != 1 {
		t.Fatalf("save after replacement: err=%v downloads=%d", err, client.downloads)
	}
}

func TestPDFHandoffPreservesReaderIdentity(t *testing.T) {
	a := newApp()
	p := a.pushReader(t.Context(), document.Source{Path: "report.pdf"})
	defer a.closeDocuments()
	a.finishPDF(p, "new", nil, func() error { return document.ErrUnavailable })
	if p.issue != document.ErrUnavailable || p.source.FileRevision != "" {
		t.Fatal("failed handoff pinned a revision")
	}
	a.pushReader(p.ctx, document.Source{Path: "child.md"})
	a.finishPDF(p, "new", nil, func() error {
		t.Fatal("opened a covered reader")
		return nil
	})
	if p.source.FileRevision != "" {
		t.Fatal("covered reader pinned a revision")
	}
	a.dismissDocument()
	p.source.FileRevision = "published"
	a.finishPDF(p, "new", nil, func() error { return nil })
	if p.source.FileRevision != "published" {
		t.Fatal("replaced the publication stamp")
	}
	p.source, p.attachment = document.Source{}, &inbox.Attachment{}
	a.finishPDF(p, "new", nil, func() error { return nil })
	if p.source.FileRevision != "" {
		t.Fatal("assigned a file revision to an attachment")
	}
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
