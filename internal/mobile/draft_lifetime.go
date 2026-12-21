package mobile

import (
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

// Only a live directory can retire a draft. A newly created session may
// still be waiting for its first directory entry, and a restorable project
// archive is not a read-only transcript.
func (a *app) retireUnavailableDrafts(next inbox.Overview) {
	if len(a.drafts) == 0 || next.Chats == nil && next.Archived == nil {
		return
	}
	// Only IDs previously listed on this route can have disappeared.
	missing := make(map[string]*composer)
	if next.Chats != nil {
		for _, group := range [][]inbox.Chat{a.overview.Chats, a.overview.Archived} {
			for _, ch := range group {
				if key := draftKey(ch); ch.ID != "" && a.drafts[key] != nil {
					missing[key] = a.drafts[key]
				}
			}
		}
	}
	for _, group := range [][]inbox.Chat{next.Chats, next.Archived} {
		for _, ch := range group {
			key := draftKey(ch)
			delete(missing, key)
			if ch.ID != "" && ch.ReadOnly {
				a.retireDraft(key, a.drafts[key])
			}
		}
	}
	for key, d := range missing {
		a.retireDraft(key, d)
	}
}

// Ordinary navigation leaves the composer and uploads alive. Revocation
// detaches this specific draft, not any later draft with the same key.
func (a *app) retireDraft(key string, d *composer) {
	if d == nil || d.retired || a.drafts[key] != d {
		return
	}
	delete(a.drafts, key)
	d.retired = true
	if d.cancelSend != nil {
		d.cancelSend()
	}
	if d.attaching || d.submitting != nil {
		// Keep the host available for the final attachment ID or receipt.
		a.retiringDrafts++
	}
	if d.submitting == nil {
		a.releaseDraftFiles(d, nil)
		d.files, d.quote = nil, nil
	}
	d.draft, d.request, d.pending = "", "", nil
}

// The host checks ownership and rejects already-bound attachments. This
// also covers an unknown receipt without ever replaying the submission.
func (a *app) releaseDraftFiles(d *composer, staged *inbox.Attachment) {
	seen := map[string]bool{"": true}
	if d.quote != nil && d.quote.image != nil {
		seen[wire.String(d.quote.image.Item, "id")] = true
	}
	release := func(file inbox.Attachment) {
		id := wire.String(file.Item, "id")
		if !seen[id] {
			seen[id] = true
			a.discardStaged(d, file)
		}
	}
	for _, file := range d.files {
		release(file)
	}
	if d.submitting != nil {
		for _, file := range d.submitting.Files {
			release(file)
		}
	}
	if d.quote != nil && d.quote.staged != nil {
		release(*d.quote.staged)
	}
	if staged != nil {
		release(*staged)
	}
}
