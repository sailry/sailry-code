package attention

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func taskScreen(t *testing.T, v *View) (*ui.Tester, func(string)) {
	t.Helper()
	screen := newTester(t, v, 320, 650, false)
	screen.SetInsets(48, 0, 34, 0)
	return screen, func(title string) {
		t.Helper()
		if err := screen.Click(title); err != nil {
			t.Fatalf("%v: %v", err, screen.Texts())
		}
	}
}

func TestApprovalUsesDeviceLanguageWithoutChangingTheRequest(t *testing.T) {
	defer i18n.Set("en")
	text := func(en, alternate string) obj {
		return obj{"label": "Host fallback", "locales": obj{"en": en, "zh-CN": alternate}}
	}
	call := obj{
		"name": "write_file", "row": obj{"label": text("Write file", "Alternate title")},
		"approval": obj{"session": sessionID, "state": "pending", "id": requestID},
		"approval_view": obj{
			"context": "docs/Note.md", "description": text("Save notes", "Alternate description"),
			"notices": []obj{text("Replaces a file", "Alternate notice")},
		},
		"detail_state": obj{"kind": "ready"}, "detail": obj{"arguments": obj{"text": "Private argument"}},
	}
	view := obj{"connected": true, "snapshot": obj{"page": obj{"session": sessionID}}, "calls": []obj{call}}
	original := wire.Encode(view)
	v := New(t.Context(), nil, obj{"session": sessionID}, nil, func() {})
	defer v.Close()
	v.live, _ = inspect(view, sessionID)
	s, click := taskScreen(t, v)
	click("Write file")
	check := func(want ...string) {
		t.Helper()
		s.Frame()
		for _, value := range append(want, "docs/Note.md") {
			if !s.HasText(value) {
				t.Fatalf("missing %q in %v", value, s.Texts())
			}
		}
		if s.HasText("write_file") || s.HasText("Private argument") || s.HasText("Host fallback") {
			t.Fatal("approval exposed a raw name or argument")
		}
	}
	check("Write file", "Save notes", "Replaces a file")
	setLocale(s, "zh-CN")
	check("Alternate title", "Alternate description", "Alternate notice")
	setLocale(s, "en")
	check("Write file", "Save notes", "Replaces a file")
	data := at(v.selected().build("approve", nil, 1), "data")
	if data["session"] != sessionID || data["approval"] != requestID || data["decision"] != "approve" || wire.Encode(view) != original {
		t.Fatal("a language change mutated the host data or decision target")
	}
}

func TestApprovalNameFallbacks(t *testing.T) {
	const name = "vendor_custom_tool"
	r := request{tool: name, approval: true, toolLabel: obj{"label": "Vendor tool", "locales": obj{"de": "Other language"}}}
	if r.toolName() != "Vendor tool" {
		t.Fatal("missing translation must use the default label")
	}
	r.toolLabel = nil
	if r.toolName() != name {
		t.Fatal("a tool without a label must retain its original name")
	}
}

func TestMatchingToolLabelsKeepSeparateApprovalTargets(t *testing.T) {
	defer i18n.Set("en")
	const secondID = "0a415537-b569-4609-82aa-9bd0153b75b1"
	call := func(id, tool, label string) obj {
		return obj{
			"name": tool, "resolved": obj{"label": obj{"label": label, "locales": obj{"zh-CN": "Same label"}}},
			"approval":     obj{"session": sessionID, "state": "pending", "id": id},
			"detail_state": obj{"kind": "ready"},
		}
	}
	view := obj{
		"connected": true, "snapshot": obj{"page": obj{"session": sessionID}},
		"calls": []obj{call(requestID, "write_file", "Write file"), call(secondID, "vendor_save", "Save notes")},
	}
	v := New(t.Context(), nil, obj{"session": sessionID}, nil, func() {})
	defer v.Close()
	v.live, _ = inspect(view, sessionID)
	screen, _ := taskScreen(t, v)
	setLocale(screen, "zh-CN")
	screen.Frame()
	var rows []ui.Rect
	for _, c := range screen.AccessAll() {
		if c.Role == ui.RoleButton && c.Name == "Same label" && !c.Offscreen {
			rows = append(rows, c.Bounds)
		}
	}
	if len(rows) != 2 {
		t.Fatalf("lost a tool with the same display label: %v", screen.Texts())
	}
	r := rows[1]
	clickAt(screen, r.X+r.W/2, r.Y+r.H/2)
	setLocale(screen, "en")
	screen.Frame()
	selected := v.selected()
	if selected == nil || selected.tool != "vendor_save" || !screen.HasText("Save notes") {
		t.Fatalf("language change redirected the selection: %v", screen.Texts())
	}
	if data := at(selected.build("approve", nil, 1), "data"); data["approval"] != secondID || data["session"] != sessionID {
		t.Fatal("approval targeted the wrong tool")
	}
}

