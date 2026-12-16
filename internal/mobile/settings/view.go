// Package settings presents the connected computer's model channels and usage.
package settings

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/mobile"
)

type obj = wire.Object

var str = wire.String
var items = wire.Objects
var child = mobile.ObjectAt

func integer(v any) int64 {
	if s, ok := v.(string); ok {
		n, err := strconv.ParseInt(s, 10, 64)
		if err == nil {
			return n
		}
		return 0
	}
	n, _ := wire.Integer(v)
	return n
}

type resolver interface {
	Resolve(context.Context, string) (obj, error)
}

// Retain only the prepared request for a status lookup, never a second write.
// A blank request means the host can no longer verify the outcome.
type pendingChange struct {
	request string
	accept  func(obj)
}

type View struct {
	Recovering         func() bool
	ctx                context.Context
	cancel, stop       context.CancelFunc
	client             wire.Client
	post               func(func())
	exit               func()
	page, notice       string
	busy               bool
	pending            *pendingChange
	sheet, sheetNotice string
	DefaultProvider    string
	sample             obj
	providers          []obj
	provider           obj
	edit               connection
	model              modelForm
	catalog            []obj
	chosen             map[string]bool
	filter             string
	usage              usage
}

func New(parent context.Context, client wire.Client, section string, post func(func()), exit func()) *View {
	ctx, cancel := context.WithCancel(parent)
	v := &View{ctx: ctx, cancel: cancel, client: client, post: post, exit: exit, page: section}
	if section == "usage" {
		v.usage.days = 7
		v.usage.mode = "model"
		v.watchUsage()
	} else {
		v.load()
	}
	return v
}

func (v *View) Close() {
	v.cancel()
	v.pending = nil
	v.edit = connection{}
	v.providers, v.catalog, v.provider, v.sample = nil, nil, nil, nil
}

func (v *View) Back() bool {
	if v.sheet != "" {
		v.dismiss()
		return true
	}
	if v.busy && v.page != "models" {
		return true
	}
	if v.pending != nil {
		v.reloadChannels()
		return true
	}
	v.notice = ""
	switch v.page {
	case "channel":
		v.page = "models"
		v.provider = nil
	case "connection":
		v.page = "channel"
		if integer(v.provider["revision"]) == 0 {
			v.page = "models"
			v.provider = nil
		}
		v.edit = connection{}
	case "model", "discover":
		v.page = "channel"
		v.catalog = nil
		v.chosen = nil
		v.model = modelForm{}
	default:
		return false
	}
	return true
}

func (v *View) back() {
	if !v.Back() {
		v.exit()
	}
}

func (v *View) fail(err error) {
	v.notice = i18n.T("settings_request_failed")
	var fault *wire.CommandError
	if errors.As(err, &fault) {
		switch fault.Fault.Code {
		case "conflict", "revision_conflict":
			v.notice = i18n.T("settings_channel_changed")
		case "permission_denied":
			v.notice = i18n.T("request_host_permission")
		case "invalid_request":
			v.notice = i18n.T("settings_check_channel")
		case "outcome_unknown":
			v.notice = i18n.T("settings_result_unknown")
		}
	}
}

func (v *View) reloadChannels() {
	v.pending, v.provider, v.providers = nil, nil, nil
	v.edit, v.model = connection{}, modelForm{}
	v.catalog, v.chosen, v.page = nil, nil, "models"
	v.load()
}

func (v *View) unconfirmed() {
	v.pending = &pendingChange{}
	v.notice = i18n.T("settings_check_computer")
}

func (v *View) changeFailed(err error, accept func(obj)) {
	var f *wire.CommandError
	if !errors.As(err, &f) {
		// An interrupted status check leaves the original request unresolved.
		if v.pending != nil {
			v.notice = i18n.T("common_check_result_failed")
		}
		return
	}
	if f.Fault.Code != "outcome_unknown" {
		v.pending = nil
		if f.Released && f.Fault.Code == "unavailable" {
			v.notice = i18n.T("contact_no_changes_applied")
		}
		return
	}
	if _, ok := v.client.(resolver); !ok || f.Released || f.Request == "" && v.pending == nil {
		v.unconfirmed()
		return
	}
	if v.pending == nil {
		v.pending = &pendingChange{request: f.Request, accept: accept}
	}
	v.notice = i18n.T("contact_result_not_yet_confirmed")
}

func (v *View) checkChange() {
	change := v.pending
	client, ok := v.client.(resolver)
	if change == nil || change.request == "" || !ok {
		return
	}
	v.request(true, func(ctx context.Context) (obj, error) { return client.Resolve(ctx, change.request) }, change.accept)
}

// Serialize edits and only replace a saved draft with the host's own revision.
func (v *View) run(kind string, data obj, accept func(obj)) {
	if v.pending != nil {
		return
	}
	cmd := obj{"kind": kind}
	if data != nil {
		cmd["data"] = data
	}
	write := kind == "save_provider" || kind == "remove_provider"
	v.request(write, func(ctx context.Context) (obj, error) { return v.client.Command(ctx, cmd) }, accept)
}

