package mobile

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/local"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestQuoteDraftCancelAndSend(t *testing.T) {
	a, v := threadTester(t, 4)
	th := a.thread
	before := len(th.items)
	th.draft = "keep this draft"
	a.quoteText("selected\r\nsecond line")
	a.changed()
	v.Frame()
	if th.draft != "keep this draft" || len(th.items) != before || !v.HasText("selected second line") {
		t.Fatal("quote replaced draft or sent immediately", v.Texts())
	}
	tap(t, v, "Remove quote")
	if th.quote != nil || th.draft != "keep this draft" || len(th.items) != before {
		t.Fatal("quote cancellation changed the draft")
	}
	a.quoteImage(sampleAttachment("photos"))
	a.changed()
	v.Frame()
	if th.attachmentCount() != 1 || !v.HasText(sampleAttachment("photos").Name()) {
		t.Fatal("image preview missing", v.Texts())
	}
	tap(t, v, "Remove quote")
	a.quoteText("selected\nsecond line")
	a.changed()
	tap(t, v, "Send")
	if th.quote != nil || !th.empty() || len(th.items) <= before || th.items[before].Text != "> selected\n> second line\n\nkeep this draft" {
		t.Fatal("lost or duplicated selected text on send", th.items[before:])
	}
}

func TestQuoteSurvivesNarrowKeyboardAndReopen(t *testing.T) {
	a, v := threadTester(t, 4)
	ch := a.currentChat()
	d := a.thread.composer
	lang := i18n.Language()
	i18n.Set("zh-CN")
	line := i18n.T("chat_conversation")
	i18n.Set(lang)
	a.quoteText(strings.Repeat(line+" quote\n", 100))
	a.openThread(a.overview.Chats[0])
	if a.thread.quote != nil {
		t.Fatal("quote leaked between conversations")
	}
	a.openThread(ch)
	d.files = []inbox.Attachment{sampleAttachment("files")}
	a.changed()
	testResize(v, 320, 400)
	v.SetInsets(20, 0, 182, 0)
	v.Frame()
	if a.thread.composer != d || d.quote == nil || !a.thread.measureComposer(ch, 142, "").compact {
		t.Fatal("missing compact quote")
	}
	remove, ok := v.AccessByRole(ui.RoleButton, "Remove quote")
	r, found := v.Find(previewLine(d.quote.text))
	if !ok || remove.Offscreen || !found || r.H > 26 || r.X+r.W > remove.Bounds.X || remove.Bounds.X+remove.Bounds.W > 320 || remove.Bounds.Y+remove.Bounds.H > 218 {
		t.Fatal("quote wrapped or obscured its action above the keyboard", r, remove.Bounds)
	}
	tap(t, v, "Remove quote")
	if d.quote != nil || len(d.files) != 1 {
		t.Fatal("quote dismissal lost staged files")
	}
}