func TestPendingRequestMustStillBeLive(t *testing.T) {
	exited := false
	v := New(t.Context(), nil, obj{"session": "0", "overview": inbox.Overview{
		Bots:  []inbox.Bot{{ID: "role:b", Name: "Chen"}},
		Chats: []inbox.Chat{{ID: "0", BotID: "role:b", Title: "Testing"}},
	}}, nil, func() { exited = true })
	defer v.Close()
	s, click := taskScreen(t, v)
	if slices.Contains(s.Texts(), "Allow once") || !slices.Contains(s.Texts(), "Chen") {
		t.Fatalf("list exposed a decision or missed the assistant: %v", s.Texts())
	}
	click("Run tests")
	if !slices.Contains(s.Texts(), "go test ./...") || v.NavigationDepth() != 1 {
		t.Fatal(s.Texts())
	}
	v.live.requests[0].ready = false
	v.publish()
	s.Frame()
	if slices.Contains(s.Texts(), "Allow once") {
		t.Fatal("missing details still approvable")
	}
	v.watchFailed, v.live.live = true, false
	v.publish()
	s.Frame()
	if !slices.Contains(s.Texts(), "Retry") || slices.Contains(s.Texts(), "Deny") {
		t.Fatal(s.Texts())
	}
	v.live = pending{live: true}
	v.publish()
	s.Frame()
	if slices.Contains(s.Texts(), "Allow once") {
		t.Fatal("stale request still approvable")
	}
	click("Return to conversation")
	if !exited {
		t.Fatal("could not return to conversation")
	}
}

func TestGuidanceAndCancellationHaveSeparateSteps(t *testing.T) {
	v := New(t.Context(), nil, obj{"session": "1", "pending": false, "running": true, "revision": 1}, nil, func() {})
	defer v.Close()
	s, click := taskScreen(t, v)
	click("Verify sign-in")
	checkFooter(t, s, "Cancel task", "Guide task")
	click("Guide task")
	if v.NavigationDepth() != 2 || !slices.Contains(s.Texts(), "Add instructions") {
		t.Fatal(s.Texts())
	}
	click("Back")
	if v.item == nil || v.NavigationDepth() != 1 {
		t.Fatal("back skipped the task")
	}
	click("Cancel task")
	click("Close")
	if v.confirm != "" || v.item["status"] != "in_progress" {
		t.Fatal("dismissal cancelled a task")
	}
	click("Cancel task")
	click("Confirm: Cancel task")
	if v.item != nil || v.rows[0]["status"] != "cancelled" {
		t.Fatal("confirmation failed")
	}
}

func TestReviewFeedbackReturnsToTask(t *testing.T) {
	v := New(t.Context(), nil, obj{"session": "0", "pending": false}, nil, func() {})
	defer v.Close()
	s, click := taskScreen(t, v)
	click("Preview the new home screen")
	checkFooter(t, s, "Cancel task", "Return for revision", "Accept delivery")
	click("Return for revision")
	click("What needs changing")
	s.Type("Check dark mode")
	click("Send feedback")
	if v.confirm != "card_return" || v.note != "Check dark mode" {
		t.Fatalf("feedback lost: %v", s.Texts())
	}
	click("Cancel")
	if v.composing != "card_return" || v.confirm != "" || v.note != "Check dark mode" {
		t.Fatal("dismissal dropped revision draft")
	}
	click("Send feedback")
	click("Confirm: Return for revision")
	if v.item != nil || v.rows[0]["status"] != "in_progress" {
		t.Fatal("return did not reach board")
	}
}

func TestGuidanceStaysWithOriginalTurn(t *testing.T) {
	v := New(t.Context(), nil, obj{"session": "1", "pending": false, "running": true}, nil, func() {})
	defer v.Close()
	v.beginGuide()
	v.guide = "Check landscape"
	v.live.turn = "replacement"
	v.guideTurn()
	if v.guide == "" || v.composing != "guide" {
		t.Fatal("sent instructions to a replacement turn")
	}
	if !v.Back() {
		t.Fatal("could not go back")
	}
	v.beginGuide()
	if v.guide != "" {
		t.Fatal("copied old instructions into another turn")
	}
}

