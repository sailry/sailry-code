package mobile

import (
	"slices"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

var jumpLatestIcon = glyph("<path d='M12 4v16M5 13l7 7 7-7'/>")

type readingPosition struct {
	reply                 inbox.ReplyStamp
	candidate, seen       int64
	confirmAt, retryAfter time.Time
	newReply              bool
}

// The list preserves the pixel offset of a keyed row. Only reset a reader
// on the initial handoff if none of the visible rows survived the refresh.
func (th *thread) updatePosition(v inbox.Timeline) {
	old := th.transcriptCount(th.chat)
	first, last := th.scroll.Visible()
	if th.older && th.observer != nil {
		first--
		last--
	}
	first, last = max(0, first), min(last, old-1)
	away := last >= first && !th.scroll.AtEnd()
	if th.opening && (old == 0 || v.Connected && (!away || !visibleOverlap(th.items[first:last+1], v.Items))) {
		th.scroll.ScrollToEnd()
	}
	p := &th.position
	if p.reply != v.Reply || !v.Connected {
		p.candidate, p.seen = 0, 0
		p.retryAfter = time.Time{}
	}
	if away && v.Connected {
		for i := len(v.Items) - 1; i >= 0; i-- {
			m := v.Items[i]
			if m.Queued {
				continue
			}
			prev := th.items[old-1]
			if !m.User && (m.Turn != prev.Turn || m.Text != prev.Text || m.Result != nil && prev.Result == nil) {
				p.newReply = true
			}
			break
		}
	}
	p.reply = v.Reply
}

func visibleOverlap(visible, items []inbox.Message) bool {
	for _, m := range visible {
		if m.ID != "" && slices.ContainsFunc(items, func(row inbox.Message) bool { return row.ID == m.ID }) {
			return true
		}
	}
	return false
}

func (a *app) readFrame(ch inbox.Chat, rows int, height float32, now time.Time) (show, fresh bool, delay time.Duration) {
	th := a.thread
	p := &th.position
	first, last := th.scroll.Visible()
	atEnd := th.scroll.AtEnd()
	unread := ch.Unread && ch.ReadRevision() > th.read
	// Visible and AtEnd describe the preceding layout. Give a newly
	// matched reply a frame to render before acknowledging its revision.
	if !unread || ch.ReadOnly || !th.ready || !a.overview.Connected || a.inactive || !a.transcriptVisible() || !p.reply.Matches(ch) || height <= 0 || !atEnd || last < first || last != rows-1 {
		p.candidate, p.seen = 0, 0
	} else if !th.reading {
		if p.candidate != ch.ReadRevision() {
			p.candidate = ch.ReadRevision()
			p.confirmAt = now.Add(100 * time.Millisecond)
		}
		delay = max(p.confirmAt.Sub(now), time.Until(p.retryAfter))
		if delay <= 0 {
			p.seen = p.candidate
			a.acknowledgeRead()
		}
	}
	if atEnd {
		p.newReply = false
	}
	show = !atEnd && last >= first && rows > 0 && height >= 76 && a.transcriptVisible()
	return show, p.newReply || unread && p.reply.Matches(ch), delay
}
