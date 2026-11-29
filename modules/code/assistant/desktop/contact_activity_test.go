package desktop

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestActivityFiltersPendingWorkAndProjectTimeline(t *testing.T) {
	a, b := protocol.ProjectID{1}, protocol.ProjectID{2}
	s := screen{View: viewInbox, Inbox: []inboxRow{
		{InboxItem: service.InboxItem{Project: a, Kind: service.InboxApproval}, LiveApproval: true},
		{InboxItem: service.InboxItem{Project: a, Kind: service.InboxDecision, FlowDecision: true}},
		{InboxItem: service.InboxItem{Project: a, Kind: service.InboxReview}},
		{InboxItem: service.InboxItem{Project: a, Kind: service.InboxBlocked}},
		{InboxItem: service.InboxItem{Project: a, Kind: service.InboxBrief}},
	}, ProjectTriage: []service.TriageItem{{Project: a, Status: service.TriageOpen}, {Project: b, Status: service.TriageOpen}},
		ProjectActivity: &recipientInfo{Timeline: []inspectorEvent{{Item: service.Item{Project: a}}, {Item: service.Item{Project: b}}}}}
	s.Feed = buildWorkFeed(s)
	cat := i18n.New(Locales)
	var kinds []inboxTab
	kind := inboxPending
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		layout := workFeedLayout{}
		layout.update(c, s, kind, a.String(), false)
		kinds = nil
		for _, day := range layout.groups {
			for _, entry := range day.rows {
				if entry.project != a.String() {
					t.Fatal("foreign project in filtered activity")
				}
				kinds = append(kinds, entry.kind)
			}
		}
	}, 700, 400)
	tester.Frame()
	if !slices.Equal(kinds, []inboxTab{inboxPending, inboxPending, inboxPending, inboxPending, inboxIssues}) {
		t.Fatalf("pending entries = %v", kinds)
	}
	kind = inboxProgress
	tester.Frame()
	if !slices.Equal(kinds, []inboxTab{inboxProgress}) {
		t.Fatalf("project progress = %v", kinds)
	}
}