func TestFailedReviewRequiresExplicitRecheck(t *testing.T) {
	v := New(t.Context(), nil, obj{"session": "0", "pending": false}, nil, func() {})
	defer v.Close()
	v.rows[0]["acceptance"] = obj{"state": "failed", "can_recheck": true}
	v.rows[0]["owner_action"] = "merge"
	s, click := taskScreen(t, v)
	click("Preview the new home screen")
	if !slices.Contains(s.Texts(), "Checks failed") || slices.Contains(s.Texts(), "Merge changes") {
		t.Fatal(s.Texts())
	}
	checkFooter(t, s, "Cancel task", "Recheck")
	click("Recheck")
	if v.confirm != "card_recheck" || v.item == nil {
		t.Fatal("recheck skipped confirmation")
	}
	click("Cancel")
	if v.confirm != "" || v.item == nil {
		t.Fatal("dismissal unexpectedly changed the task")
	}
}

func TestAutomaticReviewShowsOnlyTheVisibleAnswer(t *testing.T) {
	session := "1"
	spec := obj{"prompt": "", "input": obj{"kind": "plan"}}
	call := obj{"name": "plan_review", "question": obj{"session": session, "id": "review", "turn": "t", "state": obj{"kind": "pending"}}, "detail": obj{"arguments": spec}}
	row := func(entry, kind, text string) obj {
		return obj{"source": obj{"entry": entry}, "part": command(kind, text)}
	}
	view := obj{
		"connected": true, "calls": []obj{call},
		"snapshot": obj{"page": obj{"session": session, "runs": []obj{{"kind": "task", "status": "completed", "turn": "t"}}}},
		"segments": obj{
			"other": []obj{{"rows": []obj{row("a", "text", "Another turn")}}},
			"t": []obj{{"rows": []obj{
				row("a", "text", "Old answer"),
				row("b", "text", "First line"),
				row("b", "text", "Second line"),
				row("b", "reasoning", "Hidden"),
				row("c", "tool_call", "Arguments"),
			}}},
		},
	}
	v := New(t.Context(), nil, obj{"session": session}, nil, func() {})
	defer v.Close()
	v.live, _ = inspect(view, session)
	if len(v.live.requests) != 1 || !v.live.requests[0].completed || v.live.requests[0].plan != "First line\nSecond line" {
		t.Fatal("plan contains unrelated or incomplete content")
	}
	s, click := taskScreen(t, v)
	click("Confirm plan")
	if !slices.Contains(s.Texts(), "Start coding") || !slices.Contains(s.Texts(), "Feedback") {
		t.Fatal(s.Texts())
	}
	delete(v.scope, "revision")
	v.publish()
	s.Frame()
	if slices.Contains(s.Texts(), "Start coding") {
		t.Fatal("can submit without a current revision")
	}
	spec["prompt"] = "Explicit plan"
	p, _ := inspect(view, session)
	if p.requests[0].plan != "" {
		t.Fatal("replaced explicit plan content")
	}
}

func TestEmptySessionCanReturnToConversation(t *testing.T) {
	exited := false
	v := New(t.Context(), nil, obj{"session": "empty", "pending": false}, nil, func() { exited = true })
	defer v.Close()
	_, click := taskScreen(t, v)
	click("Return to conversation")
	if !exited {
		t.Fatal("empty session did not return to its conversation")
	}
}

func checkFooter(t *testing.T, s *ui.Tester, titles ...string) {
	t.Helper()
	var prev ui.Rect
	for i, title := range titles {
		action, ok := s.AccessByRole(ui.RoleButton, title)
		r := action.Bounds
		if !ok || action.Offscreen || r.H < 44 || r.X <= prev.X+prev.W || r.X+r.W > 304 ||
			(i > 0 && (r.Y != prev.Y || r.H != prev.H)) {
			t.Fatalf("misplaced %q: %v after %v", title, r, prev)
		}
		prev = r
	}
}

func TestRequestActionsShareFooterOnSmallScreens(t *testing.T) {
	for _, tc := range []struct {
		kind, middle, last string
	}{
		{"plan", "Send feedback", "Start coding"},
		{"form", "Decline", "Send answer"},
		{"url", "Decline", "Open link"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			v := New(t.Context(), nil, obj{"session": "0"}, nil, func() {})
			defer v.Close()
			v.focus = "question"
			v.selected().spec["input"] = obj{"kind": tc.kind, "url": "https://example.com"}
			s, _ := taskScreen(t, v)
			s.Frame()
			checkFooter(t, s, "Cancel request", tc.middle, tc.last)
		})
	}
}

