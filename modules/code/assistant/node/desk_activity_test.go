package assistantnode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
)

type deskProposalHost struct {
	*workHost
	proposals []protocol.ProjectTaskProposal
	reads     int
}

func (h *deskProposalHost) ListProjectTaskProposals(context.Context, protocol.ProjectID) ([]protocol.ProjectTaskProposal, error) {
	h.reads++
	return slices.Clone(h.proposals), nil
}

func TestDeskProposalListsKeepTheirProjectAudience(t *testing.T) {
	visible, private := protocol.ProjectID{1}, protocol.ProjectID{2}
	base, svc, _ := newWorkHost(t, map[protocol.ProjectID]string{visible: "Visible"})
	host := &deskProposalHost{workHost: base, proposals: []protocol.ProjectTaskProposal{
		{Project: visible, Title: "Original approval", Session: protocol.SessionID{1}, Approval: protocol.ApprovalID{1}},
		{Project: private, Title: "Private proposal", Session: protocol.SessionID{2}, Approval: protocol.ApprovalID{2}},
	}}
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")
	for _, action := range []string{"desk_proposals", "command_center_list", "command_center_index"} {
		raw, _, err := svc.CallWithEvents(ctx, protocol.NodeID{}, protocol.RequestID{}, protocol.NativeModuleCall{Module: assistantModuleID, Scope: protocol.NativeModuleScopeProfile, Action: action, ReadOnly: true, Input: json.RawMessage(`{}`)})
		if err != nil {
			t.Fatal(action, err)
		}
		var data struct {
			Proposals []protocol.ProjectTaskProposal `json:"proposals"`
		}
		if err := json.Unmarshal(raw, &data); err != nil || len(data.Proposals) != 1 || data.Proposals[0] != host.proposals[0] {
			t.Fatalf("%s: %+v, %v", action, data.Proposals, err)
		}
	}
}

func TestCommandCenterListStaysWithinNativeModuleJSONLimit(t *testing.T) {
	proj := protocol.ProjectID{7}
	base, svc, store := newWorkHost(t, map[protocol.ProjectID]string{proj: "Aula"})
	host := &deskProposalHost{workHost: base}
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")

	// Seed an active task that must always survive payload compaction.
	card, err := store.CreateProjectTaskCardWithSourceGroup(ctx, host.LocalNodeID(), protocol.CreateProjectTodoInput{
		Project: proj,
		Title:   "Review aula project",
		Message: strings.Repeat("Review details <with> & html chars. ", 80),
	}, "team:11111111-1111-1111-1111-111111111111")
	if err != nil {
		t.Fatalf("create task card: %v", err)
	}

	// Seed 300 bulky triage items (>350 KiB raw JSON) to reproduce the 256 KiB overflow.
	longSummary := strings.Repeat("Large external issue body <tag> & detail. ", 25)
	drafts := make([]assistant.TriageItem, 0, 300)
	for i := range 300 {
		ref := protocol.ExternalRef{
			Provider: "github",
			Kind:     "issue",
			ID:       fmt.Sprintf("%d", i+1),
			Key:      fmt.Sprintf("org/repo#%d", i+1),
			URL:      fmt.Sprintf("https://github.com/org/repo/issues/%d", i+1),
		}
		drafts = append(drafts, assistant.TriageItem{
			Ref:     ref,
			Title:   fmt.Sprintf("External issue #%d", i+1),
			Summary: longSummary,
			Author:  "octocat",
			Labels:  []string{"bug", "p1", "backend"},
			CIState: "pending",
		})
	}
	if _, err := store.UpsertTriageItems(host.LocalNodeID(), proj, "src-1", drafts, 1_700_000_000_000); err != nil {
		t.Fatalf("upsert triage items: %v", err)
	}

	reviewSections := make([]assistant.TaskSection, 12)
	for i := range reviewSections {
		reviewSections[i] = assistant.TaskSection{Title: fmt.Sprintf("核对 %d", i+1), Desc: strings.Repeat("项目交付记录。", 15), Content: strings.Repeat("完整验收记录，包括 < 和 &。", 25)}
	}
	for i := range 36 {
		item, err := store.Create(assistant.Draft{Node: host.LocalNodeID(), Project: proj, Title: fmt.Sprintf("Review %d", i+1), Owner: "self"})
		if err != nil {
			t.Fatal(err)
		}
		item, err = store.StartTurnReview(item.ID, item.Revision, "Review")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err = store.CompletePreReviewStructuredWithDelta(item.ID, item.Revision, "Summary", assistant.OwnerActionConfirm, "Confirm", reviewSections); err != nil {
			t.Fatal(err)
		}
	}
	pages := 0
	var continuation assistant.BoardCursor
	readPage := func(cursor assistant.BoardCursor) (json.RawMessage, error) {
		input, err := json.Marshal(cursor)
		if err != nil {
			return nil, err
		}
		page, _, err := svc.CallWithEvents(ctx, protocol.NodeID{}, protocol.RequestID{}, protocol.NativeModuleCall{
			Module: assistantModuleID, Scope: protocol.NativeModuleScopeProfile, Action: "command_center_list", ReadOnly: true, Input: input,
		})
		if err == nil {
			err = (protocol.NativeModuleResult{Output: page}).Validate()
		}
		if pages == 1 {
			continuation = cursor
		}
		pages++
		return page, err
	}
	raw, err := assistant.ReadBoardDocument(ctx, readPage)
	if err != nil {
		t.Fatalf("command_center_list failed: %v", err)
	}
	if pages < 2 || host.reads != 1 {
		t.Fatalf("large board used %d pages and read proposals %d times", pages, host.reads)
	}
	var res struct {
		Items  []assistant.Item       `json:"items"`
		Triage []assistant.TriageItem `json:"triage"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatalf("unmarshal command_center_list: %v", err)
	}
	if len(res.Items) != 37 || !slices.ContainsFunc(res.Items, func(item assistant.Item) bool { return item.ID == card.Item && item.Title == "Review aula project" }) {
		t.Fatalf("lost active tasks: count %d", len(res.Items))
	}
	for _, item := range res.Items {
		if item.ID != card.Item && !slices.Equal(item.ReportSections.Items(), reviewSections) {
			t.Fatalf("lost report content for card %d", item.ID)
		}
	}
	if len(res.Triage) != len(drafts) {
		t.Fatalf("lost visible triage entries: got %d, want %d", len(res.Triage), len(drafts))
	}
	requireChanged := func() {
		t.Helper()
		page, err := readPage(continuation)
		if fault, ok := errors.AsType[*protocol.Fault](err); !ok || fault.Code != protocol.ErrorCodeRevisionConflict || len(page) != 0 {
			t.Fatalf("stale cursor returned %d bytes and error %v", len(page), err)
		}
	}
	delete(base.projects, proj)
	requireChanged()
	base.projects[proj] = "Aula"
	if _, err := store.Create(assistant.Draft{Node: host.LocalNodeID(), Project: proj, Title: "New task", Owner: "self"}); err != nil {
		t.Fatal(err)
	}
	requireChanged()
}
