package desktop

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type sessionPreviewEntry struct {
	fp   string
	text string
}

// formatBotTimestamp formats a millisecond timestamp like the reference flat
// sidebar ("5:12 PM" for today, "昨天"/"Yesterday" for yesterday, "01/02" older).
func formatBotTimestamp(c *ui.Context, atMs int64) string {
	if atMs <= 0 {
		return ""
	}
	t := time.UnixMilli(atMs).Local()
	now := time.Now().Local()
	ty, tm, td := t.Date()
	ny, nm, nd := now.Date()
	if ty == ny && tm == nm && td == nd {
		return t.Format("3:04 PM")
	}
	yy, ym, yd := now.AddDate(0, 0, -1).Date()
	if ty == yy && tm == ym && td == yd {
		return i18n.T(c, "assistant_yesterday")
	}
	return t.Format("01/02")
}

func normalizePreviewText(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	return strings.Join(strings.Fields(s), " ")
}

func (p *workbench) contactPreview(c *ui.Context, contact contactRow) string {
	if contact.SessionID != (protocol.SessionID{}) {
		if entry, ok := p.sessionPreviews[contact.SessionID]; ok && entry.text != "" {
			return entry.text
		}
	}
	if s := normalizePreviewText(contact.SessionTitle); s != "" && !strings.EqualFold(s, strings.TrimSpace(contact.displayName(c))) {
		return s
	}
	if s := normalizePreviewText(contact.Description); s != "" {
		return s
	}
	return i18n.T(c, "assistant_chat_start_hint")
}

func (p *workbench) refreshSessionPreviews(contacts []contactRow) {
	if !p.active || p.closed || !p.data.connected || p.services.PrepareOn == nil || p.services.ExecuteOn == nil || p.services.Async == nil || p.services.Post == nil {
		return
	}
	byNode := make(map[protocol.NodeID][]contactRow)
	for _, contact := range contacts {
		if contact.SessionID == (protocol.SessionID{}) {
			continue
		}
		if cached, ok := p.sessionPreviews[contact.SessionID]; ok && cached.fp == contact.SessionFingerprint {
			continue
		}
		byNode[contact.Node] = append(byNode[contact.Node], contact)
	}
	if len(byNode) == 0 {
		return
	}
	if p.sessionPreviews == nil {
		p.sessionPreviews = make(map[protocol.SessionID]sessionPreviewEntry)
	}
	// Mark in-flight activity fingerprints so identical frames don't re-queue duplicate reads.
	for _, list := range byNode {
		for _, contact := range list {
			cur := p.sessionPreviews[contact.SessionID]
			cur.fp = contact.SessionFingerprint
			p.sessionPreviews[contact.SessionID] = cur
		}
	}
	p.previewFetchGen++
	readCtx := p.readContext
	services := p.services
	if readCtx == nil {
		readCtx = p.ctx
	}
	services.Async(func() {
		fetched := make(map[protocol.SessionID]string)
		failed := make(map[protocol.SessionID]bool)
		for node, list := range byNode {
			// Node caps read_activity to 8 sessions per call.
			for start := 0; start < len(list); start += 8 {
				end := min(start+8, len(list))
				ids := make([]protocol.SessionID, 0, end-start)
				for _, c := range list[start:end] {
					ids = append(ids, c.SessionID)
				}
				req, err := services.PrepareOn(node, protocol.Command{
					Kind: "read_activity",
					Data: &protocol.CommandReadActivityPayload{Sessions: ids},
				})
				if err != nil {
					for _, id := range ids {
						failed[id] = true
					}
					continue
				}
				out, err := services.ExecuteOn(readCtx, node, req)
				if err != nil || out.Kind != "activity" {
					for _, id := range ids {
						failed[id] = true
					}
					continue
				}
				var previews []protocol.ActivityPreview
				switch v := out.Data.(type) {
				case []protocol.ActivityPreview:
					previews = v
				default:
					if raw, merr := json.Marshal(out.Data); merr == nil {
						_ = json.Unmarshal(raw, &previews)
					}
				}
				for _, item := range previews {
					if item.Text != nil {
						if txt := normalizePreviewText(*item.Text); txt != "" {
							fetched[item.Session] = txt
						}
					}
				}
			}
		}
		if len(fetched) == 0 && len(failed) == 0 {
			return
		}
		services.Post(func(*ui.Context) {
			if p.closed || !p.active {
				return
			}
			if p.sessionPreviews == nil {
				p.sessionPreviews = make(map[protocol.SessionID]sessionPreviewEntry)
			}
			for sid := range failed {
				if cur, ok := p.sessionPreviews[sid]; ok {
					cur.fp = ""
					p.sessionPreviews[sid] = cur
				}
			}
			changed := false
			for sid, txt := range fetched {
				cur := p.sessionPreviews[sid]
				if cur.text != txt {
					cur.text = txt
					p.sessionPreviews[sid] = cur
					changed = true
				}
			}
			if changed {
				p.invalidate()
			}
		})
	})
}

