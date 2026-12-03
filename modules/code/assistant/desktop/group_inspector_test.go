package desktop

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestChannelEditorPreservesMembersOnFailedSaveAndDiscardsRetiredDraft(t *testing.T) {
	cat := i18n.New(Locales)
	s := screen{CanWrite: true, Host: protocol.NodeID{1}, PageLifetime: 2, View: viewRecipient, Identity: recipientRow{Group: "team", Key: "team:engineering"},
		SourcePlugins: []workSourcePluginView{{Package: "test.chat", AllowOwnerCommand: true}}}
	src := service.ProjectSource{ID: "channel", Name: "Team Bot", Target: "room", Enabled: true, Revision: 4, Kind: service.SourceKindPlugin, PackageID: "test.chat", TargetRecipient: s.Identity.Key,
		Config: map[string]string{"tenant": "demo"}, ExternalMembers: []service.ExternalMember{{ExternalID: "alice", Name: "Alice", Role: service.ExternalMemberObserver}}}
	var form *channelDialogState
	var saved service.ProjectSource
	var callback func(error)
	a := screenActions{SaveProjectSource: func(draft service.ProjectSource, rev uint64, done func(error)) {
		if rev != src.Revision {
			t.Errorf("channel revision = %d", rev)
		}
		saved, callback = draft, done
	}}
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		if form == nil {
			form = channelUIOf(c)
			form.edit(s, s.Identity.Key, src)
		}
		renderChannelDialog(c, s, a)
	}, 720, 960)
	tester.SetLocale("en")
	tester.Frame()
	tester.Advance(200 * time.Millisecond)
	btn, ok := tester.AccessByRole(ui.RoleButton, cat.In("en", "assistant_source_save"))
	if !ok || btn.Disabled {
		t.Fatal("editable channel has no save action")
	}
	tester.ClickAt(btn.Bounds.X+btn.Bounds.W/2, btn.Bounds.Y+btn.Bounds.H/2)
	tester.Frame()
	if callback == nil || saved.TargetRecipient != s.Identity.Key || saved.Project != (protocol.ProjectID{}) || saved.Config["tenant"] != "demo" || len(saved.ExternalMembers) != 1 || saved.ExternalMembers[0] != src.ExternalMembers[0] {
		t.Fatalf("channel save lost its projectless binding or permissions: %+v", saved)
	}
	callback(errors.New("revision conflict"))
	tester.Frame()
	if !form.form.open || form.form.busy || !tester.HasText("revision conflict") {
		t.Fatal("failed save lost its draft or error")
	}
	form.members[0].Role = service.ExternalMemberMember
	form.form.pluginConfig["tenant"] = "edited"
	if src.Config["tenant"] != "demo" || saved.Config["tenant"] != "demo" || saved.ExternalMembers[0].Role != service.ExternalMemberObserver || src.ExternalMembers[0].Role != service.ExternalMemberObserver {
		t.Fatal("editing a channel changed the stored source or its submitted draft")
	}
	s.Identity = recipientRow{Key: "role:one", Group: "role"}
	tester.Frame()
	if form.form.open {
		t.Fatal("channel editor outlived its group")
	}
}

func TestGroupChannelStatusUsesSharedPluginConnection(t *testing.T) {
	cat := i18n.New(Locales)
	group := recipientRow{Group: "team", Key: "team:release"}
	s := screen{Identity: group, SourcePlugins: []workSourcePluginView{{Package: "test.chat", HasWebSocket: true}},
		SourceWSStatuses: []pluginWSStatusView{{Package: "test.chat", ConnectionKey: "app-123", Connected: true}},
	}
	for _, target := range []string{"room-a", "room-b"} {
		s.Sources = append(s.Sources, service.ProjectSource{ID: "source-" + target, Target: target, PackageID: "test.chat", Kind: service.SourceKindPlugin,
			Enabled: true, TargetRecipient: group.Key, Config: map[string]string{"app_id": "app-123"}})
	}
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderGroupMembers(c, s, group, nil, screenActions{}, nil)
	}, 420, 540)
	tester.SetLocale("en")
	tester.Frame()
	connected := 0
	for _, entry := range tester.AccessAll() {
		if entry.Role == ui.RoleImage && entry.Name == cat.In("en", "assistant_source_ws_connected") {
			connected++
		}
	}
	if connected != len(s.Sources) {
		t.Fatalf("%d of %d channel rows reflect their shared connection", connected, len(s.Sources))
	}
}

