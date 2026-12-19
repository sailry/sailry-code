package mobile

import (
	"context"
	"io"
	"testing"

	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func TestAttachmentUploadFailureFollowsDraft(t *testing.T) {
	for _, tc := range []struct {
		name     string
		reopened bool
		err      error
	}{
		{"before return", false, io.ErrUnexpectedEOF},
		{"after return", true, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, v := threadTester(t, 4)
			old := a.thread
			d := old.composer
			f := sampleAttachment("files")
			d.draft, d.files, d.attaching = "keep this", []inbox.Attachment{f}, true
			a.openThread(a.overview.Chats[0])
			other := a.thread.composer
			other.draft = "another message"
			if old.ctx.Err() == nil || !d.locked() {
				t.Fatal("leaving the chat should close the thread but keep the upload pending")
			}
			issue := i18n.T("attachment_upload_failed")
			if tc.reopened {
				a.openThread(old.chat)
				a.changed()
				v.Frame()
				if !v.HasText(i18n.T("composer_preparing_attachment")) {
					t.Fatal("missing upload progress on return")
				}
			}
			a.finishAttachment(old, nil, nil, tc.err)
			a.changed()
			if !tc.reopened {
				v.Frame()
				if v.HasText(issue) {
					t.Fatal("upload failure shown in another chat")
				}
				a.openThread(old.chat)
				a.changed()
			}
			if a.thread == old || a.thread.composer != d {
				t.Fatal("reopening should restore the in-flight draft on a new thread")
			}
			v.Frame()
			if d.locked() || d.issue != issue || !v.HasText(issue) || v.HasText(i18n.T("composer_preparing_attachment")) {
				t.Fatal("upload failure did not replace progress", v.Texts())
			}
			if d.draft != "keep this" || len(d.files) != 1 || d.files[0].Name() != f.Name() || !v.HasText(f.Name()) {
				t.Fatal("failed upload lost draft content", v.Texts())
			}
			if other.issue != "" || other.draft != "another message" || len(other.files) != 0 {
				t.Fatal("upload changed another chat's draft")
			}
		})
	}
}

func TestAttachmentUploadCanceledPicker(t *testing.T) {
	a, _ := threadTester(t, 4)
	old := a.thread
	old.attaching = true
	a.openThread(old.chat)
	a.finishAttachment(old, nil, context.Canceled, nil)
	if a.thread.locked() || a.thread.issue != "" || len(a.thread.files) != 0 {
		t.Fatal("closing the picker was treated as an upload failure")
	}
}

func TestAttachmentUploadDrainsBeforeDisconnect(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.host, a.disconnect = context.WithCancel(t.Context())
	a.address = wire.Object{"id": "work"}
	ch := inbox.Chat{ProjectID: "project"}
	a.openThread(ch)
	old := a.thread
	d := old.composer
	d.files, d.attaching = []inbox.Attachment{sampleAttachment("files")}, true
	a.closeThread()
	a.lost = true
	a.finishFailure()
	if a.host == nil || !d.locked() {
		t.Fatal("connection closed before receiving the upload result")
	}
	a.finishAttachment(old, wire.Object{"id": "late"}, nil, nil)
	if a.host != nil {
		t.Fatal("connection did not close after the last upload")
	}
	a.restoreDrafts("work")
	if a.drafts[draftKey(ch)] != d || d.locked() || d.issue != "" || len(d.files) != 2 || d.files[1].Item["id"] != "late" {
		t.Fatal("reconnection lost the late attachment or the original draft")
	}
}
