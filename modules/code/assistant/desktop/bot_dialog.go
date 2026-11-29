package desktop

import (
	"errors"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// botDialogRequest opens the Bot editor: id "" creates a Bot, any other id
// edits that one (DefaultBotID is the built-in Assistant).
type botDialogRequest struct {
	seq uint64
	id  string
}

const botNameField = "bot-name"

type botDialogState struct {
	open, busy, deleteAsk bool
	lastSeq, lastLifetime uint64
	lastHost              protocol.NodeID
	id                    string
	revision              uint64
	model                 *protocol.RoleModel
	name, instructions    string
	avatar                string
	host, visibility      string
	problem, focus        string
	attempt               int
}

type botUIKey struct{}

func botUIOf(c *ui.Context) *botDialogState {
	return ui.Local(c.Root(), botUIKey{}, func() botDialogState { return botDialogState{} })
}

func (f *botDialogState) close() {
	*f = botDialogState{lastSeq: f.lastSeq, lastLifetime: f.lastLifetime, lastHost: f.lastHost, attempt: f.attempt + 1}
}

func (f *botDialogState) sync(s screen) {
	if s.Host != f.lastHost {
		f.lastHost = s.Host
		if f.open {
			f.close()
		}
	}
	if s.PageLifetime != f.lastLifetime {
		f.lastLifetime = s.PageLifetime
		if f.busy {
			f.busy = false
			f.attempt++
		}
	}
	if s.BotDialog.seq == 0 || s.BotDialog.seq == f.lastSeq {
		return
	}
	seq := s.BotDialog.seq
	f.close()
	f.lastSeq, f.open, f.focus = seq, true, botNameField
	f.host, f.visibility = s.Host.String(), string(protocol.ProjectVisibilityShared)
	if s.BotDialog.id == "" {
		return
	}
	for _, b := range s.Bots {
		if b.ID == s.BotDialog.id {
			f.id, f.revision, f.name, f.instructions, f.model, f.avatar = b.ID, b.Revision, b.Name, b.Instructions, b.Model, b.Avatar
			if b.Visibility != "" {
				f.visibility = string(b.Visibility)
			}
			return
		}
	}
	// The Bot is gone; editing it would recreate nothing.
	f.open = false
}

// botLeads counts the projects the Bot leads; such a Bot is not deleted.
func botLeads(s screen, id string) int {
	lead, n := service.BotLead(id), 0
	for _, ch := range s.Charters {
		if ch.Lead == lead {
			n++
		}
	}
	return n
}

// renderBotDialog is the Bot editor: name and instructions, plus Delete for
// an owner Bot that leads no project. A Bot's model keeps what it has; the
// composer picks the model of the chats started on the desktop.
func renderBotDialog(c *ui.Context, s screen, a screenActions) {
	f := botUIOf(c)
	f.sync(s)
	if !f.open {
		return
	}
	p, m := theme.Of(c), metricsOf(c)
	builtin := f.id == service.DefaultBotID
	heading := i18n.T(c, "assistant_bot_new")
	if f.id != "" {
		heading = i18n.T(c, "assistant_bot_settings")
	}
	locked := f.busy || !s.CanWrite
	cancel := func() {
		if !f.busy {
			f.close()
		}
	}
	finish := func(attempt int) func(error) {
		return func(err error) {
			if f.attempt != attempt {
				return
			}
			if err != nil {
				f.busy, f.problem = false, err.Error()
				return
			}
			f.close()
		}
	}
	submit := func() {
		if locked || a.SaveBot == nil {
			return
		}
		name := strings.TrimSpace(f.name)
		if name == "" && !builtin {
			f.problem = i18n.T(c, "assistant_bot_name_required")
			return
		}
		f.busy, f.problem = true, ""
		draft := service.Bot{ID: f.id, Name: name, Avatar: f.avatar, Instructions: strings.TrimSpace(f.instructions), Model: f.model,
			Visibility: protocol.ProjectVisibility(f.visibility)}
		done, created := finish(f.attempt), f.id == ""
		if host, ok := s.hostByKey(f.host); created && ok && host != s.Host && a.SaveBotOn != nil {
			// A Bot for another host is saved there; its chat opens on that host.
			a.SaveBotOn(host, draft, func(_ service.Bot, err error) { done(err) })
			return
		}
		a.SaveBot(draft, f.revision, func(saved service.Bot, err error) {
			done(err)
			if err != nil || !created || saved.ID == "" {
				return
			}
			// A Bot made from the lead picker becomes the lead; any other
			// new Bot opens its own chat.
			if lead := charterUIOf(c); lead.open {
				lead.lead, lead.problem = service.BotLead(saved.ID), ""
			} else if a.Select != nil {
				a.Select(service.BotLead(saved.ID))
			}
		})
	}
	remove := func() {
		if locked || builtin || f.id == "" || a.DeleteBot == nil {
			return
		}
		f.deleteAsk = true
	}

	w, _ := c.Size()
	width := min(w-40-2*taskDialogInset, c.Theme().Space(120))
	open := true
	panel := kit.Dialog(c.Key("bot-dialog"), &open, func() {
		frame := ui.Column(c.Key("frame")).Width(width).Shrink(1).MinHeight(0).Gap(m.section)
		frame.OnShortcut(ui.Cmd, ui.KeyEnter, submit)
		frame.Children(func() {
			ui.Row(c.Key("head")).FillWidth().Shrink(0).MinHeight(m.control).AlignItems(ui.Center).
				Padding(0, taskDialogClear-taskDialogInset+m.item, 0, 0).Children(func() {
				ui.Text(c.Key("title"), heading).FontSize(m.heading).TextColor(p.PopoverForeground).
					SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			})
			ui.Scroll(c.Key("body")).FillWidth().Shrink(1).MinHeight(0).Children(func() {
				ui.Column(c.Key("fields")).FillWidth().Gap(m.inset).Children(func() {
					taskStackField(c, "avatar", i18n.T(c, "assistant_bot_avatar"), func() {
						id := f.id
						if id == "" {
							id = "new"
						}
						kit.BotAvatarPicker(c, "avatar-picker", &f.avatar, kit.BotAvatarPickerProps{
							Label: i18n.T(c, "assistant_bot_avatar"), None: i18n.T(c, "assistant_bot_avatar_default"),
							Shuffle: i18n.T(c, "assistant_bot_avatar_shuffle"),
							Default: botAvatarValue(builtin, id, ""), Disabled: locked,
						})
					})
					taskStackField(c, "name", i18n.T(c, "assistant_bot_name"), func() {
						placeholder := i18n.T(c, "assistant_bot_name_placeholder")
						if builtin {
							placeholder = i18n.T(c, assistantBotNameKey)
						}
						ui.TextInput(c.Key("name-input"), &f.name).Label(i18n.T(c, "assistant_bot_name")).
							Placeholder(placeholder).FillWidth().Disabled(locked).
							FocusBind(&f.focus, botNameField).OnSubmit(submit)
					})
					if f.id == "" && s.multiHost() {
						taskStackField(c, "host", i18n.T(c, "assistant_bot_host"), func() {
							options := make([]kit.SelectOption, len(s.Hosts))
							for i, h := range s.Hosts {
								options[i] = kit.SelectOption{Value: h.Node.String(), Label: h.Label}
							}
							el, _ := kit.SelectField(c.Key("host-dd"), "assistant-bot-host", &f.host, kit.SelectProps{
								Label: i18n.T(c, "assistant_bot_host"), Options: options, Disabled: locked,
							})
							el.FillWidth()
						})
					}
					if !builtin {
						taskStackField(c, "visibility", i18n.T(c, "assistant_bot_visibility"), func() {
							choices := []string{string(protocol.ProjectVisibilityShared), string(protocol.ProjectVisibilityPrivate)}
							idx := 0
							if f.visibility == choices[1] {
								idx = 1
							}
							seg := kit.Segmented(c, "visibility-seg", &idx, []string{
								i18n.T(c, "assistant_bot_visibility_shared"), i18n.T(c, "assistant_bot_visibility_private"),
							}, kit.SegmentedProps{Disabled: locked}).Label(i18n.T(c, "assistant_bot_visibility"))
							if seg.Changed() && idx >= 0 && idx < len(choices) {
								f.visibility = choices[idx]
							}
							hint := "assistant_bot_visibility_shared_hint"
							if idx == 1 {
								hint = "assistant_bot_visibility_private_hint"
							}
							ui.Text(c.Key("hint"), i18n.T(c, hint)).FontSize(kit.RowFont).TextColor(p.Description())
						})
					}
					taskStackField(c, "instructions", i18n.T(c, "assistant_bot_instructions"), func() {
						taskTextArea(c, "instructions-input", &f.instructions,
							i18n.T(c, "assistant_bot_instructions"), i18n.T(c, "assistant_bot_instructions_placeholder"), locked)
						ui.Text(c.Key("hint"), i18n.T(c, "assistant_bot_instructions_hint")).FontSize(kit.RowFont).TextColor(p.Description())
					})
					if f.id != "" && !builtin {
						if n := botLeads(s, f.id); n > 0 {
							ui.Text(c.Key("leads"), i18n.T(c, "assistant_bot_leads_projects", "count", n)).
								FontSize(kit.RowFont).TextColor(p.Description())
						}
					}
					if f.problem != "" {
						ui.Text(c.Key("problem"), f.problem).FillWidth().FontSize(kit.RowFont).TextColor(p.Danger)
					}
				})
			})
			ui.Row(c.Key("actions")).FillWidth().Shrink(0).Gap(m.item).AlignItems(ui.Center).Children(func() {
				if f.id != "" && !builtin {
					kit.Secondary(c.Key("delete"), i18n.T(c, "assistant_bot_delete")).TextColor(p.Danger).
						Disabled(locked || botLeads(s, f.id) > 0).OnClick(remove)
				}
				ui.Box(c.Key("gap")).Grow(1)
				kit.Secondary(c.Key("cancel"), i18n.T(c, "assistant_group_cancel")).Disabled(f.busy).OnClick(cancel)
				kit.PrimaryBusy(c.Key("save"), i18n.T(c, "assistant_task_save"), locked, f.busy).OnClick(submit)
			})
		})
	})
	panel.Label(heading)
	if !open {
		cancel()
	}
	if f.deleteAsk {
		deleteTitle := i18n.T(c, "assistant_bot_delete_title")
		choice := kit.Confirm(c.Key("bot-delete"), &f.deleteAsk, kit.Confirmation{
			Title:       deleteTitle,
			Message:     i18n.T(c, "assistant_bot_delete_confirm"),
			Buttons:     []string{i18n.T(c, "assistant_group_cancel"), deleteTitle},
			Default:     0,
			Cancel:      0,
			Destructive: []int{1},
		})
		if choice == 1 && !locked && !builtin && f.id != "" && a.DeleteBot != nil {
			f.busy, f.problem = true, ""
			a.DeleteBot(f.id, f.revision, finish(f.attempt))
		}
	}
}

func (p *workbench) openBotDialog(id string) {
	p.botDialogSeq++
	p.botDialogReq = botDialogRequest{seq: p.botDialogSeq, id: id}
	p.invalidate()
}

func (p *workbench) saveBot(draft service.Bot, expectedRev uint64, done func(service.Bot, error)) {
	if !p.projection.CanWrite {
		done(service.Bot{}, errors.New("assistant workspace unavailable"))
		return
	}
	useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
	var saved service.Bot
	p.runAfter(func() error {
		var err error
		if useNode {
			saved, err = callNodeBoard[service.Bot](services, ctx, "bot_save", protocol.ProjectID{}, map[string]any{
				"bot": draft, "expected_revision": expectedRev,
			})
			return err
		}
		if store == nil {
			return errors.New("assistant workspace unavailable")
		}
		saved, err = store.SaveBot(draft, expectedRev)
		return err
	}, func(err error) {
		// The catalog learns the new Bot before the page redraws, so the
		// caller can select its chat.
		if err == nil {
			p.data.addBots(p.bots)
		}
		done(saved, err)
	})
}

func (p *workbench) deleteBot(id string, expectedRev uint64, done func(error)) {
	if !p.projection.CanWrite {
		done(errors.New("assistant workspace unavailable"))
		return
	}
	useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
	p.runAfter(func() error {
		if useNode {
			_, err := callNodeBoard[struct{}](services, ctx, "bot_delete", protocol.ProjectID{}, map[string]any{
				"id": id, "expected_revision": expectedRev,
			})
			return err
		}
		if store == nil {
			return errors.New("assistant workspace unavailable")
		}
		return store.DeleteBot(id, expectedRev)
	}, func(err error) {
		if err == nil && p.selected == service.BotLead(id) {
			p.selectRecipient(sailry)
		}
		done(err)
	})
}

// saveBotOn creates a Bot on another host, then opens that host and the
// Bot's chat there.
func (p *workbench) saveBotOn(node protocol.NodeID, draft service.Bot, done func(service.Bot, error)) {
	services := p.services
	if !p.projection.CanWrite || services.Async == nil || services.Post == nil {
		done(service.Bot{}, errors.New("assistant workspace unavailable"))
		return
	}
	remoteSvc := hostServices(p.hosts.base, node)
	ctx := p.ctx
	if !services.Async(func() {
		saved, err := callNodeBoard[service.Bot](remoteSvc, ctx, "bot_save", protocol.ProjectID{}, map[string]any{
			"bot": draft, "expected_revision": 0,
		})
		services.Post(func(*ui.Context) {
			if p.closed || !p.active {
				return
			}
			done(saved, err)
			if err == nil {
				p.selectRecipientOn(node, service.BotLead(saved.ID))
			}
		})
	}) {
		done(service.Bot{}, errors.New("assistant workspace unavailable"))
	}
}