func (v *View) request(write bool, work func(context.Context) (obj, error), accept func(obj)) {
	if v.busy || v.ctx.Err() != nil {
		return
	}
	v.busy, v.notice = true, ""
	go func() {
		ctx, cancel := context.WithTimeout(v.ctx, 45*time.Second)
		defer cancel()
		output, err := work(ctx)
		if v.ctx.Err() != nil {
			return
		}
		v.post(func() {
			if v.ctx.Err() != nil {
				return
			}
			v.busy = false
			if err != nil {
				v.fail(err)
				if write {
					v.changeFailed(err, accept)
				}
				return
			}
			v.pending = nil
			accept(output)
		})
	}()
}

func (v *View) title() string {
	switch v.page {
	case "connection":
		if integer(v.provider["revision"]) == 0 {
			return i18n.T("channel_add")
		}
		return i18n.T("channel_settings")
	case "model":
		if str(v.model.base, "id") == "" {
			return i18n.T("channel_add_model")
		}
		return i18n.T("settings_model_settings")
	case "discover":
		return i18n.T("channel_discover_models")
	case "usage":
		return i18n.T("profile_usage")
	default:
		return i18n.T("settings_model_channels")
	}
}

func (v *View) Draw(c *ui.Context) {
	t := c.Theme()
	var inputs form.Fields
	ui.Row(c).FillWidth().Height(56).Shrink(0).AlignItems(ui.Center).PaddingX(16).Gap(8).Children(func() {
		circle(c, i18n.T("common_back"), backIcon, false, v.back)
		viewport.PageTitle(c, v.title(), v.Recovering)
		switch v.page {
		case "models", "usage":
			circle(c, i18n.T("common_refresh"), refreshIcon, v.busy, func() {
				if v.page == "usage" {
					v.watchUsage()
				} else {
					v.load()
				}
			})
		case "model":
			if v.pending != nil {
				ui.Box(c).Width(44)
				break
			}
			ui.Box(c).Width(44).Center().Disabled(v.busy).Children(func() {
				button(c, i18n.T("common_save"), t.Accent, inputs.Guard(c, v.saveModel))
			})
		default:
			ui.Box(c).Width(44)
		}
	})
	if v.notice != "" {
		ui.Text(c, v.notice).FontSize(14).TextColor(t.Warning).Padding(8, 20)
	}
	if v.busy {
		ui.Text(c, i18n.T("resource_working")).TextColor(t.TextMuted).FontSize(14).Padding(10, 20)
	}
	if v.pending != nil {
		ui.Column(c).FillWidth().Padding(8, 16).Children(func() {
			if v.pending.request != "" {
				primary(c, i18n.T("common_check_result"), v.busy, v.checkChange)
			} else {
				primary(c, i18n.T("settings_refresh_channels"), v.busy, v.reloadChannels)
			}
		})
		return
	}
	ui.Column(c.Key(v.page)).FillWidth().Grow(1).Basis(0).MinHeight(0).Disabled(v.busy).Padding(6, 16, 8, 16).Gap(12).Children(func() {
		switch v.page {
		case "models":
			v.list(c)
		case "channel":
			v.channel(c)
		case "discover":
			v.discovery(c)
		case "usage":
			v.showUsage(c)
		case "connection", "model":
			viewport.Scroll(c).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(func() {
				ui.Column(c).FillWidth().Gap(14).Padding(4, 0, 12, 0).Children(func() {
					if v.page == "connection" {
						v.connectionForm(c, &inputs)
					} else {
						v.modelFields(c, &inputs)
					}
				})
			})
			if v.page == "connection" {
				primary(c, i18n.T("common_save"), v.busy, inputs.Guard(c, v.saveConnection))
			}
		}
	})
	if v.sheet != "" {
		v.drawSheet(c)
	}
}

func (v *View) dismiss() { v.sheet, v.sheetNotice = "", "" }

func (v *View) drawSheet(c *ui.Context) {
	t := c.Theme()
	title, height := i18n.T("channel_protocol"), float32(.69)
	switch v.sheet {
	case "remove":
		_, h := c.Size()
		_, _, bottom, _ := c.SafeArea()
		// Reserve room for the prompt and both actions even on short phones.
		title, height = i18n.T("channel_remove"), max(float32(.28), (222+min(bottom, 64))/max(h, 1))
		if v.page == "model" {
			title = i18n.T("model_remove")
		}
	case "effort":
		title, height = i18n.T("model_default_reasoning"), .58
	}
	viewport.Drawer(c.Key(v.sheet), title, height, v.dismiss, func() {
		viewport.DrawerHeader(c, title, "", v.dismiss)
		if v.sheetNotice != "" {
			ui.Text(c, v.sheetNotice).FontSize(14).TextColor(t.Warning)
		}
		switch v.sheet {
		case "effort":
			v.effortFields(c)
		case "remove":
			v.confirmRemove(c)
		case "protocol":
			v.protocols(c)
		}
	})
}

// NavigationDepth follows the same parent pages as Back.
func (v *View) NavigationDepth() int {
	switch v.page {
	case "channel":
		return 1
	case "connection":
		if integer(v.provider["revision"]) == 0 {
			return 1
		}
		return 2
	case "model", "discover":
		return 2
	}
	return 0
}