func (p *workbench) renderBotSidebar(c *ui.Context, a screenActions) {
	pal := theme.Of(c)
	s := p.projection

	openEditor := func(kind string) func() {
		return func() {
			if p.services.OpenRosterEditor != nil {
				p.services.OpenRosterEditor(p.desktopNode(), kind, "")
			}
		}
	}

	ui.Column(c.Key("bot-sidebar")).Fill().Children(func() {
		// Top bar: unified search input group with trailing "+" menu inside the right edge.
		ui.Box(c.Key("top")).FillWidth().Padding(10, 10, 8, 10).Children(func() {
			searchBox := ui.Row(c.Key("search-box")).FillWidth().Height(32).Padding(0, 4, 0, 12).Gap(6).
				AlignItems(ui.Center).Radius(16).Border(1, pal.Input)
			searchBox.Children(func() {
				ui.Icon(c, icons.Search).FontSize(14).TextColor(pal.MutedForeground).Shrink(0)
				ui.TextInputBase(c.Key("search-input"), &p.sidebarQuery).
					Placeholder(i18n.T(c, "assistant_search_placeholder")).
					FontSize(14).TextColor(pal.Foreground).Grow(1).MinWidth(0)
				if p.sidebarQuery != "" {
					kit.IconButton(c.Key("clear"), icons.Close, i18n.T(c, "assistant_filter_clear"), 20, false).OnClick(func() {
						p.sidebarQuery = ""
					})
				}
				ui.Box(c.Key("sep")).Width(1).Height(16).Background(pal.Border).Shrink(0)
				const addMenuID = "bot-sidebar-add"
				kit.MenuButton(c.Key("add"), addMenuID, func(b ui.Element) {
					open := kit.MenuOpen(c, addMenuID)
					kit.IconLook(c, b, icons.Plus, i18n.T(c, "assistant_contact_add"), "", 24, open)
					b.Radius(12)
				}, func(m *kit.Menu) {
					if m.Item(i18n.T(c, "assistant_contact_new_bot")).Chosen() {
						openEditor("bot")()
					}
					if m.Item(i18n.T(c, "assistant_contact_new_squad")).Chosen() {
						openEditor("group")()
					}
					if m.Item(i18n.T(c, "assistant_contact_template")).Chosen() {
						openEditor("market-bots")()
					}
				}, kit.MenuOptions{At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd})
			})
		})

		// Filter contacts by search query.
		query := strings.ToLower(strings.TrimSpace(p.sidebarQuery))
		filtered := make([]contactRow, 0, len(s.Contacts))
		for _, contact := range s.Contacts {
			if query != "" {
				name := strings.ToLower(contact.displayName(c))
				prev := strings.ToLower(p.contactPreview(c, contact))
				desc := strings.ToLower(contact.Description)
				if !strings.Contains(name, query) && !strings.Contains(prev, query) && !strings.Contains(desc, query) {
					continue
				}
			}
			filtered = append(filtered, contact)
		}

		// Flat scrollable contact list
		ui.Scroll(c.Key("list")).Grow(1).MinHeight(0).Padding(2, 8, 8, 8).Gap(2).Children(func() {
			if len(s.Contacts) == 0 {
				ui.Column(c.Key("empty")).FillWidth().Padding(32, 16).Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Text(c, i18n.T(c, "assistant_sidebar_empty")).FontSize(14).FontWeight(500).TextColor(pal.Foreground)
					ui.Text(c, i18n.T(c, "assistant_sidebar_empty_hint")).FontSize(14).TextColor(pal.MutedForeground).TextAlign(ui.Center)
					kit.Primary(c.Key("create-first"), i18n.T(c, "assistant_contact_new_bot"), false).OnClick(openEditor("bot"))
				})
				return
			}
			if len(filtered) == 0 {
				ui.Column(c.Key("no-matches")).FillWidth().Padding(28, 16).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, i18n.T(c, "assistant_sidebar_no_matches")).FontSize(14).TextColor(pal.MutedForeground)
					kit.Secondary(c.Key("reset-filter"), i18n.T(c, "assistant_filter_clear")).OnClick(func() {
						p.sidebarQuery = ""
					})
				})
				return
			}
			for _, contact := range filtered {
				ct := contact
				selected := s.View == viewRecipient && s.Host == ct.Node && s.Selected == ct.Key
				rowKey := ct.Node.String() + "/" + ct.Key
				row := ui.ButtonBase(c.Key(rowKey)).Label(ct.displayName(c)).FillWidth().
					Padding(10, 10).Gap(12).Radius(10).AlignItems(ui.Center).Cursor(ui.CursorPointer).
					AccessSelected(selected)
				switch {
				case selected:
					row.Background(pal.Foreground.Alpha(0.08))
				case row.Hovered():
					row.Background(pal.Foreground.Alpha(0.04))
				}
				row.OnClick(func() {
					p.switchHost(ct.Node, func() { p.selectRecipient(ct.Key) })
				})
				// Context menu for Records / Edit / Delete
				row.ContextMenu(func(m *ui.Menu) {
					if a.OpenRecords != nil {
						if m.Item(i18n.T(c, "assistant_records_view")).Chosen() {
							a.OpenRecords(ct.Key)
						}
					}
					if ct.ID != "" && p.services.OpenRosterEditor != nil {
						editKind, deleteKind := "bot", "delete-bot"
						if ct.Group == "team" {
							editKind, deleteKind = "group", "delete-group"
						}
						if m.Item(i18n.T(c, "assistant_contact_edit")).Chosen() {
							p.services.OpenRosterEditor(ct.Node, editKind, ct.ID)
						}
						if m.Item(i18n.T(c, "assistant_contact_delete")).Danger().Chosen() {
							p.services.OpenRosterEditor(ct.Node, deleteKind, ct.ID)
						}
					}
				})
				row.Children(func() {
					motion := kit.BotIdle
					switch {
					case ct.Replying || ct.Running:
						motion = kit.BotWorking
					case ct.Unread || ct.WaitingCount > 0:
						motion = kit.BotUnread
					}
					renderAvatarMoving(c, ct.recipientRow, 40, motion)
					ui.Column(c.Key("meta")).Grow(1).MinWidth(0).Gap(3).Children(func() {
						ui.Row(c.Key("top-line")).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
							weight := 500
							if selected || ct.Unread {
								weight = 600
							}
							ui.Text(c.Key("name"), ct.displayName(c)).FontSize(14).FontWeight(weight).
								TextColor(pal.Foreground).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
							switch {
							case ct.WaitingCount == 1:
								ui.Box(c.Key("wait-dot")).Size(7, 7).Radius(4).Background(pal.Warning).Shrink(0)
							case ct.WaitingCount > 1:
								kit.Badge(c.Key("wait-badge"), waitingLabel(ct.WaitingCount), kit.Caution).Shrink(0)
							case ct.Failed:
								ui.Box(c.Key("fail-dot")).Size(7, 7).Radius(4).Background(pal.Danger).Shrink(0)
							case ct.Replying || ct.Running:
								ui.Box(c.Key("run-dot")).Size(7, 7).Radius(4).Background(pal.Primary).Shrink(0)
							case ct.Unread:
								ui.Box(c.Key("unread-dot")).Size(7, 7).Radius(4).Background(pal.Primary).Shrink(0)
							}
						})
						preview := p.contactPreview(c, ct)
						previewColor := pal.MutedForeground
						if ct.Unread {
							previewColor = pal.Foreground.Alpha(0.8)
						}
						ui.Row(c.Key("bottom-line")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Text(c.Key("preview"), preview).FontSize(13).TextColor(previewColor).
								SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
							if ts := formatBotTimestamp(c, ct.LastActivity); ts != "" {
								ui.Text(c.Key("ts"), ts).FontSize(12).TextColor(pal.MutedForeground).SingleLine().Shrink(0)
							}
						})
					})
				})
			}
		})

		// Bottom sticky Records button so Records stays 1 click away.
		ui.Box(c.Key("footer")).FillWidth().Padding(8, 10).BorderWidth(1, 0, 0, 0).BorderColor(pal.SidebarBorder).Children(func() {
			active := s.View == viewRecords
			btn := ui.ButtonBase(c.Key("records")).Label(i18n.T(c, "assistant_records")).FillWidth().
				Height(32).PaddingX(10).Gap(8).Radius(8).AlignItems(ui.Center).Cursor(ui.CursorPointer).
				AccessSelected(active)
			switch {
			case active:
				btn.Background(pal.Foreground.Alpha(0.08)).TextColor(pal.Foreground)
			case btn.Hovered():
				btn.Background(pal.Foreground.Alpha(0.04)).TextColor(pal.Foreground)
			default:
				btn.TextColor(pal.MutedForeground)
			}
			btn.OnClick(func() {
				if a.OpenRecords != nil {
					a.OpenRecords("")
				}
			}).Children(func() {
				ui.Icon(c, recordsNavIcon).FontSize(15).Shrink(0)
				ui.Text(c, i18n.T(c, "assistant_records")).FontSize(14).FontWeight(500).SingleLine().Grow(1)
			})
		})
	})
}
