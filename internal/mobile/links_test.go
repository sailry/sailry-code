package mobile

import (
	"context"
	"testing"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func TestSessionLinkReturnsToTranscript(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	const session = "c09b1964-66ab-4c0d-90b0-47666d4504aa"
	a.overview.Chats[0].ID = session
	a.openThread(a.overview.Chats[0])
	th := a.thread
	th.draft = "Keep this draft"
	for _, menu := range []string{"artifacts", "attachment"} {
		var ctx context.Context
		if menu == "attachment" {
			a.openMedia(sampleAttachment("files"), "turn", "tree")
			ctx = a.reader.ctx
		} else {
			var cancel context.CancelFunc
			ctx, cancel = context.WithCancel(th.ctx)
			th.menu = menu
			th.artifacts = &artifactsPage{cancel: cancel}
		}
		child := a.pushReader(ctx, document.Source{Session: session})
		a.openLink(nil, document.Origin{Session: session}, "sailry-session://"+session)
		if a.reader != nil || th.menu != "" || ctx.Err() == nil || child.ctx.Err() == nil || th.artifacts != nil {
			t.Fatalf("session link left %q active", menu)
		}
		if a.thread != th || th.ctx.Err() != nil || th.draft != "Keep this draft" || a.page != chat {
			t.Fatal("session navigation replaced the active conversation")
		}
	}
}

func TestMessageInlineImageMenu(t *testing.T) {
	a, v := threadTester(t, 2)
	photo := sampleAttachment("photos")
	photo.Reference = "render/0"
	th := a.thread
	th.items = []inbox.Message{{ID: "inline", Turn: "t", Text: "Picture\n\n![Chart](sailry-image:render/0)", Files: []inbox.Attachment{photo}}}
	th.draft = "keep me"
	a.changed()
	v.Frame()
	v.Advance(time.Second)
	r, ok := v.Find("Chart")
	if !ok {
		t.Fatal(v.Texts())
	}
	p := r.Center()
	testFingerDown(v, p.X, p.Y)
	v.Advance(time.Second)
	testFingerUp(v, p.X, p.Y)
	v.Advance(300 * time.Millisecond)
	if a.reader != nil || th.menu != "" || th.selection != nil || v.HasExactText(i18n.T("common_copy")) || !v.HasExactText(i18n.T("image_copy")) {
		t.Fatal("image press became a text hold or preview", th.menu, th.selection, v.Texts())
	}
	tap(t, v, i18n.T("message_quote"))
	if th.quote == nil || th.quote.image == nil || th.quote.image.Reference != photo.Reference || th.draft != "keep me" {
		t.Fatal("wrong image or lost draft")
	}
	o := document.Origin{Session: th.chat.ID, Turn: "other"}
	if _, ok := th.referencedImage(o, photo.Reference); ok {
		t.Fatal("matched image from another turn")
	}
	o.Session, o.Turn = "other", "t"
	if _, ok := th.referencedImage(o, photo.Reference); ok {
		t.Fatal("matched image from another session")
	}
}

func TestGeneratedImageLinkPreservesReaderAndTurn(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	a.openThread(a.overview.Chats[0])
	th := a.thread
	th.draft = "Preserve this text"
	photo := sampleAttachment("photos")
	photo.Reference = "render/0"
	other := sampleAttachment("files")
	other.Reference = photo.Reference
	th.items = []inbox.Message{
		{Turn: "unrelated", Files: []inbox.Attachment{other}},
		{Turn: "current", Files: []inbox.Attachment{photo}},
	}
	o := document.Origin{Session: th.chat.ID, Turn: "current", Worktree: "tree", Path: "guide.md"}
	guide := a.pushReader(th.ctx, document.Source{Session: o.Session, Turn: o.Turn, Worktree: o.Worktree, Path: o.Path})
	guide.view.Anchor = "screenshots"
	th.menu = "artifacts"
	a.openLink(nil, o, "sailry-image:render/0")
	nested := a.reader
	if nested == guide || nested.from != guide || nested.attachment == nil || nested.attachment.Name() != photo.Name() || nested.source.Turn != o.Turn || nested.source.Worktree != o.Worktree || guide.ctx.Err() != nil {
		t.Fatal("the image link did not keep the source document or resolve its turn")
	}
	guide.issue = wire.ErrFileChanged
	a.loadDocument(guide)
	a.saveDocument(guide)
	if guide.loading || guide.saving || guide.issue != wire.ErrFileChanged || a.reader != nested {
		t.Fatal("covered reader accepted stale retry or save")
	}
	a.back()
	if nested.ctx.Err() == nil || a.reader != guide || guide.ctx.Err() != nil || guide.view.Anchor != "screenshots" || th.menu != "artifacts" || th.draft != "Preserve this text" || a.transcriptVisible() {
		t.Fatal("back from a generated image must preserve its document, menu and draft")
	}
	o.Turn = "missing"
	a.openLink(nil, o, "sailry-image:render/0")
	if a.reader != guide {
		t.Fatal("an image from a different turn was opened")
	}
	a.back()
	if a.reader != nil || guide.ctx.Err() == nil || th.menu != "artifacts" {
		t.Fatal("closing the guide did not return to the artifact list")
	}
}

func TestNestedLinksKeepDocumentAndTurnIdentity(t *testing.T) {
	a := newApp()
	d := document.Source{Session: "chat", Worktree: "tree", Path: "guide.md", FileRevision: "first"}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	guide := &linkedDocument{ctx: ctx, cancel: cancel, source: d}
	child, closeChild := context.WithCancel(ctx)
	defer closeChild()
	a.reader = &linkedDocument{ctx: child, cancel: closeChild, from: guide, source: document.Source{Session: "chat", Worktree: "tree", Path: "notes.md"}}
	for _, other := range []document.Source{
		{Session: "other", Worktree: "tree", Path: "guide.md"},
		{Session: "chat", Worktree: "another-tree", Path: "guide.md"},
		{Session: "chat", Worktree: "tree", Path: "guide.md", FileRevision: "second"},
	} {
		if a.resumeDocument(other, "") {
			t.Fatalf("resumed a different reference: %+v", other)
		}
	}
	d.Name, d.FileRevision = "Alias", ""
	if !a.resumeDocument(d, "details") || a.reader != guide || child.Err() == nil || ctx.Err() != nil || guide.view.Anchor != "details" || guide.source.FileRevision != "first" {
		t.Fatal("a link back to the first file lost its revision or reader")
	}

	origin := document.Origin{Session: "chat", Turn: "second"}
	item := func(session, turn string, rev uint32) inbox.Message {
		return inbox.Message{Turn: turn, Deliveries: []inbox.Publication{{Session: session, Turn: turn, ArtifactID: "page", Revision: rev}}}
	}
	messages := []inbox.Message{item("chat", "first", 1), item("chat", "second", 2), item("chat", "latest", 3)}
	a.thread = &thread{chat: inbox.Chat{ID: "chat"}, items: messages}
	if got := a.links(t.Context(), origin).Artifact("page"); got.Turn != "second" || got.Revision != 2 {
		t.Fatalf("wrong turn: %+v", got)
	}
	origin.Turn = "missing"
	if got := a.links(t.Context(), origin).Artifact("page"); got.Revision != 0 || got.Session != "chat" || got.ArtifactID != "page" {
		t.Fatalf("guessed a revision: %+v", got)
	}
}

func TestReaderDoesNotAcknowledgeHiddenMessages(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	a.openThread(a.overview.Chats[0])
	ctx, cancel := context.WithCancel(a.thread.ctx)
	defer cancel()
	a.reader = &linkedDocument{ctx: ctx, cancel: cancel}
	child, dismiss := context.WithCancel(ctx)
	defer dismiss()
	a.reader = &linkedDocument{ctx: child, cancel: dismiss, from: a.reader}
	a.back()
	if a.transcriptVisible() || child.Err() == nil || ctx.Err() != nil {
		t.Fatal("closing a nested preview revealed the transcript")
	}
	a.back()
	if !a.transcriptVisible() || ctx.Err() == nil {
		t.Fatal("back did not restore visible transcript")
	}
	ctx, cancel = context.WithCancel(a.thread.ctx)
	defer cancel()
	a.reader = &linkedDocument{ctx: ctx, cancel: cancel}
	a.jumpChat(a.overview.Chats[1].ID)
	if a.reader != nil || ctx.Err() == nil || !a.transcriptVisible() {
		t.Fatal("the next conversation inherited another reader")
	}
}

func TestLinkedTaskReturnsToReaderAndCancelsOnSwitch(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	a.openThread(a.overview.Chats[0])
	a.thread.draft = "Not sent"
	a.push("tasks", nil)
	parent := a.panel
	ctx, cancel := context.WithCancel(parent.ctx)
	defer cancel()
	reader := &linkedDocument{ctx: ctx, cancel: cancel}
	a.reader = reader
	a.push("tasks", wire.Object{"openTask": int64(7)})
	nested := a.panel
	if parent == nested || a.reader != nil || ctx.Err() != nil || nested.parent != parent {
		t.Fatal("linked task did not suspend the reader")
	}
	a.pop()
	if nested.ctx.Err() == nil || a.panel != parent || a.reader != reader || ctx.Err() != nil || a.page != details {
		t.Fatal("back lost the original task or document")
	}
	a.push("tasks", wire.Object{"openTask": int64(9)})
	a.closePanels()
	if a.panel != nil || a.reader != nil || parent.ctx.Err() == nil || ctx.Err() == nil || a.page != chat || a.thread.draft != "Not sent" {
		t.Fatal("closing the task stack lost the draft or leaked its reader")
	}
}