func TestChannelDialogMinimalFormSaveAndRetry(t *testing.T) {
	cat := i18n.New(Locales)
	store := service.NewStore(t.TempDir())
	group := recipientRow{Group: "team", Key: "team:" + protocol.TeamID{4}.String()}
	s := screen{
		Host: protocol.NodeID{1}, CanWrite: true, View: viewRecipient, Identity: group,
		BuiltinDrivers: []string{"wecom", "feishu"},
	}

	var form *channelDialogState
	var pending func(error)
	var submitted service.ProjectSource
	a := screenActions{SaveProjectSource: func(draft service.ProjectSource, revision uint64, done func(error)) {
		if revision != 0 {
			t.Fatalf("save revision = %d, want 0", revision)
		}
		submitted, pending = draft, done
	}}
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		if form == nil {
			form = channelUIOf(c)
			form.edit(s, group.Key, service.ProjectSource{})
		}
		renderChannelDialog(c, s, a)
	}, 720, 1150)
	tester.SetScale(0.25)
	tester.SetLocale("en")
	settle := func() { tester.Frame(); tester.Advance(200 * time.Millisecond); tester.Frame() }
	click := func(role ui.Role, label string) {
		t.Helper()
		entry, ok := tester.AccessByRole(role, label)
		if !ok || entry.Disabled || entry.Offscreen {
			t.Fatalf("missing enabled %s in %q", label, tester.Texts())
		}
		tester.ClickAt(entry.Bounds.X+entry.Bounds.W/2, entry.Bounds.Y+entry.Bounds.H/2)
		settle()
	}
	label := func(key string) string { return cat.In("en", key) }
	settle()
	if !tester.HasText(label("assistant_channel_guide_wecom")) {
		t.Fatalf("missing WeCom registration guide alert in %q", tester.Texts())
	}
	for _, hidden := range []string{
		label("assistant_source_target"),
		label("assistant_source_allow_owner_commands"),
		label("assistant_channel_project"),
		label("assistant_channel_members"),
	} {
		if tester.HasText(hidden) {
			t.Fatalf("channel dialog should not show extra field %q", hidden)
		}
	}
	form.form.pluginConfig = map[string]string{"bot_id": "bot-1", "secret": "sec-1"}
	settle()
	click(ui.RoleButton, label("assistant_source_save"))
	if pending != nil || form.form.problem == "" {
		t.Fatal("channel dialog should require a non-empty name")
	}
	form.form.channelName = "Ops WeCom"
	settle()
	click(ui.RoleButton, label("assistant_source_save"))
	if pending == nil || submitted.Kind != service.SourceKindChannel || submitted.Driver != "wecom" || submitted.Name != "Ops WeCom" || submitted.Target != "" || submitted.Config["bot_id"] != "bot-1" || submitted.Config["secret"] != "sec-1" {
		t.Fatalf("submitted channel = %+v", submitted)
	}
	pending(errors.New("save failed"))
	settle()
	if !tester.HasText("save failed") {
		t.Fatal("channel editor did not surface the save failure")
	}
	pending = nil
	click(ui.RoleButton, label("assistant_source_save"))
	if pending == nil {
		t.Fatal("retry did not submit")
	}
	saved, err := store.SaveProjectSource(submitted, 0)
	if err != nil {
		t.Fatal(err)
	}
	pending(nil)
	settle()
	if form.form.open {
		t.Fatal("successful save did not close the editor")
	}
	got, exists, err := store.ReadSourceByID(saved.ID)
	if err != nil || !exists || got.TargetRecipient != group.Key || got.Target != "" || got.Config["secret"] != "sec-1" {
		t.Fatalf("saved channel = %+v, found=%t, error=%v", got, exists, err)
	}
}

