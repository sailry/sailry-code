package desktop

import (
	"strings"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

const groupNameField = "group-name"

// groupCreateForm is the navigation's draft of a new group chat, local to
// the section that shows it. Only Create saves the group definition, so
// Cancel and Escape drop it without a write; a failed create keeps it.
type groupCreateForm struct {
	open, busy bool
	name       string
	picked     map[string]bool // recipient keys: "team:<id>" or "role:<id>"
	problem    string          // i18n key of the validation message
	err        string          // last failed create
	focus      string
	attempt    int // ignores the result of a create superseded by a reset
}

func (f *groupCreateForm) reset() {
	*f = groupCreateForm{attempt: f.attempt + 1}
}

func (f *groupCreateForm) start() {
	f.reset()
	f.open, f.picked, f.focus = true, make(map[string]bool), groupNameField
}

func (f *groupCreateForm) toggle(key string, on bool) {
	if on {
		f.picked[key] = true
	} else {
		delete(f.picked, key)
	}
	f.problem = ""
}

// members lists the picked candidates still present, so a team or role
// removed while the form is open is neither shown as picked nor submitted.
func (f *groupCreateForm) members(candidates []recipientRow) []recipientRow {
	var out []recipientRow
	for _, r := range candidates {
		if f.picked[r.Key] {
			out = append(out, r)
		}
	}
	return out
}

func groupCandidates(rows []recipientRow) (teams, roles []recipientRow) {
	for _, r := range rows {
		switch r.Group {
		case "team":
			teams = append(teams, r)
		case "role":
			roles = append(roles, r)
		}
	}
	return teams, roles
}

// groupDefaultName names an unnamed group by its members, the same text the
// name field's placeholder shows.
func groupDefaultName(c *ui.Context, members []recipientRow) string {
	names := make([]string, len(members))
	for i, r := range members {
		names[i] = r.displayName(c)
	}
	return strings.Join(names, i18n.T(c, "assistant_group_name_separator"))
}

// submit validates and starts one create. done may run after the section
// closed or the form restarted; attempt keeps that late result out.
func (f *groupCreateForm) submit(c *ui.Context, candidates []recipientRow, s screen, a screenActions) {
	if f.busy || !s.CanCreateGroup || a.CreateGroup == nil {
		return
	}
	members := f.members(candidates)
	if len(members) == 0 {
		f.problem = "assistant_group_members_required"
		return
	}
	name := strings.TrimSpace(f.name)
	if name == "" {
		name = groupDefaultName(c, members)
	}
	keys := make([]string, len(members))
	for i, r := range members {
		keys[i] = r.Key
	}
	f.busy, f.err, f.problem = true, "", ""
	attempt := f.attempt
	a.CreateGroup(name, keys, func(err error) {
		if f.attempt != attempt {
			return
		}
		if err != nil {
			f.busy, f.err = false, err.Error()
			return
		}
		f.reset()
	})
}

// renderGroupCreate is the inline form under the group chat heading. The
// Harness SDK exposes no Kit dialog to modules and a page-local modal would
// bypass Kit's frost, so it opens in place in the sidebar column.
func renderGroupCreate(c *ui.Context, f *groupCreateForm, s screen, a screenActions) {
	p, m := theme.Of(c), metricsOf(c)
	teams, roles := groupCandidates(s.Recipients)
	candidates := append(append([]recipientRow(nil), teams...), roles...)
	locked := f.busy || !s.CanCreateGroup
	cancel := func() {
		if !f.busy {
			f.reset()
		}
	}
	submit := func() { f.submit(c, candidates, s, a) }
	form := ui.Column(c.Key("group-create")).FillWidth().Margin(m.hair, 0, m.tight, 0).Padding(m.item).Gap(m.item).
		Radius(p.Radius).Border(1, p.Border).Label(i18n.T(c, "assistant_group_new"))
	form.OnShortcut(0, ui.KeyEscape, cancel)
	form.Children(func() {
		if f.err != "" {
			groupMessage(c, "err", f.err)
		}
		label := i18n.T(c, "assistant_group_name")
		placeholder := i18n.T(c, "assistant_group_name_placeholder")
		if picked := f.members(candidates); len(picked) > 0 {
			placeholder = groupDefaultName(c, picked)
		}
		ui.TextInput(c.Key("name"), &f.name).Label(label).Placeholder(placeholder).FillWidth().
			Disabled(f.busy).FocusBind(&f.focus, groupNameField).OnSubmit(submit)
		if len(candidates) == 0 {
			ui.Column(c.Key("empty")).FillWidth().Gap(m.hair).Padding(m.tight, 0).Children(func() {
				ui.Text(c, i18n.T(c, "assistant_group_members_empty")).FontSize(m.caption).FontWeight(500).TextColor(p.SidebarForeground)
				ui.Text(c, i18n.T(c, "assistant_group_members_empty_hint")).FontSize(m.caption).TextColor(p.Description())
			})
		} else {
			groupMemberList(c, f, "teams", i18n.T(c, "assistant_teams"), teams, f.busy)
			groupMemberList(c, f, "roles", i18n.T(c, "assistant_roles"), roles, f.busy)
		}
		if f.problem != "" {
			groupMessage(c, "problem", i18n.T(c, f.problem))
		}
		ui.Row(c.Key("footer")).FillWidth().Gap(m.item).Justify(ui.End).Wrap().Children(func() {
			kit.Secondary(c.Key("cancel"), i18n.T(c, "assistant_group_cancel")).Disabled(f.busy).OnClick(cancel)
			kit.PrimaryBusy(c.Key("create"), i18n.T(c, "assistant_group_create"), len(candidates) == 0 || locked, f.busy).OnClick(submit)
		})
	})
}

// groupMessage is a validation or create failure inside the form.
func groupMessage(c *ui.Context, key, text string) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c.Key(key)).FillWidth().Gap(m.tight).AlignItems(ui.Start).Role(ui.RoleAlert).Label(text).Children(func() {
		ui.Icon(c, icons.CircleX).FontSize(m.caption).TextColor(p.Danger).Shrink(0)
		ui.Text(c, text).FontSize(m.caption).TextColor(p.Danger).MaxLines(3).Shrink(1).MinWidth(0)
	})
}

