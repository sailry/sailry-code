package mobile

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

// A thread can outlive its page. Keep MyGo's measured row and pixel offset,
// not a reference to a disposed list. Explicit jumps take precedence over a
// saved place when returning from search.
type transcriptScroll struct {
	owner       *app
	list        *ui.ListElement[transcriptKey, transcriptKey]
	place       *ui.ScrollState
	first, last int
	anchor      transcriptKey
	offset      float32
	away        bool
	jump        bool
	index       int
	align       s.Alignment
}

func (p *transcriptScroll) ScrollToEnd() {
	p.jump, p.away = false, false
	if p.list != nil {
		// Timeline updates request the end before publishing their keys.
		// FollowEnd resolves the last row at layout, not the old list length.
		p.list.FollowEnd()
	}
}

func (p *transcriptScroll) ScrollTo(i int, align s.Alignment) {
	if p.list != nil {
		p.list.ScrollTo(i, align)
		return
	}
	p.jump, p.index, p.align = true, i, align
}

func (p *transcriptScroll) AtEnd() bool {
	if p.list != nil {
		return p.list.AtEnd()
	}
	return !p.away
}

func (p *transcriptScroll) Visible() (int, int) {
	if p.list != nil {
		// MyGo uses a half-open interval. The shared reader expects inclusive ends.
		first, end := p.list.Visible()
		return first, end - 1
	}
	if p.place == nil {
		return 0, -1
	}
	return p.first, p.last
}

func (p *transcriptScroll) mount(a *app, list *ui.ListElement[transcriptKey, transcriptKey], keys *ui.Memo[[]transcriptKey], rows map[transcriptKey]ui.Element) {
	p.owner, p.list = a, list
	list.FollowEnd()
	var restore float32
	if p.away && !p.jump {
		// A page of history may have arrived while the list was away.
		if i := slices.Index(keys.Peek(), p.anchor); i >= 0 && i != p.first {
			p.jump, p.index, p.align = true, i, s.Start
			restore = p.offset
		}
	}
	if p.place == nil || !p.away || p.jump {
		p.place = ui.NewScrollState()
	}
	list.TrackScroll(p.place)
	if p.jump {
		list.ScrollTo(p.index, p.align)
		p.jump = false
	} else if p.away {
		list.HoldPlace()
	}
	ui.AfterFrame(func() {
		if p.list != list || a.thread == nil || &a.thread.scroll != p || !list.Valid() || list.Bounds().H <= 0 {
			return
		}
		p.first, p.last = p.Visible()
		items := keys.Peek()
		p.away = !list.AtEnd() && p.first >= 0 && p.first < len(items) && p.last >= p.first
		if p.away {
			key := items[p.first]
			p.offset = max(0, list.LayoutBounds().Y-rows[key].LayoutBounds().Y)
			// ScrollState restores a row by index. If it moved while away,
			// restore its intra-row offset once the keyed jump has laid out.
			if restore > 0 && key == p.anchor {
				list.ScrollBy(restore - p.offset)
			}
			p.anchor = key
		}
		restore = 0
	})
	ui.OnCleanup(func() {
		if p.list == list {
			p.owner, p.list = nil, nil
		}
	})
}

func (a *app) readingControls(c *ui.Context, list ui.Element) {
	th := a.thread
	mounted := th.scroll.list
	type jumpState struct{ show, fresh bool }
	jump := ui.NewSignal(jumpState{})
	var cancel func()
	var revision int64
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.OnCleanup(func() {
		stop()
		if th.scroll.list == nil || th.scroll.list == mounted {
			th.position.candidate, th.position.seen = 0, 0
		}
	})
	// An overview-only change may have no visible effect yet. Ask for a
	// presented frame, never acknowledge the previous layout from a binding.
	type readState struct {
		revision, read                                  int64
		visible, unread, ready, reading, matches, fresh bool
	}
	ui.Watch(func() readState {
		a.observe()
		if a.thread != th {
			return readState{}
		}
		ch := a.currentChat()
		return readState{ch.ReadRevision(), th.read, a.transcriptVisible() && !a.inactive, ch.Unread && !ch.ReadOnly, th.ready && a.overview.Connected, th.reading, th.position.reply.Matches(ch), th.position.newReply}
	}, func(_, _ readState) { list.Repaint() })
	current := func() bool {
		return a.thread == th && th.scroll.list == mounted && list.Valid() && (th.ctx == nil || th.ctx.Err() == nil)
	}
	var previousY float32
	var requested bool
	var oldest string
	ui.AfterFrame(func() {
		if !current() {
			stop()
			return
		}
		ch := a.currentChat()
		rows, height := th.transcriptCount(ch), list.Bounds().H
		// Approach the top by scrolling, never by following a streaming tail.
		// A page may overlap cached history or arrive after a stale live frame.
		// Ask once per leading message until the reader leaves this screen.
		y := ui.Untrack(th.scroll.place.Y)
		up := y < previousY
		previousY = y
		if y > height || rows == 0 || th.scroll.AtEnd() {
			requested = false
		} else if up && height > 0 && !a.inactive && a.transcriptVisible() &&
			!th.olderError && th.canLoadHistory() &&
			(!requested || oldest != th.items[0].ID) {
			requested, oldest = true, th.items[0].ID
			a.loadHistory()
		}
		before, reading := th.position, th.reading
		show, fresh, delay := a.readFrame(ch, rows, height, c.Now())
		if th.position != before || th.reading != reading {
			a.changed()
		}
		jump.Set(jumpState{show, fresh})
		if delay <= 0 || revision != th.position.candidate {
			stop()
		}
		if delay > 0 && cancel == nil {
			revision = th.position.candidate
			cancel = c.After(delay, func() {
				cancel = nil
				if current() {
					list.Repaint()
				}
			})
		}
	})
	ui.DynamicOn(jump.Get, func(v jumpState) {
		if !v.show {
			return
		}
		name := i18n.T("chat_jump_latest")
		if v.fresh {
			name = i18n.T("chat_new_messages")
		}
		t := &s.Palette
		button(ui.Box().Key("jump-latest").Style(s.Position(s.Absolute), s.Right(12), s.Bottom(6), s.Height(44), s.MinWidth(44), centerContent), name, func() {
			if current() {
				th.scroll.ScrollToEnd()
			}
		}).Children(func() {
			ui.Row().Style(s.Height(36), s.PaddingX(10), s.Radius(18), s.BorderWidth(1), s.BorderColor(t.Border), s.Background(t.Surface), s.Gap(5), centerContent).Children(func() {
				icon(c, jumpLatestIcon, 16, t.Accent)
				if v.fresh {
					label(c, name, 14, t.Accent)
				}
			})
		})
	})
}
