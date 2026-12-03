package assistantnode

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
)

func TestCommandCenterListSummaryOnlyCompactsAndRespectsVisibility(t *testing.T) {
	visible := protocol.ProjectID{11}
	hidden := protocol.ProjectID{12}
	base, svc, store := newWorkHost(t, map[protocol.ProjectID]string{visible: "Visible"})
	host := &deskProposalHost{
		workHost: base,
		proposals: []protocol.ProjectTaskProposal{
			{Project: visible, Title: "Pending proposal", Session: protocol.SessionID{1}, Approval: protocol.ApprovalID{1}},
		},
	}
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")

	longBody := strings.Repeat("Detailed markdown paragraph with findings.\n\n", 120)
	visibleItem, err := store.Create(assistant.Draft{
		Node:               host.LocalNodeID(),
		Project:            visible,
		Title:              "Visible task",
		Owner:              "self",
		Description:        longBody,
		AcceptanceCriteria: []string{"Criterion A", "Criterion B"},
	})
	if err != nil {
		t.Fatal(err)
	}
	visibleItem, err = store.StartTurnReview(visibleItem.ID, visibleItem.Revision, "Review")
	if err != nil {
		t.Fatal(err)
	}
	sections := make([]assistant.TaskSection, 8)
	for i := range sections {
		sections[i] = assistant.TaskSection{
			Title:   fmt.Sprintf("Section %d", i+1),
			Desc:    strings.Repeat("Summary line. ", 10),
			Content: strings.Repeat("Verbose report body with details. ", 30),
		}
	}
	if _, _, err := store.CompletePreReviewStructuredWithDelta(
		visibleItem.ID,
		visibleItem.Revision,
		longBody,
		assistant.OwnerActionConfirm,
		"Confirm delivery",
		sections,
	); err != nil {
		t.Fatal(err)
	}

	// Hidden project item must never leak into summary_only output.
	if _, err := store.Create(assistant.Draft{
		Node:        host.LocalNodeID(),
		Project:     hidden,
		Title:       "Private project task",
		Owner:       "self",
		Description: "Secret description",
	}); err != nil {
		t.Fatal(err)
	}

	// Seed bulky triage to verify summary_only omits non-list fields.
	drafts := make([]assistant.TriageItem, 0, 50)
	for i := range 50 {
		drafts = append(drafts, assistant.TriageItem{
			Ref: protocol.ExternalRef{
				Provider: "github",
				Kind:     "issue",
				ID:       fmt.Sprintf("%d", i+1),
				Key:      fmt.Sprintf("org/repo#%d", i+1),
				URL:      fmt.Sprintf("https://github.com/org/repo/issues/%d", i+1),
			},
			Title:   fmt.Sprintf("Issue #%d", i+1),
			Summary: strings.Repeat("Triage body text. ", 20),
		})
	}
	if _, err := store.UpsertTriageItems(host.LocalNodeID(), visible, "src-1", drafts, 1_700_000_000_000); err != nil {
		t.Fatal(err)
	}

	summaryRaw, _, err := svc.CallWithEvents(ctx, protocol.NodeID{}, protocol.RequestID{}, protocol.NativeModuleCall{
		Module:   assistantModuleID,
		Scope:    protocol.NativeModuleScopeProfile,
		Action:   "command_center_list",
		ReadOnly: true,
		Input:    json.RawMessage(`{"summary_only":true}`),
	})
	if err != nil {
		t.Fatalf("summary_only command_center_list failed: %v", err)
	}
	if host.reads != 0 {
		t.Fatalf("expected summary_only to skip deskProposals, got %d reads", host.reads)
	}

	var summaryMap map[string]json.RawMessage
	if err := json.Unmarshal(summaryRaw, &summaryMap); err != nil {
		t.Fatalf("unmarshal summary raw: %v", err)
	}
	for _, omitted := range []string{"proposals", "history_bots", "bindings", "groups", "charters", "reports", "minutes", "sources", "triage", "standing_grants", "contact_permissions"} {
		if _, present := summaryMap[omitted]; present {
			t.Fatalf("summary_only unexpectedly included %q", omitted)
		}
	}

	var summary struct {
		Version string           `json:"version"`
		Items   []assistant.Item `json:"items"`
	}
	if err := json.Unmarshal(summaryRaw, &summary); err != nil {
		t.Fatalf("unmarshal summary payload: %v", err)
	}
	if summary.Version == "" {
		t.Fatalf("expected non-empty version token")
	}
	if len(summary.Items) != 1 || summary.Items[0].ID != visibleItem.ID {
		t.Fatalf("expected only visible item %d, got %+v", visibleItem.ID, summary.Items)
	}
	got := summary.Items[0]
	if utf8.RuneCountInString(got.Description) > summaryPreviewMaxRunes {
		t.Fatalf("expected trimmed description <= %d runes, got %d", summaryPreviewMaxRunes, utf8.RuneCountInString(got.Description))
	}
	if strings.Contains(got.Description, "\n") {
		t.Fatalf("expected single-paragraph description preview, got %q", got.Description)
	}
	if utf8.RuneCountInString(got.Delivery) > summaryPreviewMaxRunes {
		t.Fatalf("expected trimmed delivery <= %d runes, got %d", summaryPreviewMaxRunes, utf8.RuneCountInString(got.Delivery))
	}
	if got.ReportSections != "" {
		t.Fatalf("expected report_sections omitted in summary_only")
	}
	if got.AcceptanceCriteria != "" {
		t.Fatalf("expected acceptance_criteria omitted in summary_only")
	}

	// Full command_center_list still returns full items + proposals + triage and is much larger.
	fullRaw, err := assistant.ReadBoardDocument(ctx, func(cursor assistant.BoardCursor) (json.RawMessage, error) {
		input, err := json.Marshal(cursor)
		if err != nil {
			return nil, err
		}
		page, _, err := svc.CallWithEvents(ctx, protocol.NodeID{}, protocol.RequestID{}, protocol.NativeModuleCall{
			Module:   assistantModuleID,
			Scope:    protocol.NativeModuleScopeProfile,
			Action:   "command_center_list",
			ReadOnly: true,
			Input:    input,
		})
		return page, err
	})
	if err != nil {
		t.Fatalf("full command_center_list failed: %v", err)
	}
	if host.reads != 1 {
		t.Fatalf("expected full command_center_list to read proposals once, got %d", host.reads)
	}
	if len(summaryRaw)*5 >= len(fullRaw) {
		t.Fatalf("expected summary payload (%d B) to be dramatically smaller than full payload (%d B)", len(summaryRaw), len(fullRaw))
	}
	var full struct {
		Version   string                         `json:"version"`
		Items     []assistant.Item               `json:"items"`
		Proposals []protocol.ProjectTaskProposal `json:"proposals"`
		Triage    []assistant.TriageItem         `json:"triage"`
	}
	if err := json.Unmarshal(fullRaw, &full); err != nil {
		t.Fatalf("unmarshal full payload: %v", err)
	}
	if full.Version == "" || full.Version == summary.Version {
		t.Fatalf("expected distinct non-empty full version (%q) vs summary version (%q)", full.Version, summary.Version)
	}
	if len(full.Items) != 1 || full.Items[0].ReportSections == "" || len(full.Proposals) != 1 || len(full.Triage) != len(drafts) {
		t.Fatalf("full command_center_list lost expected fields: items=%d proposals=%d triage=%d", len(full.Items), len(full.Proposals), len(full.Triage))
	}
}

