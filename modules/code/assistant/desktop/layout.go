package desktop

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// Layout constants keep the board columns and sidebar rows on a steady rhythm.
const (
	padPanel   = 8
	gapRow     = 2
	gapColumn  = 12
	avatarSize = 28
	rowHeight  = 44
	// columnMin is the narrowest status column; below three of them the row
	// wraps instead of clipping the last column.
	columnMin = 200
)

// muted derives a secondary foreground from the theme's foreground, so the
// module reads one semantic color and keeps previews and captions quieter than
// titles without a page-local palette.
func muted(c *ui.Context) ui.Color { return theme.Foreground(c).Alpha(0.6) }

// renderNavigation draws the left sidebar: board tab at the top, then Sailry,
// Teams, Roles grouped rows. Each row shows an avatar circle (icon or initial)
// plus name and preview on two lines. The selected row uses the theme accent.
func renderNavigation(c *ui.Context, s screen, a screenActions) {
	foreground := theme.Foreground(c)
	mutedFg := muted(c)

	ui.Scroll(c.Key("nav")).Fill().Children(func() {
		ui.Column(c).FillWidth().Padding(padPanel).Gap(gapRow).Children(func() {
			// Board tab: a single-line row without avatar preview.
			navRow(c, recipientRow{Key: "board", Name: i18n.T(c, "assistant_board")}, false, s.Board, foreground, mutedFg, func() {
				if a.ShowBoard != nil {
					a.ShowBoard()
				}
			})

			if len(s.Recipients) != 0 {
				navRecipientRow(c, s, a, s.Recipients[0], foreground, mutedFg)
			}

			// Teams.
			navGroupLabel(c, "teams", i18n.T(c, "assistant_teams"), mutedFg)
			for _, r := range s.Recipients {
				if r.Group == "team" {
					navRecipientRow(c, s, a, r, foreground, mutedFg)
				}
			}

			// Roles.
			navGroupLabel(c, "roles", i18n.T(c, "assistant_roles"), mutedFg)
			for _, r := range s.Recipients {
				if r.Group == "role" {
					navRecipientRow(c, s, a, r, foreground, mutedFg)
				}
			}
		})
	})
}

// renderBody draws the main content area: either the board (three status
// columns with work item cards) or the mounted conversation.
func renderBody(c *ui.Context, s screen, a screenActions) {
	foreground := theme.Foreground(c)
	mutedFg := muted(c)

	// Errors show as a banner above the content so Board and Start stay usable
	// for recovery.
	if s.Error != "" {
		ui.Row(c.Key("err")).FillWidth().Padding(padPanel).Children(func() {
			ui.Text(c, s.Error).FontSize(12).TextColor(foreground).MaxLines(3)
		})
	}

	if s.ReadOnly && s.Board {
		ui.Row(c.Key("ro")).FillWidth().Padding(padPanel).Children(func() {
			ui.Text(c, i18n.T(c, "assistant_read_only")).FontSize(12).TextColor(mutedFg).SingleLine()
		})
	}

	if s.Board {
		renderBoard(c, s, a, foreground, mutedFg)
		return
	}

	// Conversation view.
	if s.Conversation.Render != nil {
		renderReferences(c, s.Linked, a.Locate)
		ui.Column(c.Key("conv")).Fill().MinWidth(0).MinHeight(0).Children(func() {
			s.Conversation.Render(c)
		})
		return
	}

	// No conversation: start prompt.
	renderStartPrompt(c, s, a, foreground, mutedFg)
}

// Work-item references belong to this workspace, not to the shared transcript.
func renderReferences(c *ui.Context, items []service.Item, locate func(service.Item)) {
	if len(items) == 0 {
		return
	}
	ui.Row(c.Key("references")).FillWidth().Wrap().Padding(4, padPanel).Gap(6).Children(func() {
		for _, item := range items {
			kit.Secondary(c.Key(item.ID), itemNumber(item.ID)).OnClick(func() { locate(item) })
		}
	})
}

func itemNumber(id uint64) string { return fmt.Sprintf("#T-%d", id) }