func TestBuiltinGroupDriverCatalogAndSavedCredential(t *testing.T) {
	cat := i18n.New(Locales)
	group := recipientRow{Group: "team", Key: "team:" + protocol.TeamID{1}.String()}
	s := screen{CanWrite: true, View: viewRecipient, Identity: group}
	var dialog *channelDialogState
	var saved *service.ProjectSource
	a := screenActions{SaveProjectSource: func(src service.ProjectSource, _ uint64, done func(error)) { saved = &src; done(nil) }}
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		if dialog == nil {
			dialog = channelUIOf(c)
			dialog.edit(s, group.Key, service.ProjectSource{})
		}
		renderChannelDialog(c, s, a)
	}, 720, 1150)
	tester.SetScale(0.25)
	tester.SetLocale("en")
	settle := func() { tester.Frame(); tester.Advance(200 * time.Millisecond); tester.Frame() }
	click := func(role ui.Role, name string) {
		t.Helper()
		item, ok := tester.AccessByRole(role, name)
		if !ok || item.Disabled || item.Offscreen {
			t.Fatalf("cannot click %s: %v", name, tester.Texts())
		}
		tester.ClickAt(item.Bounds.X+item.Bounds.W/2, item.Bounds.Y+item.Bounds.H/2)
		settle()
	}
	settle()
	for _, drv := range service.ChannelDrivers {
		s.BuiltinDrivers = append(s.BuiltinDrivers, drv.ID)
	}
	s.SourcePlugins = []workSourcePluginView{{Package: "community.im"}, {Package: "tickets", Declaration: &pluginWorkSourceDeclView{Scope: "project"}}}
	s.SourcePackages = []string{"community.im", "tickets"}
	settle()
	if dialog.form.packageID != "builtin:feishu" {
		t.Fatal("catalog arriving after the editor opened did not select Feishu")
	}
	click(ui.RoleMenuButton, "Channel")
	for _, drv := range service.ChannelDrivers {
		if !tester.HasText(drv.Label) {
			t.Fatalf("missing channel driver %s", drv.Label)
		}
	}
	if _, ok := tester.AccessByRole(ui.RoleMenuItem, "tickets"); ok {
		t.Fatal("project-scoped plugin offered as group channel")
	}
	click(ui.RoleMenuItem, "community.im")
	if dialog.form.packageID != "community.im" {
		t.Fatal("third-party channel selection was lost")
	}
	if !tester.HasText(cat.In("en", "assistant_channel_guide_plugin")) {
		t.Fatal("plugin channel guide alert was not shown")
	}
	click(ui.RoleMenuButton, "Channel")
	click(ui.RoleMenuItem, "Feishu")
	if !tester.HasText(cat.In("en", "assistant_channel_guide_feishu")) {
		t.Fatal("Feishu channel guide alert was not shown")
	}
	dialog.form.channelName = "Feishu Ops"
	dialog.form.pluginConfig = map[string]string{"app_id": "app", "app_secret": "test-secret"}
	settle()
	click(ui.RoleButton, "Save")
	if saved == nil || saved.Driver != "feishu" || saved.Name != "Feishu Ops" || saved.PackageID != "" || saved.Kind != service.SourceKindChannel || saved.TargetRecipient != group.Key || saved.Config["app_secret"] != "test-secret" {
		t.Fatal("built-in channel was not submitted to the selected group")
	}

	src := saved.PublicChannel()
	src.ID, src.Revision = "existing", 1
	dialog.edit(s, group.Key, src)
	settle()
	if !dialog.retainsSecret("feishu", "app_secret") || dialog.form.pluginConfig["app_secret"] != "" {
		t.Fatal("existing secret was lost or echoed to the editor")
	}
	dialog.form.pluginConfig["app_id"] = "another"
	saved = nil
	settle()
	click(ui.RoleButton, "Save")
	if saved != nil || dialog.form.problem == "" {
		t.Fatal("changing the bot identity reused a previous secret")
	}
	dialog.form.pluginConfig["app_id"] = "app"
	settle()
	click(ui.RoleButton, "Save")
	if saved == nil || saved.Driver != "feishu" || saved.Config["app_secret"] != "" {
		t.Fatal("editing an existing channel should retain secrets on the Node")
	}
}

