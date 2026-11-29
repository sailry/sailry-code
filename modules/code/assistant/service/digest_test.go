package assistant

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestBuildProjectDigestSignalsAndCursor(t *testing.T) {
	store := NewStore(t.TempDir())
	node := protocol.NodeID{1}
	otherNode := protocol.NodeID{2}
	project := protocol.ProjectID{10}
	otherProject := protocol.ProjectID{11}

	// Empty project has HasChanges == false.
	empty, err := store.BuildProjectDigest(node, project, 0, 0, time.Hour, time.Now())
	if err != nil || empty.HasChanges || empty.RecordCursor != 0 {
		t.Fatalf("empty digest = %+v, %v", empty, err)
	}

	// Create tasks across lanes plus out-of-scope tasks.
	unownedTodo, err := store.Create(Draft{Node: node, Project: project, Title: "Unowned backlog item"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(Draft{Node: node, Project: project, Title: "Owned todo", Owner: "self"}); err != nil {
		t.Fatal(err)
	}
	inProg, err := store.Create(Draft{Node: node, Project: project, Title: "Stale worker task", Owner: "self"})
	if err != nil {
		t.Fatal(err)
	}
	inProg, err = store.Move(inProg.ID, inProg.Revision, InProgress)
	if err != nil {
		t.Fatal(err)
	}
	delivered, err := store.Create(Draft{Node: node, Project: project, Title: "Delivered task", Owner: "self"})
	if err != nil {
		t.Fatal(err)
	}
	delivered, err = store.Move(delivered.ID, delivered.Revision, InProgress)
	if err != nil {
		t.Fatal(err)
	}
	delivered, err = store.Deliver(delivered.ID, delivered.Revision, "Ready for owner review")
	if err != nil {
		t.Fatal(err)
	}

	// Needs-input task imported via Node work.
	child := protocol.SessionID{20}
	role := protocol.RoleReference{ID: [16]byte{21}, Revision: 1}
	_, needsItem, _, err := store.ImportNodeWorkDetailed(node, protocol.ProjectTaskWork{
		ID: protocol.RequestID{22}, Project: project, Worktree: protocol.WorktreeID{23}, Role: &role,
		Session: &child, Title: "Blocked worker", Message: "Fix deploy",
		State: protocol.ProjectTaskWorkNeedsInput, Detail: "Which region?",
		Revision: 1, CreatedAt: 1000, UpdatedAt: 1000,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Out-of-scope items (other project and other node) must be ignored.
	if _, err := store.Create(Draft{Node: node, Project: otherProject, Title: "Other project todo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(Draft{Node: otherNode, Project: project, Title: "Other node todo"}); err != nil {
		t.Fatal(err)
	}

	// Evaluate digest with now 2 hours after inProg.UpdatedAt and staleAfter = 1h.
	now := time.UnixMilli(inProg.UpdatedAt).Add(2 * time.Hour)
	digest, err := store.BuildProjectDigest(node, project, 0, 0, time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	wantCounts := LaneCounts{Todo: 2, InProgress: 2, InReview: 1, Done: 0}
	if digest.Counts != wantCounts {
		t.Fatalf("counts = %+v; want %+v", digest.Counts, wantCounts)
	}
	if len(digest.UnownedTodos) != 1 || digest.UnownedTodos[0].ID != unownedTodo.ID {
		t.Fatalf("unowned todos = %+v", digest.UnownedTodos)
	}
	if len(digest.StaleProgress) != 2 {
		t.Fatalf("stale in progress = %+v; want 2 (inProg + needsItem)", digest.StaleProgress)
	}
	if len(digest.NeedsInput) != 1 || digest.NeedsInput[0].ID != needsItem.ID {
		t.Fatalf("needs input = %+v", digest.NeedsInput)
	}
	if len(digest.InReview) != 1 || digest.InReview[0].ID != delivered.ID {
		t.Fatalf("in review = %+v", digest.InReview)
	}
	// Deliver automatically created a review inbox item for project.
	if len(digest.OpenInbox) != 1 || digest.OpenInbox[0].Item != delivered.ID {
		t.Fatalf("open inbox = %+v", digest.OpenInbox)
	}
	if !digest.HasChanges || len(digest.RecentRecords) == 0 || digest.RecordCursor == 0 {
		t.Fatalf("expected changes and records: hasChanges=%v recent=%d cursor=%d", digest.HasChanges, len(digest.RecentRecords), digest.RecordCursor)
	}
	// Records from otherProject / otherNode must not leak into RecentRecords.
	for _, rec := range digest.RecentRecords {
		item, _, _ := store.Item(rec.ItemID)
		if item.Project != project || item.Node != node {
			t.Fatalf("leaked record from out-of-scope item: %+v", item)
		}
	}

	// Clean quiet project: only Done task, no open inbox, cursor caught up => HasChanges == false.
	quietProject := protocol.ProjectID{99}
	doneTask, err := store.Create(Draft{Node: node, Project: quietProject, Title: "Finished", Owner: "self"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Move(doneTask.ID, doneTask.Revision, Done); err != nil {
		t.Fatal(err)
	}
	pos, err := store.RecordPosition()
	if err != nil {
		t.Fatal(err)
	}
	quiet, err := store.BuildProjectDigest(node, quietProject, pos, 0, time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if quiet.HasChanges || quiet.Counts.Done != 1 || len(quiet.RecentRecords) != 0 {
		t.Fatalf("quiet digest unexpectedly reported changes: %+v", quiet)
	}
	// Oversized cursor does not panic.
	if _, err := store.BuildProjectDigest(node, quietProject, pos+100, 100, time.Hour, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestProjectDigestFormatForPromptBounds(t *testing.T) {
	digest := ProjectDigest{
		Project: protocol.ProjectID{1},
		Counts:  LaneCounts{Todo: 2, InProgress: 1, InReview: 1, Done: 3},
		NeedsInput: []DigestTask{
			{ID: 1, Title: "配置数据库连接", NeedsInput: "需要确认生产环境只读副本地址"},
		},
		InReview: []DigestTask{
			{ID: 2, Title: "Implement store v2", Status: InReview, Delivery: "Added migration and unit tests"},
		},
		StaleProgress: []DigestTask{
			{ID: 3, Title: "Long running refactor", Owner: "role:eng"},
		},
		UnownedTodos: []DigestTask{
			{ID: 4, Title: "Triage bug report"},
		},
		OpenInbox: []InboxItem{
			{ID: 7, Kind: InboxDecision, Title: "Approve release window"},
		},
	}
	for i := 0; i < 120; i++ {
		digest.RecentRecords = append(digest.RecentRecords, TaskRecord{
			ItemID: uint64(i + 1),
			Kind:   RecordProgress,
			Status: InProgress,
			Text:   fmt.Sprintf("进度更新 %d: %s", i, strings.Repeat("已完成模块重构并补充回归测试 ", 4)),
		})
	}

	// Default / >8KiB cap enforces 8 KiB maximum and valid UTF-8.
	full := digest.FormatForPrompt(0)
	if len(full) > DefaultDigestMaxBytes || !utf8.ValidString(full) {
		t.Fatalf("default prompt digest len=%d validUTF8=%v; want <= %d", len(full), utf8.ValidString(full), DefaultDigestMaxBytes)
	}
	if !strings.Contains(full, "Board: todo=2 in_progress=1 in_review=1 done=3") ||
		!strings.Contains(full, "Needs input:") || !strings.Contains(full, "Open inbox:") {
		t.Fatalf("prompt digest missing expected sections:\n%s", full)
	}
	overCap := digest.FormatForPrompt(DefaultDigestMaxBytes * 4)
	if len(overCap) > DefaultDigestMaxBytes || !utf8.ValidString(overCap) {
		t.Fatalf("over-cap prompt digest exceeded 8 KiB: len=%d", len(overCap))
	}

	// Small and tiny byte caps remain <= maxBytes and valid UTF-8.
	for _, limit := range []int{256, 64, 16, 5} {
		out := digest.FormatForPrompt(limit)
		if len(out) > limit || !utf8.ValidString(out) {
			t.Fatalf("limit=%d produced len=%d validUTF8=%v: %q", limit, len(out), utf8.ValidString(out), out)
		}
	}
}