func renderBoard(c *ui.Context, s screen, a screenActions, foreground, mutedFg ui.Color) {
	ui.Scroll(c.Key("board")).Fill().Children(func() {
		ui.Column(c).FillWidth().Padding(padPanel).Gap(gapColumn).Children(func() {
			// New item input.
			// The draft lives in the controller so a failed create keeps it; the
			// controller clears it only after a successful save.
			if s.ItemDraft != nil {
				draft := s.ItemDraft
				submit := func() {
					if s.CanWrite && strings.TrimSpace(*draft) != "" && a.Create != nil {
						a.Create(*draft)
					}
				}
				ui.Row(c.Key("new")).FillWidth().Gap(8).Children(func() {
					label := i18n.T(c, "assistant_new_item")
					ui.TextInput(c.Key("title"), draft).Label(label).Placeholder(label).Grow(1).MinWidth(0).OnSubmit(submit)
					kit.PrimaryBusy(c.Key("add"), i18n.T(c, "assistant_add"), !s.CanWrite || strings.TrimSpace(*draft) == "", !s.CanWrite && !s.ReadOnly).OnClick(submit)
				})
			}

			// Three status columns side by side; a narrow window wraps them.
			ui.Row(c.Key("cols")).FillWidth().Wrap().Gap(gapColumn).AlignItems(ui.Start).Children(func() {
				boardColumn(c, "todo", i18n.T(c, "assistant_todo"), s, a, service.Todo, foreground, mutedFg)
				boardColumn(c, "wip", i18n.T(c, "assistant_in_progress"), s, a, service.InProgress, foreground, mutedFg)
				boardColumn(c, "done", i18n.T(c, "assistant_done"), s, a, service.Done, foreground, mutedFg)
			})
		})
	})
}

func boardColumn(c *ui.Context, key, title string, s screen, a screenActions, status service.Status, foreground, mutedFg ui.Color) {
	var count int
	for _, item := range s.Items {
		if item.Status == status {
			count++
		}
	}
	ui.Column(c.Key(key)).Grow(1).Basis(0).MinWidth(columnMin).Gap(8).Children(func() {
		ui.Row(c.Key("head")).FillWidth().Gap(6).AlignItems(ui.Center).Padding(0, 4).Children(func() {
			ui.Text(c, title).FontSize(12).FontWeight(600).TextColor(mutedFg).SingleLine().Shrink(1).MinWidth(0)
			ui.Text(c, fmt.Sprint(count)).FontSize(12).TextColor(mutedFg).SingleLine().Shrink(0)
		})
		if count == 0 {
			ui.Text(c, i18n.T(c, "assistant_column_empty")).FontSize(12).TextColor(mutedFg).Padding(0, 4)
			return
		}
		kit.Card(c, func() {
			for _, item := range s.Items {
				if item.Status == status {
					boardCard(c, item, s, a, foreground, mutedFg)
				}
			}
		}).FillWidth()
	})
}

func boardCard(c *ui.Context, item service.Item, s screen, a screenActions, foreground, mutedFg ui.Color) {
	detail := itemNumber(item.ID)
	// The all-projects overview names each card's project; a filtered board
	// already shows it in the header picker.
	if s.Project == boardAllProjects {
		detail += " \u00b7 " + itemProjectName(c, s, item.Project)
	}
	row := kit.Entry(c, item.ID, func() {
		kit.Record(c, item.Title, detail)
	}, nil, func() {
		// Workflow actions advance or reopen the item independently of any run.
		if s.CanWrite {
			switch item.Status {
			case service.Todo:
				kit.Action(c.Key("start"), icons.ChevronRight, i18n.T(c, "assistant_in_progress"), false).OnClick(func() {
					if a.Move != nil {
						a.Move(item, service.InProgress)
					}
				})
			case service.InProgress:
				kit.Action(c.Key("done"), icons.Check, i18n.T(c, "assistant_done"), false).OnClick(func() {
					if a.Move != nil {
						a.Move(item, service.Done)
					}
				})
			case service.Done:
				kit.Action(c.Key("reopen"), icons.RotateCw, i18n.T(c, "assistant_todo"), false).OnClick(func() {
					if a.Move != nil {
						a.Move(item, service.Todo)
					}
				})
			}
		}
		// Link / Open. Linking binds the current conversation, so the
		// overview offers it only on cards of that conversation's project.
		if s.AvailableLinks[item.ID] {
			kit.Action(c.Key("open"), icons.Maximize, i18n.T(c, "assistant_open"), false).OnClick(func() {
				if a.Open != nil {
					a.Open(item)
				}
			})
		} else if s.CanLink && item.Project == s.LinkProject {
			kit.Action(c.Key("link"), icons.Plus, i18n.T(c, "assistant_link"), false).OnClick(func() {
				if a.Link != nil {
					a.Link(item)
				}
			})
		}
	})
	revealed := ui.Local(row, "assistant-item-reveal", func() bool { return false })
	if item.ID == s.Located {
		row.Background(foreground.Alpha(0.09))
		if !*revealed {
			*revealed = true
			row.ScrollIntoView()
		}
	} else {
		*revealed = false
	}
}