func TestRenderBodyUsesToastInsteadOfTopErrorBanner(t *testing.T) {
	cat := i18n.New(Locales)
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderBody(c, screen{Error: "boom error", ErrorSeq: 1}, func(c *ui.Context) {
			ui.Text(c, "body-content")
		})
	}, 480, 320)
	tester.SetLocale("en")
	tester.Frame()
	if !tester.HasText("body-content") || !tester.HasText("boom error") {
		t.Fatalf("expected body and toast error, got %q", tester.Texts())
	}
	// Unlike a sticky top banner, the toast auto-dismisses even while s.Error remains set.
	tester.Advance(10 * time.Second)
	tester.Frame()
	if tester.HasText("boom error") {
		t.Fatalf("error remained stuck after toast duration: %q", tester.Texts())
	}
}

func TestWeixinChannelDialogQRLoginAndSave(t *testing.T) {
	cat := i18n.New(Locales)
	group := recipientRow{Group: "team", Key: "team:" + protocol.TeamID{7}.String()}
	s := screen{
		Host: protocol.NodeID{1}, CanWrite: true, View: viewRecipient, Identity: group,
		BuiltinDrivers: []string{"weixin"},
	}
	var form *channelDialogState
	var saved *service.ProjectSource
	var pollDone func(string, map[string]string, error)
	var pollCanceled bool
	var pollCalls int
	a := screenActions{
		StartChannelQR: func(driver string, done func(string, string, error)) context.CancelFunc {
			if driver != "weixin" {
				t.Fatalf("unexpected driver %q", driver)
			}
			done("qrc_1", "https://liteapp.weixin.qq.com/q/test", nil)
			return nil
		},
		PollChannelQR: func(driver, token string, done func(string, map[string]string, error)) context.CancelFunc {
			if driver != "weixin" || token != "qrc_1" {
				t.Fatalf("unexpected poll args %q %q", driver, token)
			}
			pollCalls++
			pollDone = done
			return func() { pollCanceled = true }
		},
		SaveProjectSource: func(src service.ProjectSource, _ uint64, done func(error)) {
			saved = &src
			done(nil)
		},
	}
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		if form == nil {
			form = channelUIOf(c)
			form.edit(s, group.Key, service.ProjectSource{})
		}
		renderChannelDialog(c, s, a)
	}, 720, 1150)
	tester.SetScale(0.25)
	tester.SetLocale("en")
	settle := func() { tester.Frame(); tester.Advance(200 * time.Millisecond); tester.Frame() }
	click := func(role ui.Role, name string) {
		t.Helper()
		entry, ok := tester.AccessByRole(role, name)
		if !ok || entry.Disabled || entry.Offscreen {
			t.Fatalf("missing enabled %s in %q", name, tester.Texts())
		}
		tester.ClickAt(entry.Bounds.X+entry.Bounds.W/2, entry.Bounds.Y+entry.Bounds.H/2)
		settle()
	}
	settle()
	click(ui.RoleButton, cat.In("en", "assistant_channel_qr_fetch"))
	if !tester.HasText(cat.In("en", "assistant_channel_qr_wait")) || pollDone == nil || pollCalls != 1 {
		t.Fatalf("expected QR wait state and single active poll (calls=%d): %q", pollCalls, tester.Texts())
	}
	pollDone("wait", nil, nil)
	tester.Frame()
	tester.Frame()
	if pollCalls != 1 || form.qrNextPoll.IsZero() {
		t.Fatalf("expected PollChannelQR throttled across render frames (calls=%d, nextPoll=%v)", pollCalls, form.qrNextPoll)
	}
	form.qrNextPoll = time.Now().Add(-time.Millisecond)
	tester.Frame()
	if pollCalls != 2 || pollCanceled {
		t.Fatalf("expected second poll after throttle window elapsed (calls=%d, canceled=%v)", pollCalls, pollCanceled)
	}
	click(ui.RoleButton, cat.In("en", "assistant_channel_qr_refresh"))
	if !pollCanceled {
		t.Fatal("expected refresh/resetQR to cancel in-flight PollChannelQR")
	}
	if pollCalls != 3 || pollDone == nil {
		t.Fatalf("expected fresh poll after refresh (calls=%d)", pollCalls)
	}
	pollDone("confirmed", map[string]string{
		"bot_token": "tok_qr_1",
		"bot_id":    "bot_qr@im.bot",
		"base_url":  "https://ilinkai.weixin.qq.com",
	}, nil)
	settle()
	if !tester.HasText(cat.In("en", "assistant_channel_qr_confirmed")) {
		t.Fatalf("expected QR confirmed message: %q", tester.Texts())
	}
	form.form.channelName = "My ClawBot"
	settle()
	click(ui.RoleButton, cat.In("en", "assistant_source_save"))
	if saved == nil || saved.Driver != "weixin" || saved.Name != "My ClawBot" || saved.Config["bot_token"] != "tok_qr_1" || saved.Config["bot_id"] != "bot_qr@im.bot" || saved.Config["base_url"] != "https://ilinkai.weixin.qq.com" {
		t.Fatalf("unexpected saved weixin source: %+v", saved)
	}
}

