package mobile

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func TestMarkupAttachmentAndPublicationStack(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	a.openThread(a.overview.Chats[4])
	a.thread.draft = "Keep draft"
	a.openMedia(sampleAttachment("files"), "turn", "tree")
	parent := a.reader
	screen := ui.NewTester(a.view, 390, 844)
	screen.SetInsets(48, 0, 34, 0)
	screen.Frame()
	if r, ok := screen.Find("Source"); !ok || r.Y < 48 || r.Y > 85 || !screen.HasText("Save attachment") {
		t.Fatal("missing full-page Markdown attachment", screen.Texts())
	}
	tap(t, screen, "Source")
	if !parent.view.ShowSource {
		t.Fatal("attachment source did not open")
	}
	child := a.pushReader(parent.ctx, document.Source{ArtifactID: "report", Revision: 2, Name: "Report"})
	child.content = document.Content{Format: document.HTML, Text: "<h1>Report</h1>"}
	screen.Frame()
	tap(t, screen, "Source")
	if !screen.HasText(child.content.Text) || !screen.HasText("Save attachment") {
		t.Fatal("HTML source or original save action missing", screen.Texts())
	}
	tap(t, screen, "Close")
	if a.reader != parent || child.ctx.Err() == nil || !parent.view.ShowSource || !screen.HasText("Preview") {
		t.Fatal("back lost the attachment or source mode")
	}
	tap(t, screen, "Preview")
	tap(t, screen, "Close")
	if a.reader != nil || a.thread.draft != "Keep draft" {
		t.Fatal("reader changed the parent conversation")
	}
}

func TestMarkupOversizePages(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	a.openThread(a.overview.Chats[4])
	f := inbox.Attachment{Item: wire.Object{"id": "report", "spec": wire.Object{"name": "report.html", "media_type": "text/html", "size": document.MaxHTML + 1}}}
	a.openMedia(f, "turn", "tree")
	screen := ui.NewTester(a.view, 390, 844)
	if !screen.HasText(document.HTML.LimitMessage()) || screen.HasText("Source") {
		t.Fatal("missing attachment limit", screen.Texts())
	}
	a.back()
	p := a.pushReader(a.thread.ctx, document.Source{Path: "guide.md"})
	p.issue = document.ErrPreviewTooLarge
	screen.Frame()
	if !screen.HasText(document.Markdown.LimitMessage()) || !screen.HasText("Save attachment") || screen.HasText("Retry preview") {
		t.Fatal("missing link limit or incorrect recovery action", screen.Texts())
	}
}