// groupMemberList is the checkable teams or roles of one kind, with the
// sidebar's label row and avatars; a kind without candidates is left out.
func groupMemberList(c *ui.Context, f *groupCreateForm, key, title string, rows []recipientRow, locked bool) {
	if len(rows) == 0 {
		return
	}
	p, m := theme.Of(c), metricsOf(c)
	picked := 0
	for _, r := range rows {
		if f.picked[r.Key] {
			picked++
		}
	}
	ui.Column(c.Key(key)).FillWidth().Gap(m.hair).Children(func() {
		ui.Row(c.Key("lbl")).FillWidth().Gap(m.tight).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(m.caption).FontWeight(500).TextColor(p.MutedForeground).SingleLine().Shrink(1).MinWidth(0)
			if picked > 0 {
				ui.Text(c, i18n.T(c, "assistant_group_picked", "count", picked)).FontSize(m.caption).TextColor(p.Description()).SingleLine().Shrink(0)
			}
		})
		for _, r := range rows {
			name := r.displayName(c)
			on := f.picked[r.Key]
			ui.Row(c.Key(r.Key)).FillWidth().MinHeight(m.avatar).Gap(m.item).AlignItems(ui.Center).Children(func() {
				ui.Checkbox(c.Key("check"), &on, "").Label(name).Disabled(locked).Shrink(0).OnChange(func() { f.toggle(r.Key, on) })
				renderAvatarAt(c, r, m.cardAvatar)
				ui.Text(c, name).FontSize(m.title).TextColor(p.SidebarForeground).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
			})
		}
	})
}