func TestCommandCenterListSinceVersionNegotiation(t *testing.T) {
	proj := protocol.ProjectID{21}
	base, svc, store := newWorkHost(t, map[protocol.ProjectID]string{proj: "Alpha"})
	host := &deskProposalHost{workHost: base}
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")

	first, err := store.Create(assistant.Draft{
		Node:    host.LocalNodeID(),
		Project: proj,
		Title:   "Initial task",
		Owner:   "self",
	})
	if err != nil {
		t.Fatal(err)
	}

	callList := func(input string) json.RawMessage {
		t.Helper()
		raw, _, err := svc.CallWithEvents(ctx, protocol.NodeID{}, protocol.RequestID{}, protocol.NativeModuleCall{
			Module:   assistantModuleID,
			Scope:    protocol.NativeModuleScopeProfile,
			Action:   "command_center_list",
			ReadOnly: true,
			Input:    json.RawMessage(input),
		})
		if err != nil {
			t.Fatalf("command_center_list(%s) failed: %v", input, err)
		}
		return raw
	}

	// 1. Initial summary fetch returns version + 1 item.
	raw1 := callList(`{"summary_only":true}`)
	var res1 struct {
		Unchanged bool             `json:"unchanged"`
		Version   string           `json:"version"`
		Items     []assistant.Item `json:"items"`
	}
	if err := json.Unmarshal(raw1, &res1); err != nil {
		t.Fatal(err)
	}
	if res1.Unchanged || res1.Version == "" || len(res1.Items) != 1 || res1.Items[0].ID != first.ID {
		t.Fatalf("unexpected initial summary response: %+v", res1)
	}

	// 2. Repeating with matching since_version short-circuits with unchanged:true and no items.
	raw2 := callList(fmt.Sprintf(`{"summary_only":true,"since_version":%q}`, res1.Version))
	var res2Map map[string]json.RawMessage
	if err := json.Unmarshal(raw2, &res2Map); err != nil {
		t.Fatal(err)
	}
	if _, hasItems := res2Map["items"]; hasItems {
		t.Fatalf("unchanged response must not include items: %s", raw2)
	}
	var res2 struct {
		Unchanged bool   `json:"unchanged"`
		Version   string `json:"version"`
	}
	if err := json.Unmarshal(raw2, &res2); err != nil {
		t.Fatal(err)
	}
	if !res2.Unchanged || res2.Version != res1.Version {
		t.Fatalf("expected unchanged=true version=%q, got %+v", res1.Version, res2)
	}
	if host.reads != 0 {
		t.Fatalf("unchanged short-circuit must not read proposals, got %d", host.reads)
	}

	// 3. Mutating the board changes the version and returns fresh items.
	second, err := store.Create(assistant.Draft{
		Node:    host.LocalNodeID(),
		Project: proj,
		Title:   "Second task",
		Owner:   "self",
	})
	if err != nil {
		t.Fatal(err)
	}
	raw3 := callList(fmt.Sprintf(`{"summary_only":true,"since_version":%q}`, res1.Version))
	var res3 struct {
		Unchanged bool             `json:"unchanged"`
		Version   string           `json:"version"`
		Items     []assistant.Item `json:"items"`
	}
	if err := json.Unmarshal(raw3, &res3); err != nil {
		t.Fatal(err)
	}
	if res3.Unchanged || res3.Version == "" || res3.Version == res1.Version {
		t.Fatalf("expected new version after mutation (old=%q), got %+v", res1.Version, res3)
	}
	if len(res3.Items) != 2 || res3.Items[1].ID != second.ID {
		t.Fatalf("expected 2 items including %d, got %+v", second.ID, res3.Items)
	}

	// 4. Changing project visibility invalidates the version token too.
	other := protocol.ProjectID{22}
	base.projects[other] = "Beta"
	raw4 := callList(fmt.Sprintf(`{"summary_only":true,"since_version":%q}`, res3.Version))
	var res4 struct {
		Unchanged bool   `json:"unchanged"`
		Version   string `json:"version"`
	}
	if err := json.Unmarshal(raw4, &res4); err != nil {
		t.Fatal(err)
	}
	if res4.Unchanged || res4.Version == "" || res4.Version == res3.Version {
		t.Fatalf("expected version change when allowed projects changed, got %+v", res4)
	}
}