// itemProjectName labels a card's project from the board's picker options;
// the zero project is "No project".
func itemProjectName(c *ui.Context, s screen, id protocol.ProjectID) string {
	if id != (protocol.ProjectID{}) {
		key := id.String()
		for _, p := range s.Projects {
			if p.Key == key && p.Name != "" {
				return p.Name
			}
		}
	}
	return i18n.T(c, "assistant_no_project")
}

func renderStartPrompt(c *ui.Context, s screen, a screenActions, foreground, mutedFg ui.Color) {
	ui.Column(c.Key("start-prompt")).Fill().Padding(24).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, i18n.T(c, "assistant_start_title")).FontSize(14).FontWeight(600).TextColor(foreground)
		var desc string
		for _, r := range s.Recipients {
			if r.Key == s.Selected {
				switch r.Group {
				case "team":
					desc = i18n.T(c, "assistant_start_team")
				case "role":
					desc = i18n.T(c, "assistant_start_role")
				}
			}
		}
		if desc == "" {
			desc = i18n.T(c, "assistant_start_sailry")
		}
		if s.CheckOutcome {
			desc = i18n.T(c, "assistant_check_detail")
		}
		ui.Text(c, desc).FontSize(12).TextColor(mutedFg).MaxLines(3)
		if s.CanStart || s.Starting {
			label := i18n.T(c, "assistant_start")
			if s.CheckOutcome {
				label = i18n.T(c, "assistant_check_outcome")
			}
			kit.PrimaryBusy(c.Key("go"), label, !s.CanStart, s.Starting).OnClick(func() {
				if a.Start != nil {
					a.Start()
				}
			})
		}
	})
}

// renderDetails draws the right details column: Waiting for you / Following.
func renderDetails(c *ui.Context, s screen, a screenActions) {
	mutedFg := muted(c)

	ui.Scroll(c.Key("details")).Fill().Children(func() {
		ui.Column(c).FillWidth().Padding(padPanel).Gap(gapColumn).Children(func() {
			// Waiting for you.
			ui.Text(c, i18n.T(c, "assistant_waiting")).FontSize(12).FontWeight(600).TextColor(mutedFg).SingleLine()
			var waitCount int
			for _, act := range s.Activities {
				if act.Waiting {
					waitCount++
					renderActivity(c, act, a)
				}
			}
			if waitCount == 0 {
				ui.Text(c, i18n.T(c, "assistant_waiting_empty")).FontSize(12).TextColor(mutedFg)
			}

			// Following.
			ui.Text(c, i18n.T(c, "assistant_following")).FontSize(12).FontWeight(600).TextColor(mutedFg).SingleLine()
			var followCount int
			for _, act := range s.Activities {
				if !act.Waiting {
					followCount++
					renderActivity(c, act, a)
				}
			}
			if followCount == 0 {
				ui.Text(c, i18n.T(c, "assistant_following_empty")).FontSize(12).TextColor(mutedFg)
			}
		})
	})
}

func renderActivity(c *ui.Context, act activityRow, a screenActions) {
	kit.Entry(c, act.Key, func() {
		kit.Record(c, act.Title, act.Detail)
	}, nil, func() {
		kit.Action(c.Key("go"), icons.Maximize, i18n.T(c, "assistant_open"), false).OnClick(func() {
			if a.OpenActivity != nil {
				a.OpenActivity(act.Key)
			}
		})
	})
}

// renderTitle draws the shell header: heading plus the project picker, which
// lives here rather than above the sidebar.
func renderTitle(c *ui.Context, s screen, a screenActions) {
	foreground := theme.Foreground(c)
	mutedFg := muted(c)

	ui.Row(c.Key("title")).Gap(8).AlignItems(ui.Center).Children(func() {
		heading := s.Heading
		if s.Board {
			heading = i18n.T(c, "assistant_board")
		}
		if heading != "" {
			ui.Text(c, heading).FontSize(14).FontWeight(600).TextColor(foreground).SingleLine().Shrink(1).MinWidth(0)
		}
		if len(s.Projects) > 1 {
			options := make([]kit.SelectOption, len(s.Projects))
			for i, p := range s.Projects {
				label := p.Name
				switch {
				case p.Key == boardAllProjects:
					label = i18n.T(c, "assistant_all_projects")
				case label == "":
					label = i18n.T(c, "assistant_no_project")
				}
				options[i] = kit.SelectOption{Value: p.Key, Label: label}
			}
			chosen := s.Project
			el, changed := kit.SelectField(c, "project-pick", &chosen, kit.SelectProps{
				Label:       i18n.T(c, "assistant_project"),
				Placeholder: i18n.T(c, "assistant_no_project"),
				Options:     options,
			})
			el.MinWidth(0)
			if changed && a.SelectProject != nil {
				a.SelectProject(chosen)
			}
		} else if len(s.Projects) == 1 && s.Projects[0].Name != "" {
			ui.Text(c, s.Projects[0].Name).FontSize(12).TextColor(mutedFg).SingleLine()
		}
		// Waiting badge on the recipient's row in the header.
		for _, r := range s.Recipients {
			if !s.Board && r.Key == s.Selected && r.Waiting {
				ui.Text(c, i18n.T(c, "assistant_waiting_badge")).FontSize(10).TextColor(mutedFg)
				break
			}
		}
	})
}