func TestCustomAnswerCannotLeakIntoSingleChoice(t *testing.T) {
	v := New(t.Context(), nil, obj{"session": "0"}, nil, func() {})
	defer v.Close()
	s, click := taskScreen(t, v)
	click("Which theme should I preview")
	click("Light")
	click("Other")
	click("Your answer")
	s.Type("System")
	d := v.drafts["question"]
	input := at(v.selected().spec, "input")
	if len(d.selected) != 0 || at(d.answer(input), "data")["other"] != "System" {
		t.Fatalf("custom reply lost: %#v", d)
	}
	click("Dark")
	if d.other || d.text != "" || !slices.Equal(d.selected, []int{1}) || at(d.answer(input), "data")["other"] != nil {
		t.Fatalf("single choice retained a custom reply: %#v", d)
	}
}

func TestProgressFollowsOnlyVisibleStepsOfTheActiveTurn(t *testing.T) {
	progress := func(turn, text string) obj {
		return obj{"turn": turn, "progress": obj{"steps": []obj{{"description": text, "state": "in_progress"}}}}
	}
	hidden := progress("a", "Hidden")
	hidden["hidden"] = true
	view := obj{
		"connected": true,
		"snapshot":  obj{"page": obj{"session": "1", "runs": []obj{{"kind": "task", "status": "running", "turn": "a"}}}},
		"calls":     []obj{progress("a", "Replaced"), progress("a", "Current"), hidden, progress("b", "Another turn")},
	}
	live, _ := inspect(view, "1")
	if len(live.steps) != 1 || live.steps[0].Description != "Current" {
		t.Fatalf("wrong progress: %v", live.steps)
	}
}

func TestSwitchingTasksSeparatesProgress(t *testing.T) {
	var active inbox.Message
	v := New(t.Context(), nil, obj{
		"stepsSession": "1",
		"steps":        []inbox.Step{{Description: "Read", State: "completed"}, {Description: "Write", State: "skipped"}, {Description: "Test", State: "in_progress"}},
		"checklist": func(c *ui.Context, m inbox.Message) bool {
			active = m
			checklistText(c, "Live checklist")
			return true
		},
	}, nil, func() {})
	defer v.Close()
	v.rows = append(v.rows, obj{"id": 123, "revision": 1, "session": "2", "title": "Another task", "status": "in_progress"})
	v.rows = append(v.rows, obj{"id": 124, "revision": 1, "session": "1", "title": "Next task", "status": "in_progress"})
	s, click := taskScreen(t, v)
	click("Verify sign-in")
	first := active.ID
	if first == "" || active.Completed != 2 || len(active.Steps) != 3 {
		t.Fatalf("missing step counts: %v", active)
	}
	click("Back")
	click("Another task")
	if slices.Contains(s.Texts(), "Live checklist") {
		t.Fatal("steps rendered under an unrelated task")
	}
	click("Back")
	click("Next task")
	if active.ID == first || !slices.Contains(s.Texts(), "Live checklist") {
		t.Fatal("shared expansion state across tasks")
	}
}

func TestTaskReportUsesBoundedPreviewsAndMarkdownDrawer(t *testing.T) {
	v := New(t.Context(), nil, obj{}, nil, func() {})
	defer v.Close()
	body := "### Review areas\n\n- **Open** the document\n- Check previews\n- Check mobile\n\n" + strings.Repeat("Full details ", 300)
	v.item = obj{"id": 1, "status": "completed", "revision": 1, "title": "Review"}
	v.report = obj{"id": 1, "status": "completed", "revision": 1, "title": "Review", "description": body,
		"sections": []obj{{"title": "Evidence", "desc": "**Summary** only", "content": "## Supporting detail\n\nThe full report."}}}
	s, click := taskScreen(t, v)
	if !s.HasText("Summary only") || s.HasText(body) || s.HasText("Supporting detail") {
		t.Fatalf("long report on detail page: %v", s.Texts())
	}
	click("Evidence")
	if v.section == nil || !s.HasText("Supporting detail") || s.HasText("## Supporting detail") {
		t.Fatalf("missing formatted drawer: %v", s.Texts())
	}
	click("Close")
	click("Description")
	if v.section == nil || !s.HasText("Review areas") {
		t.Fatalf("description did not render: %v", s.Texts())
	}
	if !v.Back() || v.section != nil || v.report == nil {
		t.Fatal("back lost task")
	}
}

func TestTaskPreviewPrefersDescriptionOrLatestLines(t *testing.T) {
	part := taskSection{description: "**Summary** only", body: strings.Repeat("First line\n", 200) + "- First change\n\n- Second change\n- **Latest** change\n"}
	if got := part.preview(); got != "Summary only" {
		t.Fatalf("description: %q", got)
	}
	part.description = ""
	if got := part.preview(); got != "…First change\nSecond change\nLatest change" {
		t.Fatalf("latest: %q", got)
	}
}
