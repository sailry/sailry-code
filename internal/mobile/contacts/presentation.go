package contacts

import (
	"cmp"
	"maps"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func outline(path string) *ui.SVG {
	return ui.MustParseSVG([]byte("<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='currentColor' stroke-width='1.8' stroke-linecap='round' stroke-linejoin='round'>" + path + "</svg>"))
}

var (
	backIcon    = outline("<path d='M15 6l-6 6 6 6'/>")
	memberCheck = outline("<path d='m5 12 5 5L19 7' stroke-width='2.4'/>")
	modelIcon   = outline("<rect x='5' y='5' width='14' height='14' rx='2'/><path d='M9 9h6v6H9zM8 2v3m4-3v3m4-3v3M8 19v3m4-3v3m4-3v3M2 8h3m-3 4h3m-3 4h3M19 8h3m-3 4h3m-3 4h3'/>")
)

type bodyMode uint8

const (
	editing bodyMode = iota
	modelPicker
	pending
	working
	unavailable
)

func (v *View) mode() bodyMode {
	switch {
	case v.unavailable:
		return unavailable
	case v.working:
		return working
	case v.request != "":
		return pending
	case v.picking != "":
		return modelPicker
	default:
		return editing
	}
}

func (v *View) title() string {
	if v.picking != "" {
		return i18n.T("contact_choose_model")
	}
	if v.kind == "team" {
		if v.revision > 0 {
			return i18n.T("contact_edit_group")
		}
		return i18n.T("contact_new_group")
	}
	if v.revision > 0 {
		return i18n.T("contact_edit_assistant")
	}
	return i18n.T("contact_new_assistant")
}

func (v *View) back() {
	if !v.Back() {
		v.exit()
	}
}

func (v *View) status() string {
	if v.request != "" {
		return i18n.T("common_checking_result")
	}
	if v.confirm {
		return i18n.T("common_removing")
	}
	return i18n.T("common_saving")
}

func (v *View) labels() (placeholder, remove string) {
	if v.kind == "team" {
		return i18n.T("contact_group_name"), i18n.T("contact_remove_group")
	}
	return i18n.T("contact_assistant_name"), i18n.T("contact_remove_assistant")
}

func (v *View) askRemove() {
	v.confirm, v.notice = true, ""
	v.publish()
}

func (v *View) removalMessage() string {
	name := str(v.original, "name")
	if v.kind == "team" {
		return i18n.With("contact_confirm_group_text", "name", name)
	}
	return i18n.With("contact_confirm_assistant_text", "name", name)
}

func removalFraction(h, bottom float32) float32 {
	return max(float32(.28), (222+min(bottom, 64))/max(h, 1))
}

func portraitLabels() []string {
	return []string{i18n.T("avatar_drop"), i18n.T("avatar_star"), i18n.T("avatar_square"), i18n.T("avatar_flower"), i18n.T("avatar_ghost")}
}

func portraitSize(width float32) float32 {
	return min(float32(50), max(float32(36), (width-48)/5))
}

// Each assistant appears once. Missing members remain removable even when
// the host no longer lists any assistants.
func (v *View) eachMember(row func(id, name string, divider bool), missing func(string)) bool {
	shown := map[string]bool{}
	for _, b := range v.bots {
		id, role := strings.CutPrefix(b.ID, "role:")
		if !role || b.Group || id == "" || shown[id] {
			continue
		}
		row(id, b.Name, len(shown) > 0)
		shown[id] = true
	}
	for _, id := range v.members {
		if !shown[id] {
			missing(id)
		}
	}
	return len(shown) > 0
}

func modelTitle(m inbox.ModelOption) string {
	return cmp.Or(str(m.Model, "display_name"), str(m.Model, "id"))
}

func (v *View) modelName(model obj) string {
	name := str(model, "model")
	if name == "" {
		if v.kind == "team" {
			return i18n.T("contact_follow_assistant")
		}
		return i18n.T("contact_follow_default")
	}
	for _, m := range v.models {
		if m.Matches(model) {
			return modelTitle(m)
		}
	}
	return name
}

func memberModelLabel(member, name string, model obj) string {
	sep := i18n.T("common_clause_separator")
	label := i18n.T("contact_choose_model") + sep + member + sep + name
	if effort := wire.EffortLabel(model["effort"]); effort != "" && effort != "default" {
		label += sep + effort
	}
	return label
}

func (v *View) pick(id string) {
	v.picking, v.notice = id, ""
	v.publish()
}

func (v *View) currentModel() obj {
	if v.kind == "team" {
		return child(v.overrides, v.picking)
	}
	return v.model
}

func (v *View) selectModel(model obj) {
	if v.kind == "role" {
		v.model = model
	} else if model == nil {
		delete(v.overrides, v.picking)
	} else {
		v.overrides[v.picking] = model
	}
	v.picking = ""
	v.publish()
}

func (v *View) modelChoice(m inbox.ModelOption, current obj) (bool, func(any)) {
	selected := m.Matches(current)
	return selected, func(effort any) {
		next := obj{"provider": m.Provider["id"], "model": m.Model["id"]}
		if selected {
			next = maps.Clone(current)
		}
		next["effort"] = effort
		v.selectModel(next)
	}
}