func TestQuoteTextOutboxAndPermissionGuards(t *testing.T) {
	a, _ := threadTester(t, 4)
	ch, err := inbox.Check(t.Context(), receiptClient{}, inbox.Chat{ID: "one"}, "turn")
	if err != nil {
		t.Fatal(err)
	}
	th := a.thread
	th.chat = ch
	th.chat.ReadOnly = true
	a.quoteText("read only")
	th.chat.ReadOnly = false
	th.request = "unknown"
	a.quoteImage(sampleAttachment("photos"))
	if th.quote != nil {
		t.Fatal("quote modified a locked draft")
	}
	th.request = ""
	th.files = make([]inbox.Attachment, inbox.MaxAttachments)
	a.quoteImage(sampleAttachment("photos"))
	if th.quote != nil || th.issue == "" {
		t.Fatal("accepted attachment overflow")
	}
	th.files = th.files[:inbox.MaxAttachments-1]
	a.quoteImage(sampleAttachment("photos"))
	a.pick("files")
	if th.attachmentCount() != inbox.MaxAttachments || len(th.files) != inbox.MaxAttachments-1 || th.issue == "" {
		t.Fatal("image quote did not reserve an attachment slot")
	}
	th.files = nil
	a.demo = nil
	db, err := local.Open(t.TempDir(), "quote", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	repo := inbox.NewRepository(db)
	defer repo.Close()
	a.outbox = repo.StartOutbox(t.Context(), &receiptOnlyClient{}, nil)
	a.quoteImage(sampleAttachment("photos"))
	if a.canQueueText(ch, "") {
		t.Fatal("dropped quoted image into text outbox")
	}
	a.quoteText("part only")
	th.draft = "reply"
	a.submit("")
	if rows := a.outbox.Messages(ch.ID); len(rows) != 1 || rows[0].Text != "> part only\n\nreply" || !th.empty() {
		t.Fatal(rows)
	}
}

func TestQuoteImageSendsStagedIDWithExistingFiles(t *testing.T) {
	a, _ := threadTester(t, 4)
	th := a.thread
	th.draft = "ask about photo"
	ch, err := inbox.Check(t.Context(), receiptClient{}, inbox.Chat{ID: "one"}, "turn")
	if err != nil {
		t.Fatal(err)
	}
	ch.Worktree = "tree"
	th.chat = ch
	file := inbox.Attachment{Item: wire.Object{"id": "history", "spec": wire.Object{"name": "photo.png", "media_type": "image/png", "size": len(signInPreview().data)}}}
	th.files = []inbox.Attachment{{Item: wire.Object{"id": "existing"}}}
	client := &quoteTransfer{attachmentClient: attachmentClient{data: signInPreview().data}, submitted: make(chan wire.Object, 1)}
	a.demo, a.client, a.overview.Connected = nil, client, true
	a.quoteImage(file)
	if client.calls != 0 || th.quote == nil || th.quote.staged != nil || th.sending {
		t.Fatal("quoting started a transfer before send")
	}
	a.submit("")
	if !th.sending || th.quote == nil || th.visibleQuote() != nil || th.submitting == nil {
		t.Fatal("quote was not transferred to pending send")
	}
	select {
	case cmd := <-client.submitted:
		data, _ := cmd["data"].(wire.Object)
		msg, _ := data["message"].(wire.Object)
		ids, ok := msg["attachments"].([]string)
		if cmd["kind"] != "queue_turn" || data["auto_start"] != true || msg["text"] != "ask about photo" || !ok || len(ids) != 2 || ids[0] != "existing" || ids[1] != "copy" || client.tree != "tree" || client.calls != 1 {
			t.Fatal("unexpected admission", cmd)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("missing image command")
	}
}

func TestQuoteImageRecovery(t *testing.T) {
	for _, action := range []string{"cancel", "replace", "verify"} {
		t.Run(action, func(t *testing.T) {
			a, _ := threadTester(t, 4)
			th := a.thread
			client := guideClient{calls: make(chan wire.Object, 2)}
			a.demo, a.client, a.overview.Connected = nil, client, true
			original := inbox.Attachment{Item: wire.Object{"id": "history", "spec": wire.Object{"media_type": "image/png", "worktree": "tree", "size": 32}}}
			a.quoteImage(original)
			q := th.quote
			q.staged = &inbox.Attachment{Item: wire.Object{"id": "copy", "spec": wire.Object{"worktree": "tree"}}}
			th.submitting = &inbox.Draft{Text: "draft", Files: []inbox.Attachment{sampleAttachment("files")}}
			th.restoreSubmission()
			if action == "verify" {
				th.commandFailed(&wire.CommandError{Request: "original", Fault: protocol.Fault{Code: "outcome_unknown"}}, true, nil)
				a.quoteText("must not replace")
				a.submit("")
				a.submit("")
				client.expect(t, wire.Object{"resolve": "original"})
				if !th.sending || th.quote != q || th.request != "original" || len(client.calls) != 0 {
					t.Fatal("lookup changed the pending request or quote")
				}
				return
			}
			if action == "cancel" {
				a.setQuote(nil)
			} else {
				a.quoteText("new quote")
			}
			client.expect(t, wire.Object{"kind": "discard_attachment", "data": wire.Object{"worktree": "tree", "attachment": "copy"}})
			if th.quote == q || th.draft != "draft" || len(th.files) != 1 || q.image.Item["id"] != "history" {
				t.Fatal("quote removal affected history or draft")
			}
		})
	}
}

func (q *quoteTransfer) Command(ctx context.Context, command wire.Object) (wire.Object, error) {
	q.submitted <- command
	<-ctx.Done()
	return nil, ctx.Err()
}

type quoteTransfer struct {
	submitted chan wire.Object
	attachmentClient
	path, tree string
	uploaded   []byte
	err        error
}

func (q *quoteTransfer) Upload(_ context.Context, tree, path string) (wire.Object, error) {
	q.tree, q.path = tree, path
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	q.uploaded = data
	return wire.Object{"id": "copy", "spec": wire.Object{"worktree": tree}}, q.err
}

func TestQuoteStagesOnlyAnIndependentOriginal(t *testing.T) {
	client := &quoteTransfer{attachmentClient: attachmentClient{data: signInPreview().data}}
	file := inbox.Attachment{Item: wire.Object{"id": "history", "spec": wire.Object{"name": "dir/original.png", "media_type": "image/png", "size": len(client.data)}}}
	ch := inbox.Chat{ID: "chat", Worktree: "tree"}
	q := &messageQuote{image: &file}
	client.err = errors.New("upload interrupted")
	if _, err := q.stage(t.Context(), client, ch); err == nil || q.staged != nil {
		t.Fatal("failed transfer looked ready")
	}
	if _, err := os.Stat(client.path); !os.IsNotExist(err) {
		t.Fatal("failed upload retained temp data", err)
	}
	client.err = nil
	staged, err := q.stage(t.Context(), client, ch)
	if err != nil || staged.Item["id"] != "copy" || q.image.Item["id"] != "history" || client.tree != "tree" || filepath.Base(client.path) != "original.png" || !bytes.Equal(client.data, client.uploaded) {
		t.Fatal("wrong image transfer", err)
	}
	if _, err := os.Stat(client.path); !os.IsNotExist(err) {
		t.Fatal("upload retained temp data", err)
	}
	q.staged = &staged
	if _, err = q.stage(t.Context(), client, ch); err != nil || client.calls != 2 {
		t.Fatal("retry uploaded twice", err)
	}
	d := composer{quote: q, submitting: &inbox.Draft{Text: "draft", Files: []inbox.Attachment{sampleAttachment("files")}}}
	d.restoreSubmission()
	if d.draft != "draft" || d.visibleQuote() != q || d.attachmentCount() != 2 {
		t.Fatal("retry lost quote or existing draft")
	}
}
