package mobile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

// A quote belongs to one draft. The message attachment is read-only. Only
// staged, a separate upload created at send time, may be released on removal.
type messageQuote struct {
	text          string
	image, staged *inbox.Attachment
}

func (d *composer) visibleQuote() *messageQuote {
	if d.submitting != nil {
		return nil
	}
	return d.quote
}

func (d *composer) attachmentCount() int {
	n := len(d.files)
	if d.quote != nil && d.quote.image != nil {
		n++
	}
	return n
}

func (d *composer) messageText() string {
	text := strings.TrimSpace(d.draft)
	if d.quote == nil || d.quote.text == "" {
		return text
	}
	quoted := "> " + strings.ReplaceAll(d.quote.text, "\n", "\n> ")
	if text == "" {
		return quoted
	}
	return quoted + "\n\n" + text
}

func (d *composer) restoreSubmission() {
	if d.submitting != nil {
		d.draft, d.files = d.submitting.Text, d.submitting.Files
		d.submitting = nil
	}
}

func (a *app) canQuote() bool {
	th := a.thread
	return th != nil && th.composer != nil && !a.currentChat().ReadOnly && !th.locked() && th.pending == nil && th.editing == 0
}

func (a *app) quoteText(text string) {
	if !a.canQuote() || strings.TrimSpace(text) == "" {
		return
	}
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	a.setQuote(&messageQuote{text: strings.Trim(text, "\n")})
}

func (a *app) quoteImage(file inbox.Attachment) {
	if !a.canQuote() || !strings.HasPrefix(file.MediaType(), "image/") {
		return
	}
	if wire.AttachmentSize(file.Item) <= 0 {
		a.thread.issue = i18n.T("image_unavailable")
		return
	}
	if len(a.thread.files) >= inbox.MaxAttachments {
		a.thread.issue = i18n.With("attachment_limit", "limit", inbox.MaxAttachments)
		return
	}
	a.setQuote(&messageQuote{image: &file})
}

func (a *app) setQuote(next *messageQuote) {
	d := a.thread.composer
	old := d.quote
	d.quote = next
	if old != nil && old.staged != nil {
		a.discardStaged(d, *old.staged)
	}
}

func (q *messageQuote) stage(host context.Context, client wire.Client, ch inbox.Chat) (inbox.Attachment, error) {
	if q.staged != nil {
		return *q.staged, nil
	}
	media, ok := client.(mediaClient)
	if !ok {
		return inbox.Attachment{}, errors.New("image transfer unavailable")
	}
	ctx, cancel := context.WithTimeout(host, 3*time.Minute)
	defer cancel()
	// Use the original-only export path. Upload a closed file rather than
	// decoding an image or keeping another copy of it in phone memory.
	source := media
	if conn, ok := media.(*wire.Connection); ok && attachmentRevision(*q.image) == "" {
		source = localImageClient{conn}
	}
	var item wire.Object
	_, err := saveAttachment(ctx, source, ch.ID, *q.image, nil, func(path, name string) (string, error) {
		dir, err := os.MkdirTemp(filepath.Dir(path), "sailry-quote-*")
		if err != nil {
			return "", err
		}
		defer os.Remove(dir)
		if !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." {
			return "", errors.New("invalid image name")
		}
		original := filepath.Join(dir, name)
		if err := os.Rename(path, original); err != nil {
			return "", err
		}
		defer os.Remove(original)
		tree := ch.Worktree
		if ch.ID == "" {
			tree = ""
		}
		item, err = media.Upload(ctx, tree, original)
		return wire.String(item, "id"), err
	})
	if err != nil {
		return inbox.Attachment{}, err
	}
	if id := wire.String(item, "id"); id == "" || id == wire.String(q.image.Item, "id") {
		return inbox.Attachment{}, errors.New("expected a new draft image")
	}
	return inbox.Attachment{Item: item}, nil
}
