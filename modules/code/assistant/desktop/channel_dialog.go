package desktop

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type channelDialogState struct {
	form                 sourcesDialogState
	members              []service.ExternalMember
	deleting             *service.ProjectSource
	projectKey           string
	previous             service.ProjectSource
	hadTaskNotifications bool
	host                 protocol.NodeID
	lifetime             uint64
}
type channelDialogKey struct{}

func channelUIOf(c *ui.Context) *channelDialogState {
	return ui.Local(c.Root(), channelDialogKey{}, func() channelDialogState { return channelDialogState{} })
}

func (d *channelDialogState) edit(s screen, recipient string, src service.ProjectSource) {
	d.form.close()
	d.host, d.lifetime = s.Host, s.PageLifetime
	d.members = slices.Clone(src.ExternalMembers)
	d.previous = service.ProjectSource{Kind: src.Kind, Driver: src.Driver, ConfiguredSecrets: slices.Clone(src.ConfiguredSecrets), Config: map[string]string{"app_id": src.Config["app_id"], "bot_id": src.Config["bot_id"]}}
	d.hadTaskNotifications = src.TwoWay.CommentOnDelivered || src.TwoWay.CommentOnDone
	d.projectKey = ""
	if src.Project != (protocol.ProjectID{}) {
		d.projectKey = src.Project.String()
	}
	if src.ID == "" {
		d.form.startAdd(s)
		d.form.kind = service.SourceKindPlugin
	} else {
		d.form.startEdit(src)
		d.form.packageID = src.ChannelKey()
	}
	d.form.targetRecipient = recipient
	d.form.open = true
}

func pluginLabel(c *ui.Context, s screen, pkg string) string {
	for _, pl := range s.SourcePlugins {
		if pl.Package == pkg && pl.Declaration != nil {
			if label := localizedPluginText(c, pl.Declaration.Label); label != "" {
				return label
			}
		}
	}
	return pkg
}

