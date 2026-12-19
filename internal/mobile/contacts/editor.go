// Package contacts edits the host's assistant and group directory.
package contacts

import (
	"context"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/mobile"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type obj = wire.Object

var str = wire.String
var child = mobile.ObjectAt

var icons = []string{"bot-drop-pink", "bot-star-yellow", "bot-square-blue", "bot-flower-green", "bot-ghost-violet"}

func IconIndex(icon string) int { return slices.Index(icons, icon) }

type View struct {
	Recovering                                            func() bool
	Avatar                                                func(*ui.Context, string, bool, float32)
	ctx                                                   context.Context
	cancel                                                context.CancelFunc
	client                                                wire.Client
	scope                                                 obj
	post                                                  func(func())
	exit                                                  func()
	bots                                                  []inbox.Bot
	models                                                []inbox.ModelOption
	scroll                                                *ui.ScrollState
	signals                                               *viewSignals
	kind, id, name, description, instructions, icon, lead string
	revision                                              int64
	original, model, overrides                            obj
	members                                               []string
	notice, picking, request                              string
	confirm, working, unavailable                         bool
}

func revision(o obj) int64 {
	n, _ := wire.Integer(o["revision"])
	return n
}

func New(parent context.Context, client wire.Client, scope obj, post func(func()), exit func()) *View {
	if scope == nil {
		scope = obj{}
	}
	ctx, cancel := context.WithCancel(parent)
	v := &View{ctx: ctx, cancel: cancel, client: client, scope: scope, post: post, exit: exit, kind: str(scope, "kind"), overrides: obj{}}
	v.bots, _ = scope["bots"].([]inbox.Bot)
	providers, _ := scope["providers"].([]obj)
	v.models = inbox.EnabledModels(providers)
	if client == nil && child(scope, "demo") == nil {
		scope["demo"] = obj{}
	}
	if bot := str(scope, "bot"); bot != "" {
		v.kind, v.id, _ = strings.Cut(bot, ":")
		for _, b := range v.bots {
			if b.ID != bot {
				continue
			}
			v.original = b.Profile
			if client == nil {
				v.original = child(child(scope, "demo"), bot)
				if v.original == nil {
					v.original = obj{"id": v.id, "name": b.Name, "revision": 1}
					for _, id := range b.Members {
						v.members = append(v.members, strings.TrimPrefix(id, "role:"))
					}
				}
			}
			break
		}
		v.revision = revision(v.original)
		v.unavailable = v.id == "" || v.revision < 1 || str(v.original, "id") != v.id
		v.name, v.description, v.instructions = str(v.original, "name"), str(v.original, "description"), str(v.original, "instructions")
		v.icon = str(child(v.original, "appearance"), "icon")
		v.model = child(v.original, "model")
		if v.kind == "team" {
			v.lead = str(v.original, "lead")
			switch ids := v.original["members"].(type) {
			case []string:
				v.members = slices.Clone(ids)
			case []any:
				for _, raw := range ids {
					if id, ok := raw.(string); ok {
						v.members = append(v.members, id)
					}
				}
			}
			if v.lead == "" && (len(v.members) == 1 || client == nil && len(v.members) > 0) {
				v.lead = v.members[0]
			}
			maps.Copy(v.overrides, child(v.original, "member_models"))
		}
	} else if v.kind == "role" {
		v.id = protocol.NewRoleID().String()
		v.icon = icons[0]
	} else if v.kind == "team" {
		v.id = protocol.NewTeamID().String()
	}
	v.unavailable = v.unavailable || v.kind != "role" && v.kind != "team"
	return v
}

func (v *View) Close() { v.cancel(); v.request = "" }

func (v *View) Back() bool {
	if v.working {
		return true
	}
	if v.picking != "" {
		v.picking = ""
		v.publish()
		return true
	}
	if v.confirm && v.request == "" {
		v.confirm = false
		v.notice = ""
		v.publish()
		return true
	}
	return false
}

func (v *View) toggle(id string) {
	v.notice = ""
	if i := slices.Index(v.members, id); i >= 0 {
		v.members = slices.Delete(v.members, i, i+1)
		delete(v.overrides, id)
		if v.lead == id {
			v.lead = ""
			if len(v.members) > 0 {
				v.lead = v.members[0]
			}
		}
	} else {
		v.members = append(v.members, id)
	}
	if len(v.members) == 1 {
		v.lead = v.members[0]
	}
}

var invalidSlug = regexp.MustCompile("[^a-z0-9]+")

func (v *View) key() string {
	if s := str(v.original, "key"); s != "" {
		return s
	}
	prefix := "bot"
	if v.kind == "team" {
		prefix = "group"
	}
	slug := strings.Trim(invalidSlug.ReplaceAllString(strings.ToLower(v.name), "-"), "-")
	suffix := v.id[:min(8, len(v.id))]
	if slug == "" {
		return prefix + "-" + suffix
	}
	if slug[0] < 'a' || slug[0] > 'z' || v.kind == "team" && slug == "default" {
		slug = prefix + "-" + slug
	}
	for _, b := range v.bots {
		if b.Group == (v.kind == "team") && b.Profile["key"] == slug {
			return slug + "-" + suffix
		}
	}
	return slug
}

func (v *View) command() obj {
	if v.unavailable || v.id == "" {
		return nil
	}
	data := obj{"expected_revision": v.revision}
	if v.confirm {
		if v.revision <= 0 {
			return nil
		}
		data[v.kind] = v.id
		return obj{"kind": "remove_" + v.kind, "data": data}
	}
	name := strings.TrimSpace(v.name)
	if name == "" {
		v.notice = i18n.T("contact_name_required")
		return nil
	}
	// Keep settings that the phone doesn't edit, including tools, catalog
	// metadata, skills, read-only status and custom coordinator configuration.
	profile := maps.Clone(v.original)
	if profile == nil {
		profile = obj{}
	}
	profile["id"], profile["revision"], profile["key"], profile["name"] = v.id, v.revision, v.key(), name
	profile["description"], profile["instructions"] = strings.TrimSpace(v.description), strings.TrimSpace(v.instructions)
	if v.kind == "team" {
		if len(v.members) == 0 {
			v.notice = i18n.T("contact_assistant_required")
			return nil
		}
		if !slices.Contains(v.members, v.lead) {
			v.notice = i18n.T("contact_coordinator_required")
			return nil
		}
		overrides := obj{}
		for _, id := range v.members {
			if !slices.ContainsFunc(v.bots, func(b inbox.Bot) bool { return !b.Group && b.ID == "role:"+id }) {
				v.notice = i18n.T("contact_remove_unavailable_members")
				return nil
			}
			if m := child(v.overrides, id); m != nil {
				overrides[id] = m
			}
		}
		profile["members"], profile["lead"], profile["member_models"] = slices.Clone(v.members), v.lead, overrides
		if v.revision == 0 {
			profile["appearance"] = obj{"icon": "profile", "color": "blue"}
		}
	} else {
		if _, ok := profile["read_only"]; !ok {
			profile["read_only"] = false
		}
		if profile["skills"] == nil {
			profile["skills"] = []string{}
		}
		profile["model"] = v.model
		if v.icon != "" {
			appearance := maps.Clone(child(profile, "appearance"))
			if appearance == nil {
				appearance = obj{"color": "blue"}
			}
			appearance["icon"] = v.icon
			profile["appearance"] = appearance
		}
	}
	data[v.kind] = profile
	return obj{"kind": "put_" + v.kind, "data": data}
}

type resolver interface {
	Resolve(context.Context, string) (obj, error)
}

func (v *View) save() {
	if v.working || v.ctx.Err() != nil {
		return
	}
	cmd := v.command()
	if cmd == nil {
		v.publish()
		return
	}
	if v.client == nil {
		state := child(v.scope, "demo")
		key := v.kind + ":" + v.id
		if v.confirm {
			delete(state, key)
		} else {
			profile := child(child(cmd, "data"), v.kind)
			profile["revision"] = v.revision + 1
			state[key] = profile
		}
		v.done()
		return
	}
	prepared := v.request
	v.working = true
	v.notice = ""
	v.publish()
	go func() {
		ctx, cancel := context.WithTimeout(v.ctx, 30*time.Second)
		defer cancel()
		var result obj
		var err error
		if prepared == "" {
			result, err = v.client.Command(ctx, cmd)
		} else {
			result, err = v.client.(resolver).Resolve(ctx, prepared)
		}
		v.post(func() {
			if v.ctx.Err() != nil {
				return
			}
			v.working = false
			if err != nil {
				v.fail(err)
				v.publish()
				return
			}
			v.request = ""
			if !v.valid(result) {
				v.notice = i18n.T("contact_check_directory")
				v.unavailable = true
				v.publish()
				return
			}
			v.done()
		})
	}()
}

func (v *View) valid(result obj) bool {
	if v.confirm {
		if result["kind"] != v.kind+"s" {
			return false
		}
		switch result["data"].(type) {
		case []any, []obj:
		default:
			return false
		}
		return !slices.ContainsFunc(wire.Objects(result, "data"), func(o obj) bool { return o["id"] == v.id })
	}
	profile := child(result, "data")
	return result["kind"] == v.kind && profile["id"] == v.id && revision(profile) > v.revision
}

func (v *View) fail(err error) {
	var fail *wire.CommandError
	v.notice = i18n.T("contact_save_failed")
	if !errors.As(err, &fail) {
		if v.request != "" {
			v.notice = i18n.T("common_check_result_failed")
		}
		return
	}
	v.request = ""
	switch fail.Fault.Code {
	case "unavailable":
		if fail.Released {
			v.notice = i18n.T("contact_no_changes_applied")
		}
	case "permission_denied":
		v.notice = i18n.T("request_host_permission")
	case "not_found", "conflict", "revision_conflict":
		v.notice = i18n.T("contact_reopen_changed")
		v.unavailable = true
	case "invalid_request":
		v.notice = i18n.T("contact_check_settings")
	case "outcome_unknown":
		if _, ok := v.client.(resolver); ok && !fail.Released && fail.Request != "" {
			v.notice = i18n.T("contact_result_not_yet_confirmed")
			v.request = fail.Request
		} else {
			v.notice = i18n.T("contact_check_on_computer")
			v.unavailable = true
		}
	}
}

func (v *View) done() {
	name := strings.TrimSpace(v.name)
	if v.confirm {
		name = ""
	}
	members := make([]string, 0, len(v.members))
	for _, id := range v.members {
		members = append(members, "role:"+id)
	}
	v.scope["members"] = members
	if saved, ok := v.scope["saved"].(func(string, string)); ok {
		saved(v.kind+":"+v.id, name)
	}
	v.exit()
}

// NavigationDepth keeps model selection separate from editing the profile.
func (v *View) NavigationDepth() int {
	if v.choosingModel() {
		return 1
	}
	return 0
}