func TestProjectSettingsHeaderAndStackedSourceModal(t *testing.T) {
	cat := i18n.New(Locales)
	pid := protocol.ProjectID{9}
	s := screen{
		Host:              protocol.NodeID{1},
		CanWrite:          true,
		CharterDialog:     charterDialogRequest{seq: 1, project: pid},
		Charters:          []service.Charter{{Project: pid, Revision: 1, Lead: "team:dev"}},
		AvailableProjects: []projectRow{{Key: pid.String(), Name: "sailry-go"}},
	}
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderCharterDialog(c.Key("dlg"), s, screenActions{})
	}, 900, 1200)
	tester.SetLocale("en")
	settle := func() { tester.Frame(); tester.Advance(200 * time.Millisecond); tester.Frame() }
	settle()

	if !tester.HasText("sailry-go") || !tester.HasText(cat.In("en", "assistant_charter_tab_settings")) || !tester.HasText(cat.In("en", "assistant_charter_tab_sources")) {
		t.Fatalf("missing project title or tabs in %q", tester.Texts())
	}
	if !tester.HasText(cat.In("en", "assistant_charter_autonomy")) {
		t.Fatalf("project settings should render Autonomy selector in %q", tester.Texts())
	}
	if slices.Contains(tester.Texts(), "Goal") {
		t.Fatalf("project settings should not render %q in %q", "Goal", tester.Texts())
	}
	if err := tester.Click(cat.In("en", "assistant_charter_tab_sources")); err != nil {
		t.Fatalf("failed to click Sources tab: %v (%q)", err, tester.Texts())
	}
	settle()
	addBtn, ok := tester.AccessByRole(ui.RoleButton, cat.In("en", "assistant_source_add"))
	if !ok {
		t.Fatalf("missing Add source button in %q", tester.Texts())
	}
	tester.ClickAt(addBtn.Bounds.X+addBtn.Bounds.W/2, addBtn.Bounds.Y+addBtn.Bounds.H/2)
	settle()
	if !tester.HasText(cat.In("en", "assistant_source_choose_kind")) {
		t.Fatalf("drill-down source picker missing heading in %q", tester.Texts())
	}
	if err := tester.Click("GitHub"); err != nil {
		t.Fatalf("failed to pick GitHub source kind: %v (%q)", err, tester.Texts())
	}
	settle()
	// Write-backs are optional and fold under Advanced options.
	if tester.HasText(cat.In("en", "assistant_source_two_way")) {
		t.Fatal("two-way sync should start folded under Advanced options")
	}
	// Scroll the dialog body down so Advanced options is clear of the footer, then expand it.
	tester.Scroll(450, 500, 0, 2000)
	settle()
	advanced, ok := tester.AccessByRole(ui.RoleButton, cat.In("en", "assistant_source_advanced"))
	if !ok || advanced.Offscreen {
		t.Fatalf("missing Advanced options: %+v (%q)", advanced, tester.Texts())
	}
	tester.ClickAt(advanced.Bounds.X+advanced.Bounds.W/2, advanced.Bounds.Y+advanced.Bounds.H/2)
	settle()
	tester.Scroll(450, 500, 0, 2000)
	settle()
	for _, want := range []string{
		cat.In("en", "assistant_source_enabled"),
		cat.In("en", "assistant_source_include_issues"),
		cat.In("en", "assistant_source_include_prs"),
		cat.In("en", "assistant_source_two_way"),
	} {
		if !tester.HasText(want) {
			t.Fatalf("stacked source edit modal missing %q in %q", want, tester.Texts())
		}
	}
	if tester.HasText(cat.In("en", "assistant_source_read_only")) {
		t.Fatal("source edit modal should not render redundant read-only text")
	}
	ghPluginAcct := protocol.ConnectorAccountSummary{
		Kind:         protocol.ConnectorKindGitHub,
		Label:        "GitHub",
		AllowedHosts: []string{"api.githubcopilot.com", "api.github.com"},
	}
	if !accountMatchesSourceKind(ghPluginAcct, service.SourceKindGitHubRepo) {
		t.Fatal("GitHub plugin account with api.github.com should match GitHub repo polling source")
	}
	opts := sourceAccountSelectOptions([]protocol.ConnectorAccountSummary{ghPluginAcct}, service.SourceKindGitHubRepo)
	if len(opts) != 1 || !strings.Contains(opts[0].Label, "api.github.com") {
		t.Fatalf("GitHub account select options = %+v, want api.github.com display host", opts)
	}
}