func navRecipientRow(c *ui.Context, s screen, a screenActions, row recipientRow, foreground, mutedFg ui.Color) {
	navRow(c, row, true, s.Selected == row.Key && !s.Board, foreground, mutedFg, func() { a.Select(row.Key) })
}

// navGroupLabel renders a small section header label for Teams / Roles.
func navGroupLabel(c *ui.Context, key, label string, mutedFg ui.Color) {
	ui.Row(c.Key(key+"-lbl")).FillWidth().Padding(4, 0).Children(func() {
		ui.Text(c, label).FontSize(11).FontWeight(600).TextColor(mutedFg).SingleLine()
	})
}

// navRow renders one focusable sidebar button named by its label. Object rows
// (twoLine) show avatar, name and latest message; the board row is one line.
// Selection uses a background tint, not font weight.
func navRow(c *ui.Context, entry recipientRow, twoLine, selected bool, foreground, mutedFg ui.Color, onClick func()) {
	row := ui.ButtonBase(c.Key(entry.Key)).Label(entry.Name).FillWidth().Padding(6, 8).Radius(6).OnClick(onClick)
	if twoLine {
		row.MinHeight(rowHeight)
	}
	if selected {
		row.Background(foreground.Alpha(0.08)).AccessSelected(true)
	} else if row.Hovered() {
		row.Background(foreground.Alpha(0.05))
	}
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
			if !twoLine {
				ui.Icon(c, boardIcon).FontSize(16).TextColor(mutedFg).Shrink(0)
				ui.Text(c, entry.Name).FontSize(13).TextColor(foreground).SingleLine().Shrink(1)
				return
			}
			renderAvatar(c, entry, foreground)
			preview := entry.Preview
			if preview == "" {
				preview = i18n.T(c, "assistant_no_messages")
			}
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, entry.Name).FontSize(13).TextColor(foreground).SingleLine().Ellipsis("…")
				ui.Text(c, preview).FontSize(11).TextColor(mutedFg).SingleLine().Ellipsis("…")
			})
		})
	})
}

var boardIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"><rect x="4" y="5" width="16" height="14" rx="3"/><path d="M9.3 5v14m5.4-14v9"/></svg>`))

// The pinned SDK does not export Kit's generated avatar renderer. Keep a
// named glyph or initial rather than copying the renderer into Code.
func renderAvatar(c *ui.Context, entry recipientRow, foreground ui.Color) {
	radius := float32(avatarSize / 2)
	if entry.Group == "team" {
		radius = 8
	}
	box := ui.Box(c.Key("av")).Size(avatarSize, avatarSize).Radius(radius).Background(foreground.Alpha(0.10)).Shrink(0).Center()
	box.Children(func() {
		if glyph := recipientGlyph(entry); glyph != nil {
			ui.Icon(c, glyph).FontSize(14).TextColor(foreground)
		} else {
			ui.Text(c, nameInitial(entry.Name)).FontSize(12).TextColor(foreground).SingleLine()
		}
	})
}

func recipientGlyph(entry recipientRow) *ui.SVG {
	if entry.Key == sailry {
		return assistantIcon
	}
	switch entry.Icon {
	case "folder":
		return icons.Folder
	case "terminal", "code":
		return icons.Terminal
	case "globe", "server":
		return icons.Network
	case "database":
		return icons.Database
	case "profile":
		return icons.User
	case "tools":
		return icons.Settings2
	}
	return nil
}

// nameInitial returns the first rune of name, uppercased, keeping CJK intact.
func nameInitial(name string) string {
	for _, r := range strings.TrimSpace(name) {
		return string(unicode.ToUpper(r))
	}
	return "?"
}

// statusLabel returns a localized short label for a work-item status.
func statusLabel(c *ui.Context, status service.Status) string {
	switch status {
	case service.Todo:
		return i18n.T(c, "assistant_todo")
	case service.InProgress:
		return i18n.T(c, "assistant_in_progress")
	case service.Done:
		return i18n.T(c, "assistant_done")
	}
	return string(status)
}
