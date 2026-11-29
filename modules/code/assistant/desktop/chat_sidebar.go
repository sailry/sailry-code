package desktop

import (
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// sidebarPeek is what the Chat sidebar lists while the Work page is hidden:
// every connected host's Bots, read now and then, and seeded from the full
// read when the page hides.
type sidebarPeek struct {
	bots    map[protocol.NodeID][]service.Bot
	hosts   []hostInfo
	readAt  time.Time
	reading bool
	gen     uint64
}

const sidebarPeekEvery = 30 * time.Second

// peekSidebar refreshes the hidden page's Bot list when it is stale or the host set changed.
func (p *workbench) peekSidebar() {
	services := p.services
	base, ctx, localStore := p.hosts.base, p.ctx, p.hosts.localStore
	if base.Node == (protocol.NodeID{}) {
		base, localStore = services, p.store
	}
	hosts := connectedHosts(base)
	hostsChanged := !slices.Equal(hosts, p.peek.hosts)
	if p.peek.reading || (!hostsChanged && p.peek.bots != nil && time.Since(p.peek.readAt) < sidebarPeekEvery) ||
		services.Async == nil || services.Post == nil || (localStore == nil && base.Execute == nil) {
		return
	}
	p.peek.reading = true
	p.peek.gen++
	gen := p.peek.gen
	hostsCopy := slices.Clone(hosts)
	if !services.Async(func() {
		fetched := make(map[protocol.NodeID][]service.Bot, len(hostsCopy))
		for _, h := range hostsCopy {
			if h.Node == base.Node && localStore != nil {
				if list, err := localStore.ListBots(); err == nil {
					fetched[h.Node] = list
					continue
				}
			}
			if !hostConnected(base, h.Node) {
				continue
			}
			if res, err := callNodeBoard[hostCommandCenterIndex](hostServices(base, h.Node), ctx, "command_center_index", protocol.ProjectID{}, nil); err == nil {
				fetched[h.Node] = res.Bots
			}
		}
		services.Post(func(*ui.Context) {
			if p.closed || p.peek.gen != gen {
				return
			}
			merged := make(map[protocol.NodeID][]service.Bot, len(hostsCopy))
			for _, h := range hostsCopy {
				if list, ok := fetched[h.Node]; ok {
					merged[h.Node] = list
				} else if prev, ok := p.peek.bots[h.Node]; ok {
					merged[h.Node] = prev
				}
			}
			p.peek = sidebarPeek{bots: merged, hosts: hostsCopy, readAt: time.Now(), gen: gen}
			if services.Wake != nil {
				services.Wake()
			}
		})
	}) {
		p.peek.reading = false
	}
}

// seedPeek keeps what the page read for the sidebar as the page hides.
func (p *workbench) seedPeek() {
	if !p.loaded {
		return
	}
	bots := map[protocol.NodeID][]service.Bot{p.services.Node: p.bots}
	for node, idx := range p.hosts.index {
		if node != p.services.Node {
			bots[node] = idx.Bots
		}
	}
	p.peek.gen++
	p.peek = sidebarPeek{bots: bots, hosts: p.projection.Hosts, readAt: time.Now(), gen: p.peek.gen}
}

// botRows are the Bots in navigation order: the built-in one first, named
// as the Bot unless the owner renamed it, then the owner's.
func botRows(c *ui.Context, s screen) []recipientRow {
	rows := []recipientRow{{Key: sailry, Name: i18n.T(c, assistantBotNameKey), nameKey: assistantBotNameKey}}
	for _, r := range s.Recipients {
		switch {
		case r.Key == sailry:
			// The built-in Bot's chat is the group chat.
			rows[0] = r
			if r.nameKey != "" {
				rows[0].nameKey = assistantBotNameKey
			}
		case r.Group == botRecipientKind:
			rows = append(rows, r)
		}
	}
	return rows
}

// chatSidebarSections adds the Bots to the conversation sidebar; a row opens
// the Bot's chat on this page, which the shell then shows.
func (p *workbench) chatSidebarSections(c *ui.Context, a screenActions) []native.SidebarSection {
	// The section shows before the Work page has loaded, and after it is
	// hidden: the built-in Bot always, the owner's from the last read.
	s := p.projection
	m := metricsOf(c)
	if !p.loaded {
		s = p.peekScreen()
	}
	rows := botRows(c, s)
	sec := native.SidebarSection{Key: "assistant-bots", Title: i18n.T(c, "assistant_bots")}
	if s.CanWrite {
		sec.AddLabel, sec.Add = i18n.T(c, "assistant_bot_new"), func() { a.OpenBotDialog("") }
	}
	trail := func(waiting bool, host string) func(*ui.Context) {
		if !waiting && host == "" {
			return nil
		}
		return func(c *ui.Context) {
			ui.Row(c.Key("trail")).Shrink(0).Gap(m.tight).AlignItems(ui.Center).Children(func() {
				if host != "" {
					kit.Tags(c.Key("host"), host).Shrink(0)
				}
				if waiting {
					ui.Box(c.Key("wait")).Size(m.dot, m.dot).Radius(m.dot / 2).Background(theme.Of(c).Warning).Shrink(0)
				}
			})
		}
	}
	host := s.hostTag(s.Host)
	for _, r := range rows {
		r := r
		sec.Rows = append(sec.Rows, native.SidebarSectionRow{
			Key: r.Key, Title: r.displayName(c),
			Selected: s.View == viewRecipient && s.Selected == r.Key,
			Leading:  func(c *ui.Context) { navGlyph(c, r, m.mark) },
			Trailing: trail(r.Waiting, host),
			Open:     func() { a.Select(r.Key) },
		})
	}
	for _, r := range s.RemoteBots {
		r := r
		row := botRecipientRow(r.Bot)
		sec.Rows = append(sec.Rows, native.SidebarSectionRow{
			Key: r.Node.String() + "/" + row.Key, Title: botDisplayName(c, r.Bot),
			Leading:  func(c *ui.Context) { navGlyph(c, row, m.mark) },
			Trailing: trail(false, r.Host),
			Open:     func() { a.SelectOn(r.Node, row.Key) },
		})
	}
	return []native.SidebarSection{sec}
}

// peekScreen is the part of a screen the sidebar section reads, built from
// the peek while the page is hidden.
func (p *workbench) peekScreen() screen {
	local := p.services.Node
	s := screen{CanWrite: p.projection.CanWrite || p.services.Prepare != nil, Host: local, Hosts: p.peek.hosts}
	var builtin *service.Bot
	for _, b := range p.peek.bots[local] {
		if b.ID == service.DefaultBotID {
			b := b
			builtin = &b
			continue
		}
		s.Recipients = append(s.Recipients, botRecipientRow(b))
	}
	if builtin != nil {
		s.Recipients = append([]recipientRow{botRecipientRow(*builtin)}, s.Recipients...)
	}
	for _, h := range p.peek.hosts {
		if h.Node == local {
			continue
		}
		for _, b := range p.peek.bots[h.Node] {
			if b.ID != service.DefaultBotID {
				s.RemoteBots = append(s.RemoteBots, remoteBot{Node: h.Node, Host: h.Label, Bot: b})
			}
		}
	}
	return s
}