func TestSourcesPaneNeverDuplicatesErrorsBelowCards(t *testing.T) {
	cat := i18n.New(Locales)
	project := protocol.ProjectID{11}
	s := screen{
		PageLifetime:      1,
		CanWrite:          true,
		AvailableProjects: []projectRow{{Key: project.String(), Name: "sailry-go"}},
		Sources: []service.ProjectSource{
			{
				ID: "src-gh", Project: project, Kind: service.SourceKindGitHubRepo,
				Owner: "sailry", Repo: "sailry-code", Enabled: true,
				Cursor: service.SourceCursor{LastError: "github error"},
			},
			{
				ID: "src-sentry", Project: project, Kind: service.SourceKindSentryProject,
				SentryOrg: "sailry", SentryProject: "sailry", Enabled: true,
				Cursor: service.SourceCursor{LastError: "sentry error"},
			},
		},
	}
	a := screenActions{
		PollProjectSources: func(_ protocol.ProjectID, _ string, done func(int, error)) {
			done(0, errors.New("sentry error; github error"))
		},
	}
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		ui.Column(c.Key("root")).Fill().Padding(16).Gap(12).Children(func() {
			ui.Row(c.Key("bar")).Gap(8).Children(func() {
				renderSourcesToolbar(c, s, a, project)
			})
			renderSourcesPane(c, s, a, project)
		})
	}, 900, 600)
	tester.SetLocale("en")
	tester.Frame()
	if err := tester.Click(cat.In("en", "assistant_source_sync_now")); err != nil {
		t.Fatalf("click Sync now: %v", err)
	}
	tester.Frame()
	if !tester.HasText("github error") || !tester.HasText("sentry error") {
		t.Fatalf("expected each card to show its own error in %q", tester.Texts())
	}
	if tester.HasText("sentry error; github error") {
		t.Fatalf("sources pane should not duplicate joined poll error below cards: %q", tester.Texts())
	}
}
