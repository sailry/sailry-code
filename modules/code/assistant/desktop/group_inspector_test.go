package desktop

import (
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestGroupWaitingScopesAndOpensEachFeedbackOnce(t *testing.T) {
	project, other := protocol.ProjectID{1}, protocol.ProjectID{2}
	s := screen{
		Identity: recipientRow{Key: "team:engineering", Group: "team"},
		Charters: []service.Charter{{Project: project, Lead: "team:engineering"}, {Project: other, Lead: "team:design"}},
		ProjectTriage: []service.TriageItem{
			{ID: 1, Title: "Unresolved incident", Project: project, SourceID: "errors", Status: service.TriageOpen, UpdatedAt: 40, Ref: protocol.ExternalRef{Provider: "sentry"}},
			{ID: 2, Project: other, Status: service.TriageOpen},
			{ID: 3, Project: project, Status: service.TriageDismissed},
		},
		Inbox: []inboxRow{
			{InboxItem: service.InboxItem{ID: 1, Title: "Unresolved incident", SourceID: "errors", Project: project, TriageID: 1}},
			{InboxItem: service.InboxItem{ID: 2, Title: "A channel request", SourceID: "im", Recipient: "team:engineering", CreatedAt: 30}},
			{InboxItem: service.InboxItem{ID: 3, SourceID: "im", Recipient: "team:design"}},
			{InboxItem: service.InboxItem{ID: 4, SourceID: "im", Project: other}},
			{InboxItem: service.InboxItem{ID: 5, SourceID: "im", Project: project}, Node: protocol.NodeID{7}},
			{InboxItem: service.InboxItem{ID: 6, Title: "Review this task", Item: 123, CreatedAt: 20}},
		},
	}
	p := workbench{triage: s.ProjectTriage}
	rows := p.groupWaiting(s, map[uint64]bool{123: true})
	if len(rows) != 3 || rows[0].Title != "Unresolved incident" || rows[0].FeedbackProvider != "sentry" || rows[1].Title != "A channel request" || rows[2].Title != "Review this task" {
		t.Fatalf("group waiting rows = %+v", rows)
	}
	for i, entry := range []workFeedEntry{{kind: inboxIssues, index: 0}, {inbox: true, index: 1}} {
		if rows[i].FeedbackKey != inboxEntryKey(s, entry) {
			t.Fatalf("detail key %q cannot open inbox entry %q", rows[i].FeedbackKey, inboxEntryKey(s, entry))
		}
	}
	if rows[2].FeedbackKey != "" {
		t.Fatal("task review should open the task detail")
	}
}

func TestChannelEditorPreservesMembersOnFailedSaveAndDiscardsRetiredDraft(t *testing.T) {
	cat := i18n.New(Locales)
	s := screen{CanWrite: true, Host: protocol.NodeID{1}, PageLifetime: 2, View: viewRecipient, Identity: recipientRow{Group: "team", Key: "team:engineering"},
		SourcePlugins: []workSourcePluginView{{Package: "test.chat", AllowOwnerCommand: true}}}
	src := service.ProjectSource{ID: "channel", Target: "room", Enabled: true, Revision: 4, Kind: service.SourceKindPlugin, PackageID: "test.chat", TargetRecipient: s.Identity.Key,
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
			TargetRecipient: group.Key, Config: map[string]string{"app_id": "app-123"}})
	}
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderGroupChannels(c, s, group, screenActions{})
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
