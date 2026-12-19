package mobile

import (
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

var jumpLatestIcon = glyph("<path d='M12 4v16M5 13l7 7 7-7'/>")

type readingPosition struct {
	reply                 inbox.ReplyStamp
	candidate, seen       int64
	confirmAt, retryAfter time.Time
	newReply              bool
}

// ListState preserves the pixel offset of a keyed row. Only reset a reader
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

func (a *app) readingControls(c *ui.Context, ch inbox.Chat, list ui.Element, rows int) {
	th := a.thread
	p := &th.position
	first, last := th.scroll.Visible()
	atEnd := th.scroll.AtEnd()
	unread := ch.Unread && ch.ReadRevision() > th.read
	height := list.Bounds().H
	// Visible and AtEnd describe the preceding layout. Give a newly
	// matched reply a frame to render before acknowledging its revision.
	if !unread || ch.ReadOnly || !th.ready || !a.overview.Connected || a.inactive || !a.transcriptVisible() || !p.reply.Matches(ch) || height <= 0 || !atEnd || last < first || last != rows-1 {
		p.candidate, p.seen = 0, 0
	} else if !th.reading {
		now := c.Now()
		if p.candidate != ch.ReadRevision() {
			p.candidate = ch.ReadRevision()
			p.confirmAt = now.Add(100 * time.Millisecond)
		}
		if delay := p.confirmAt.Sub(now); delay > 0 {
			c.After(delay)
		} else if delay := time.Until(p.retryAfter); delay > 0 {
			c.After(delay)
		} else {
			p.seen = p.candidate
			a.acknowledgeRead()
		}
	}
	if atEnd {
		p.newReply = false
	}
	if atEnd || last < first || rows == 0 || height < 76 || !a.transcriptVisible() {
		return
	}
	name := i18n.T("chat_jump_latest")
	fresh := p.newReply || unread && p.reply.Matches(ch)
	if fresh {
		name = i18n.T("chat_new_messages")
	}
	t := c.Theme()
	button(ui.Box(c.Key("jump-latest")).Absolute().Right(12).Bottom(6).Height(44).MinWidth(44).Center(), name, th.scroll.ScrollToEnd).Children(func() {
		ui.Row(c).Height(36).PaddingX(10).Radius(18).Border(1, t.Border).Background(t.Surface).Gap(5).Center().Children(func() {
			icon(c, jumpLatestIcon, 16, t.Accent)
			if fresh {
				label(c, name, 14, t.Accent)
			}
		})
	})
}