func renderPluginFields(c *ui.Context, s screen, f *sourcesDialogState, channel *channelDialogState, locked bool, submit func()) {
	var opts []kit.SelectOption
	selectLabel := i18n.T(c, "assistant_source_plugin")
	if channel != nil {
		selectLabel = i18n.T(c, "assistant_channel_driver")
		for _, id := range s.BuiltinDrivers {
			if _, ok := service.BuiltinChannelDriver(id); ok {
				opts = append(opts, kit.SelectOption{Value: "builtin:" + id, Label: i18n.T(c, "assistant_channel_driver_"+id)})
			}
		}
	}
	for i := range s.SourcePlugins {
		pl := &s.SourcePlugins[i]
		if pl.Declaration != nil && (channel == nil && pl.Declaration.Scope == "contact" || channel != nil && pl.Declaration.Scope == "project") {
			continue
		}
		opts = append(opts, kit.SelectOption{Value: pl.Package, Label: pluginLabel(c, s, pl.Package)})
	}
	for _, pkg := range s.SourcePackages {
		if !slices.ContainsFunc(s.SourcePlugins, func(p workSourcePluginView) bool { return p.Package == pkg }) {
			opts = append(opts, kit.SelectOption{Value: pkg, Label: pkg})
		}
	}
	if channel != nil && f.expectedRevision == 0 && f.packageID == "" && len(opts) > 0 {
		f.packageID = opts[0].Value
	}
	immutable := channel == nil && f.expectedRevision != 0
	taskStackField(c, "plugin", selectLabel, func() {
		el, changed := kit.SelectField(c.Key("plugin-field"), "source-plugin", &f.packageID, kit.SelectProps{Options: opts, Label: selectLabel, Disabled: locked || immutable})
		el.FillWidth()
		if changed {
			f.pluginConfig = map[string]string{}
			f.allowOwnerCommands = false
			f.ownerExternalID = ""
			f.target = ""
			if channel != nil {
				channel.members = nil
			}
		}
	})
	driverID, builtin := strings.CutPrefix(f.packageID, "builtin:")
	if channel != nil {
		if builtin {
			if _, ok := service.BuiltinChannelDriver(driverID); ok {
				kit.Alert(c, "guide", kit.Info, i18n.T(c, "assistant_channel_guide_"+driverID), nil)
			}
		} else if f.packageID != "" {
			kit.Alert(c, "guide", kit.Info, i18n.T(c, "assistant_channel_guide_plugin"), nil)
		}
		nameLabel := i18n.T(c, "assistant_channel_name")
		taskStackField(c, "name", nameLabel, func() {
			ui.TextInput(c.Key("name-in"), &f.channelName).Label(nameLabel).Placeholder(i18n.T(c, "assistant_channel_name_placeholder")).FillWidth().Disabled(locked).OnSubmit(submit)
		})
	} else {
		label := i18n.T(c, "assistant_source_target")
		taskStackField(c, "target", label, func() {
			ui.TextInput(c.Key("target-in"), &f.target).Label(label).FillWidth().Disabled(locked || immutable).OnSubmit(submit)
		})
	}
	var current *workSourcePluginView
	for i := range s.SourcePlugins {
		if s.SourcePlugins[i].Package == f.packageID {
			current = &s.SourcePlugins[i]
			break
		}
	}
	var fields []pluginWorkSourceFieldView
	if channel != nil && builtin {
		driver, _ := service.BuiltinChannelDriver(driverID)
		for _, key := range driver.Fields {
			field := pluginWorkSourceFieldView{Key: key, Label: pluginLocalizedText{Default: i18n.T(c, "assistant_channel_field_"+key)}, Required: true, Secret: service.ChannelSecretField(key)}
			if field.Secret && channel.retainsSecret(driverID, key) {
				field.Required = false
				field.Placeholder = &pluginLocalizedText{Default: i18n.T(c, "assistant_channel_keep_secret")}
			}
			fields = append(fields, field)
		}
	} else if current != nil && current.Declaration != nil {
		fields = current.Declaration.Fields
	}
	for _, fld := range fields {
		key := fld.Key
		label := localizedPluginText(c, fld.Label)
		if label == "" {
			label = key
		}
		if fld.Required {
			label += " *"
		}
		hint := ""
		if fld.Placeholder != nil {
			hint = localizedPluginText(c, *fld.Placeholder)
		}
		value := f.pluginConfig[key]
		taskStackField(c, "cfg-"+key, label, func() {
			ui.TextInput(c.Key("input"), &value).Label(label).Placeholder(hint).FillWidth().Disabled(locked).OnSubmit(submit)
		})
		f.pluginConfig[key] = value
	}
}

func (d *channelDialogState) retainsSecret(driver, key string) bool {
	return d.previous.Kind == service.SourceKindChannel && d.previous.Driver == driver && slices.Contains(d.previous.ConfiguredSecrets, key) &&
		d.previous.Config["app_id"] == strings.TrimSpace(d.form.pluginConfig["app_id"]) && d.previous.Config["bot_id"] == strings.TrimSpace(d.form.pluginConfig["bot_id"])
}

func missingPluginField(c *ui.Context, s screen, f *sourcesDialogState) string {
	for _, p := range s.SourcePlugins {
		if p.Package != f.packageID || p.Declaration == nil {
			continue
		}
		for _, field := range p.Declaration.Fields {
			if field.Required && strings.TrimSpace(f.pluginConfig[field.Key]) == "" {
				label := localizedPluginText(c, field.Label)
				if label == "" {
					label = field.Key
				}
				return i18n.T(c, "assistant_source_required_field", "field", label)
			}
		}
	}
	return ""
}

