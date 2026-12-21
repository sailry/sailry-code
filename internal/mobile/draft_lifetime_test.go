package mobile

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func draftFile(id string) inbox.Attachment {
	return inbox.Attachment{Item: wire.Object{"id": id, "spec": wire.Object{"worktree": "tree", "name": "photo.png", "media_type": "image/png"}}}
}

func stagedDraft(t *testing.T) (*app, *thread, guideClient) {
	t.Helper()
	a := newApp()
	a.host, a.disconnect = context.WithCancel(t.Context())
	t.Cleanup(a.reset)
	client := guideClient{calls: make(chan wire.Object, 16)}
	a.client = client
	ch, err := inbox.Check(t.Context(), receiptClient{}, inbox.Chat{ID: "one"}, "prior")
	if err != nil {
		t.Fatal(err)
	}
	ch.Worktree = "tree"
	a.overview = inbox.Overview{Connected: true, Chats: []inbox.Chat{ch}}
	ctx, cancel := context.WithCancel(a.host)
	image, copy := draftFile("history"), draftFile("copy")
	d := &composer{draft: "reply", files: []inbox.Attachment{draftFile("file")}, quote: &messageQuote{image: &image, staged: &copy}}
	a.drafts[draftKey(ch)] = d
	a.thread = &thread{chat: ch, composer: d, ctx: ctx, cancel: cancel}
	a.page = chat
	return a, a.thread, client
}

// Wait for all workers to block in the fake client. No native window, real
// picker or live RPC is needed to assert the exact set of cleanup commands.
func expectReleased(t *testing.T, client guideClient, want ...string) {
	t.Helper()
	synctest.Wait()
	var got []string
	for len(client.calls) > 0 {
		cmd := <-client.calls
		data, _ := cmd["data"].(wire.Object)
		if cmd["kind"] != "discard_attachment" || data["worktree"] != "tree" {
			t.Fatal("unexpected mutation or verification", cmd)
		}
		got = append(got, wire.String(data, "attachment"))
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("discarded %v, want %v", got, want)
	}
}

func TestDraftRetirement(t *testing.T) {
	for _, reason := range []string{"revoked", "read-only", "closed archive", "closed removal", "unknown", "late upload"} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, th, client := stagedDraft(t)
				key, q := draftKey(th.chat), th.quote
				other := &composer{draft: "unrelated", files: []inbox.Attachment{draftFile("other")}}
				a.suspended = map[string]map[string]*composer{"another-route": {key: other}}
				old := th.chat
				old.ReadOnly = true
				archive := inbox.Overview{Connected: true, Chats: []inbox.Chat{}, Archived: []inbox.Chat{old}}
				switch reason {
				case "revoked":
					a.expireThread(th)
				case "unknown":
					th.request = "retained"
					a.expireThread(th)
				case "read-only":
					a.applyOverview(archive)
					if a.thread != th || !th.chat.ReadOnly {
						t.Fatal("archive lost its transcript")
					}
				case "closed archive":
					a.closeThread()
					a.applyOverview(archive)
				case "closed removal":
					a.closeThread()
					a.applyOverview(inbox.Overview{Connected: true, Chats: []inbox.Chat{}})
				case "late upload":
					th.attaching = true
					a.applyOverview(archive)
					if !a.draftsBusy() {
						t.Fatal("lost host before the upload receipt")
					}
				}
				a.applyOverview(archive)
				if a.drafts[key] != nil || !th.retired || th.quote != nil || len(th.files) != 0 || q.image.Item["id"] != "history" || a.suspended["another-route"][key] != other {
					t.Fatal("retained invalid draft or touched another route or history")
				}
				expectReleased(t, client, "copy", "file")
				if reason == "late upload" {
					a.drafts[key] = other
					a.finishAttachment(th, draftFile("late").Item, nil, nil)
					a.closeThread()
					if a.drafts[key] != other || len(other.files) != 1 || len(th.files) != 0 {
						t.Fatal("late upload affected another draft")
					}
					expectReleased(t, client, "late")
				}
			})
		})
	}
}

func TestDraftNavigationRetainsRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, th, client := stagedDraft(t)
		d := th.composer
		th.sending, th.submitting = true, &inbox.Draft{Text: d.draft, Files: d.files}
		d.draft, d.files = "", nil
		a.closeThread()
		a.finishSend(th, directSend{quote: d.quote, staged: d.quote.staged}, inbox.Chat{}, errors.New("rejected"))
		old := th.chat
		old.ReadOnly = true
		a.applyOverview(inbox.Overview{Archived: []inbox.Chat{old}})
		a.applyOverview(inbox.Overview{Connected: true})
		a.applyOverview(inbox.Overview{Connected: true, Chats: []inbox.Chat{}, Archived: []inbox.Chat{th.chat}})
		if a.drafts[draftKey(th.chat)] != d || d.retired || d.draft != "reply" || len(d.files) != 1 || d.quote.staged == nil || d.locked() {
			t.Fatal("navigation, disconnect or writable project archive discarded a retry")
		}
		expectReleased(t, client)
	})
}

func TestDraftRetiredDuringAdmission(t *testing.T) {
	for _, outcome := range []string{"admitted", "failed", "unknown", "upload failed"} {
		t.Run(outcome, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, th, client := stagedDraft(t)
				th.sending, th.submitting = true, &inbox.Draft{Text: th.draft, Files: th.files}
				th.draft, th.files = "", nil
				send := directSend{chat: th.chat, quote: th.quote, staged: th.quote.staged}
				var err error
				switch outcome {
				case "unknown":
					err = &wire.CommandError{Request: "retained", Fault: protocol.Fault{Code: "outcome_unknown"}}
				case "failed":
					err = errors.New("rejected")
				case "upload failed":
					th.quote.staged, send.staged, send.uploadFailed = nil, nil, true
					err = errors.New("interrupted upload")
				}
				a.expireThread(th)
				expectReleased(t, client)
				key := draftKey(th.chat)
				fresh := &composer{draft: "new", files: []inbox.Attachment{draftFile("other")}}
				a.drafts[key] = fresh
				a.finishSend(th, send, th.chat, err)
				if a.drafts[key] != fresh || fresh.draft != "new" || len(fresh.files) != 1 || th.submitting != nil || th.request != "" || th.quote != nil || th.draft != "" {
					t.Fatal("late result restored or overwrote a draft")
				}
				switch outcome {
				case "admitted":
					expectReleased(t, client)
					if a.draftsBusy() {
						t.Fatal("receipt did not release the host")
					}
				case "upload failed":
					expectReleased(t, client, "file")
				default:
					expectReleased(t, client, "copy", "file")
				}
			})
		})
	}
}

type pausedQuoteUpload struct {
	*quoteTransfer
	resume chan struct{}
}

func (p pausedQuoteUpload) Upload(ctx context.Context, tree, path string) (wire.Object, error) {
	<-p.resume
	return p.quoteTransfer.Upload(ctx, tree, path)
}

func TestDraftRetiredWhileStagingQuote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, th, client := stagedDraft(t)
		th.quote.staged = nil
		th.submitting, th.sending = &inbox.Draft{Text: th.draft, Files: th.files}, true
		th.draft, th.files = "", nil
		live, cancel := context.WithCancel(a.host)
		defer cancel()
		th.cancelSend = cancel
		send := directSend{chat: th.chat, draft: *th.submitting, echo: &directEcho{}, quote: th.quote}
		transfer := pausedQuoteUpload{&quoteTransfer{attachmentClient: attachmentClient{data: []byte("synthetic image")}, submitted: client.calls}, make(chan struct{})}
		done := make(chan error, 1)
		go func() {
			_, err := send.run(a.host, live, transfer, a.overview)
			done <- err
		}()
		synctest.Wait()
		if transfer.calls != 1 || len(done) != 0 {
			t.Fatal("did not reach upload")
		}
		a.expireThread(th)
		close(transfer.resume)
		synctest.Wait()
		if len(done) != 1 || len(client.calls) != 0 {
			t.Fatal("invalidated draft attempted a command before the UI receipt")
		}
		err := <-done
		if !errors.Is(err, context.Canceled) || send.staged == nil || send.staged.Item["id"] != "copy" {
			t.Fatal("lost late staging ID", err)
		}
		a.finishSend(th, send, inbox.Chat{}, err)
		expectReleased(t, client, "copy", "file")
	})
}