func renderChannelDialog(c *ui.Context, s screen, a screenActions) {
	d := channelUIOf(c)
	f := &d.form
	if src := d.deleting; src != nil && (d.host != s.Host || d.lifetime != s.PageLifetime || s.View != viewRecipient || src.TargetRecipient != s.Identity.Key) {
		d.deleting = nil
	}
	if !f.open {
		return
	}
	if d.host != s.Host || d.lifetime != s.PageLifetime || s.View != viewRecipient || f.targetRecipient != s.Identity.Key {
		f.close()
		return
	}
	tasks := taskUIOf(c)
	locked := !s.CanWrite || f.busy
	submit := func() {
		if locked || a.SaveProjectSource == nil || f.packageID == "" {
			return
		}
		driverID, builtin := strings.CutPrefix(f.packageID, "builtin:")
		if builtin {
			driver, ok := service.BuiltinChannelDriver(driverID)
			if !ok {
				return
			}
			for _, key := range driver.Fields {
				if strings.TrimSpace(f.pluginConfig[key]) == "" && !d.retainsSecret(driverID, key) {
					f.problem = i18n.T(c, "assistant_source_required_field", "field", i18n.T(c, "assistant_channel_field_"+key))
					return
				}
			}
		}
		if f.problem = missingPluginField(c, s, f); f.problem != "" {
			return
		}
		project, _ := protocol.ParseProjectID(d.projectKey)
		cfg := make(map[string]string, len(f.pluginConfig))
		for k, v := range f.pluginConfig {
			if tv := strings.TrimSpace(v); tv != "" {
				cfg[k] = tv
			}
		}
		members := make([]service.ExternalMember, 0, len(d.members))
		for _, m := range d.members {
			m.ExternalID = strings.TrimSpace(m.ExternalID)
			m.Name = strings.TrimSpace(m.Name)
			m.AvatarURL = strings.TrimSpace(m.AvatarURL)
			if m.ExternalID == "" && m.Name == "" {
				continue
			}
			members = append(members, m)
		}
		src := service.ProjectSource{ID: f.sourceID, Name: strings.TrimSpace(f.channelName), Enabled: f.enabled, Target: strings.TrimSpace(f.target),
			Config: cfg, Project: project, TargetRecipient: f.targetRecipient, OwnerExternalID: strings.TrimSpace(f.ownerExternalID), AllowOwnerCommands: f.allowOwnerCommands,
			ExternalMembers: members, TwoWay: service.SourceTwoWay{CommentOnDone: f.commentOnDone, CommentOnDelivered: f.commentOnDelivered}}
		if builtin {
			src.Kind, src.Driver = service.SourceKindChannel, driverID
		} else {
			src.Kind, src.PackageID = service.SourceKindPlugin, f.packageID
		}
		f.busy, f.problem = true, ""
		f.attempt++
		attempt := f.attempt
		a.SaveProjectSource(src, f.expectedRevision, func(err error) {
			if f.attempt != attempt {
				return
			}
			f.busy = false
			if err != nil {
				f.problem = err.Error()
				return
			}
			if a.RefreshSourceAccounts != nil {
				a.RefreshSourceAccounts()
			}
			tasks.finish(c, nil, i18n.T(c, "assistant_source_saved"))
			f.close()
		})
	}
	open := true
	heading := i18n.T(c, "assistant_contact_channels")
	w, h := c.Size()
	kit.Dialog(c.Key("channel-dialog"), &open, func() {
		ui.Column(c.Key("frame")).Width(min(w-64, 540)).MaxHeight(h - 96).MinHeight(0).Gap(12).Children(func() {
			ui.Text(c.Key("title"), heading).FontSize(kit.RowFont)
			ui.Scroll(c.Key("scroll")).FillWidth().Shrink(1).MinHeight(0).Children(func() {
				ui.Column(c.Key("fields")).FillWidth().Gap(metricsOf(c).inset).Children(func() {
					renderPluginFields(c, s, f, d, locked, submit)
					sourceSwitchRow(c, "enabled", i18n.T(c, "assistant_source_enabled"), &f.enabled, locked)
				})
			})
			if f.problem != "" {
				ui.Text(c.Key("error"), f.problem).FontSize(kit.CaptionFont).TextColor(theme.Of(c).Danger)
			}
			ui.Row(c.Key("actions")).FillWidth().Justify(ui.End).Gap(8).Children(func() {
				kit.Secondary(c.Key("cancel"), i18n.T(c, "assistant_group_cancel")).Disabled(f.busy).OnClick(f.close)
				kit.PrimaryBusy(c.Key("save"), i18n.T(c, "assistant_source_save"), locked || f.packageID == "", f.busy).OnClick(submit)
			})
		})
	}).Label(heading)
	if !open && !f.busy {
		f.close()
	}
}
