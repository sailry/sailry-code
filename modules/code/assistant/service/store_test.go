package assistant

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestStorePersistsItems(t *testing.T) {
	profile := t.TempDir()
	store := NewStore(profile)
	draft := Draft{
		Title: "Investigate local changes", Target: "src/main.go",
		Node: protocol.NodeID{1}, Project: protocol.ProjectID{2}, Session: protocol.SessionID{3},
	}
	item, err := store.Create(draft)
	if err != nil {
		t.Fatal(err)
	}
	if item.CreatedAt <= 0 {
		t.Fatalf("manual creation time = %d; want a timestamp", item.CreatedAt)
	}
	want := Item{
		ID: 1, Revision: 1, Title: draft.Title, Status: Todo,
		Node: draft.Node, Project: draft.Project, Session: draft.Session, Target: draft.Target,
		CreatedAt: item.CreatedAt, UpdatedAt: item.CreatedAt,
	}
	if item != want {
		t.Fatalf("created item = %+v; want %+v", item, want)
	}

	store = NewStore(profile)
	assertItems(t, store, want)
	item, err = store.Link(item.ID, item.Revision, protocol.SessionID{4})
	if err != nil {
		t.Fatal(err)
	}
	want.Session = protocol.SessionID{4}
	want.UpdatedAt = item.UpdatedAt
	want.Revision++
	if item != want {
		t.Fatalf("linked item = %+v; want %+v", item, want)
	}
	item, err = store.Move(item.ID, item.Revision, Done)
	if err != nil {
		t.Fatal(err)
	}
	want.Status = Done
	want.UpdatedAt = item.UpdatedAt
	want.Revision++
	if item != want {
		t.Fatalf("moved item = %+v; want %+v", item, want)
	}

	store = NewStore(profile)
	assertItems(t, store, want)
	second, err := store.Create(Draft{Title: "Follow up"})
	if err != nil {
		t.Fatal(err)
	}
	wantSecond := Item{ID: 2, Revision: 1, Title: "Follow up", Status: Todo, CreatedAt: second.CreatedAt, UpdatedAt: second.CreatedAt}
	if second != wantSecond {
		t.Fatalf("second item = %+v; want %+v", second, wantSecond)
	}
	assertItems(t, NewStore(profile), want, wantSecond)
}

func TestStoreAddsInReviewWithoutMigratingLegacyStatuses(t *testing.T) {
	profile := t.TempDir()
	path := filepath.Join(profile, storeFilename)
	const legacy = `{"version":1,"items":[
		{"id":1,"revision":1,"title":"First","status":"todo","target":""},
		{"id":2,"revision":2,"title":"Second","status":"in_progress","target":"docs"},
		{"id":3,"revision":3,"title":"Third","status":"done","target":""}
	]}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	store := NewStore(profile)
	first := Item{ID: 1, Revision: 1, Title: "First", Status: Todo}
	second := Item{ID: 2, Revision: 2, Title: "Second", Status: InProgress, Target: "docs"}
	third := Item{ID: 3, Revision: 3, Title: "Third", Status: Done}
	assertItems(t, store, first, second, third)
	if got, err := os.ReadFile(path); err != nil || string(got) != legacy {
		t.Fatalf("reading a v1 store changed it: %q, %v", got, err)
	}

	moved, err := store.Move(second.ID, second.Revision, InReview)
	if err != nil {
		t.Fatal(err)
	}
	second.Status, second.UpdatedAt = InReview, moved.UpdatedAt
	second.Revision++
	if moved != second {
		t.Fatalf("moved item = %+v; want %+v", moved, second)
	}
	assertItems(t, NewStore(profile), first, second, third)
}

func TestCommandCenterReadsLegacyAcceptanceCriteriaAfterSave(t *testing.T) {
	text := strings.Repeat("a", 715) + "\n\nSecond line"
	raw, err := json.Marshal(text)
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"version":6,"items":[{"id":1,"revision":1,"title":"Task","status":"todo","acceptance_criteria":%[1]s}],
		"minutes":[{"id":1,"session":"00000000-0000-0000-0000-000000000001","state":"confirmed","title":"Title","summary":"Summary",
		"todos":[{"id":1,"title":"Follow up","acceptance_criteria":%[1]s}]}],"next_minutes_id":2}`, raw)
	profile := t.TempDir()
	path := filepath.Join(profile, storeFilename)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	check := func(store *Store) {
		t.Helper()
		state, err := store.ReadCommandCenterState(time.Now())
		if err != nil || len(state.Items) == 0 {
			t.Fatalf("could not load legacy board: %v", err)
		}
		loaded, err := store.load()
		if err != nil || len(loaded.Minutes) != 1 || len(loaded.Minutes[0].Todos) != 1 {
			t.Fatalf("could not load historical meeting minutes: %+v, err=%v", loaded.Minutes, err)
		}
		if string(state.Items[0].AcceptanceCriteria) != text || string(loaded.Minutes[0].Todos[0].AcceptanceCriteria) != text {
			t.Fatal("legacy criteria were changed")
		}
	}
	store := NewStore(profile)
	check(store)
	if _, err := store.Create(Draft{Title: "Another task"}); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// A different path forces a disk read past the shared store cache.
	reopened := t.TempDir()
	if err := os.WriteFile(filepath.Join(reopened, storeFilename), saved, 0o600); err != nil {
		t.Fatal(err)
	}
	check(NewStore(reopened))
}

func TestCriteriaReadsLegacyTextAndArraySnapshots(t *testing.T) {
	lines := []string{strings.Repeat("x", 715), "", "Second criterion"}
	want := strings.Join(lines, "\n")
	for _, stored := range []any{want, lines} {
		data, err := json.Marshal(stored)
		if err != nil {
			t.Fatal(err)
		}
		var criteria Criteria
		if err := json.Unmarshal(data, &criteria); err != nil || string(criteria) != want {
			t.Fatalf("could not read %T criteria: %v", stored, err)
		}
		encoded, err := json.Marshal(criteria)
		if err != nil {
			t.Fatal(err)
		}
		var saved []string
		if err := json.Unmarshal(encoded, &saved); err != nil || !slices.Equal(saved, lines) {
			t.Fatalf("saved criteria changed: %v", err)
		}
	}
}

func TestStoreRejectsStaleRevision(t *testing.T) {
	profile := t.TempDir()
	store, other := NewStore(profile), NewStore(profile)
	item, err := store.Create(Draft{Title: "Work item", Node: protocol.NodeID{1}, Owner: "self"})
	if err != nil {
		t.Fatal(err)
	}
	moved, err := other.Move(item.ID, item.Revision, InProgress)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Move(item.ID, item.Revision, Done); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale move error = %v; want revision conflict", err)
	}
	if _, err := store.Link(item.ID, item.Revision, protocol.SessionID{2}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale link error = %v; want revision conflict", err)
	}
	assertItems(t, store, moved)
}

func TestStoreIsolatesProfiles(t *testing.T) {
	firstProfile, secondProfile := t.TempDir(), t.TempDir()
	first, second := NewStore(firstProfile), NewStore(secondProfile)
	original, err := first.Create(Draft{Title: "First profile"})
	if err != nil {
		t.Fatal(err)
	}
	assertItems(t, second)
	isolated, err := second.Create(Draft{Title: "Second profile"})
	if err != nil {
		t.Fatal(err)
	}
	if isolated.ID != original.ID {
		t.Fatalf("second profile starts at ID %d; want %d", isolated.ID, original.ID)
	}
	assertItems(t, NewStore(firstProfile), original)
	assertItems(t, NewStore(secondProfile), isolated)
}

func TestStoreRejectsUnknownFormatWithoutOverwriting(t *testing.T) {
	for _, tc := range []struct{ name, data string }{
		{"version", `{"version":999,"items":[]}`},
		{"version zero", `{"version":0,"items":[]}`},
		{"unknown field", `{"version":1,"items":[],"future":true}`},
		{"missing items", `{"version":1}`},
		{"truncated", `{"version":1,"items":[`},
		{"trailing value", `{"version":1,"items":[]} {}`},
		{"invalid status", `{"version":1,"items":[{"id":1,"revision":1,"title":"Item","status":"other"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := t.TempDir()
			path := filepath.Join(profile, storeFilename)
			if err := os.WriteFile(path, []byte(tc.data), 0o600); err != nil {
				t.Fatal(err)
			}
			store := NewStore(profile)
			if _, err := store.List(); err == nil {
				t.Fatal("listed an unsupported store")
			}
			if _, err := store.Create(Draft{Title: "New item"}); err == nil {
				t.Fatal("created an item in an unsupported store")
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.data {
				t.Fatalf("unsupported store was changed: %q", got)
			}
		})
	}
}

func TestStoreRejectsInvalidInput(t *testing.T) {
	store := NewStore(t.TempDir())
	if _, err := store.Create(Draft{Title: " \t\n"}); err == nil {
		t.Fatal("accepted a blank title")
	}
	item, err := store.Create(Draft{Title: "Valid item"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Move(item.ID, item.Revision, Status("other")); err == nil {
		t.Fatal("accepted an invalid status")
	}
	if _, err := store.Link(item.ID, item.Revision, protocol.SessionID{}); err == nil {
		t.Fatal("accepted an empty session ID")
	}
	if _, err := store.Link(0, item.Revision, protocol.SessionID{1}); err == nil {
		t.Fatal("accepted an empty item ID")
	}
	assertItems(t, store, item)
}

func TestStoreRequiresProfile(t *testing.T) {
	store := NewStore("")
	if _, err := store.List(); err == nil {
		t.Fatal("listed items without a profile")
	}
	if _, err := store.Create(Draft{Title: "Work item"}); err == nil {
		t.Fatal("created an item without a profile")
	}
	if _, err := store.Move(1, 1, Done); err == nil {
		t.Fatal("moved an item without a profile")
	}
	if _, err := store.Link(1, 1, protocol.SessionID{1}); err == nil {
		t.Fatal("linked an item without a profile")
	}
}

func TestStoreMigratesV1ToV2Losslessly(t *testing.T) {
	profile := t.TempDir()
	path := filepath.Join(profile, storeFilename)
	node := protocol.NodeID{1}
	project := protocol.ProjectID{2}
	session := protocol.SessionID{3}
	teamID := protocol.TeamID{4}

	v1 := storeData{
		Version: 1,
		Items: []Item{
			{
				ID: 1, Revision: 2, CreatedAt: 100, UpdatedAt: 200,
				Title: "Legacy task", Status: InProgress, Node: node, Project: project,
				Session: session, Owner: "self", Description: "Keep me",
			},
		},
		Bindings: []Binding{
			{Scope: Scope{Node: node, Project: project, Target: "bot"}, Session: session, Ready: true},
		},
		Groups: []Group{
			{
				ID:      GroupID("0123456789abcdef0123456789abcdef"),
				Name:    "Core",
				Members: []GroupMember{{Kind: GroupMemberTeam, ID: teamID.String()}},
			},
		},
		Records: []TaskRecord{
			{ItemID: 1, Revision: 1, At: 100, Kind: RecordCreated, Owner: "self", Status: Todo},
			{ItemID: 1, Revision: 2, At: 200, Kind: RecordMoved, Owner: "self", PreviousStatus: Todo, Status: InProgress},
		},
	}
	rawV1, err := json.Marshal(v1)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, rawV1, 0o600); err != nil {
		t.Fatal(err)
	}

	store := NewStore(profile)
	items, bindings, groups, charters, reports, inbox, err := store.ReadCommandCenter()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(items, v1.Items) {
		t.Fatalf("items = %+v; want %+v", items, v1.Items)
	}
	if len(bindings) != 1 || bindings[0].Scope != v1.Bindings[0].Scope || bindings[0].Session != session || !bindings[0].Ready {
		t.Fatalf("bindings = %+v; want %+v", bindings, v1.Bindings)
	}
	if len(groups) != 1 || groups[0].ID != v1.Groups[0].ID || groups[0].Name != "Core" || !slices.Equal(groups[0].Members, v1.Groups[0].Members) {
		t.Fatalf("groups = %+v; want %+v", groups, v1.Groups)
	}
	if len(charters) != 0 || len(reports) != 0 || len(inbox) != 0 {
		t.Fatalf("expected empty v2 slices on v1 load: charters=%d reports=%d inbox=%d", len(charters), len(reports), len(inbox))
	}
	history, err := store.History(1)
	if err != nil || !slices.Equal(history, v1.Records) {
		t.Fatalf("history = %+v, %v; want %+v", history, err, v1.Records)
	}
	pos, err := store.RecordPosition()
	if err != nil || pos != 2 {
		t.Fatalf("record position = %d, %v; want 2", pos, err)
	}
	// Read-only calls must NOT modify the v1 file on disk.
	onDisk, err := os.ReadFile(path)
	if err != nil || string(onDisk) != string(rawV1) {
		t.Fatalf("read-only access modified v1 store on disk")
	}

	// Next write upgrades persisted file to v2 while preserving all v1 data.
	charter, err := store.SaveCharter(Charter{Project: project, Lead: LeadBot, Goal: "Ship v2"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var header struct {
		Version int `json:"version"`
	}
	upgraded, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(upgraded, &header); err != nil || header.Version != storeVersion {
		t.Fatalf("persisted version = %d (err=%v); want %d", header.Version, err, storeVersion)
	}

	reloaded := NewStore(profile)
	rItems, rBindings, rGroups, rCharters, rReports, rInbox, err := reloaded.ReadCommandCenter()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rItems, v1.Items) || len(rBindings) != 1 || len(rGroups) != 1 {
		t.Fatalf("v1 data lost after upgrade: items=%+v bindings=%+v groups=%+v", rItems, rBindings, rGroups)
	}
	if len(rCharters) != 1 || rCharters[0].Project != charter.Project || rCharters[0].Goal != "Ship v2" || len(rReports) != 0 || len(rInbox) != 0 {
		t.Fatalf("v2 data mismatch after reload: charters=%+v reports=%+v inbox=%+v", rCharters, rReports, rInbox)
	}
	rHistory, err := reloaded.History(1)
	if err != nil || !slices.Equal(rHistory, v1.Records) {
		t.Fatalf("task history lost after upgrade: %+v, %v", rHistory, err)
	}
}

func assertItems(t *testing.T, store *Store, want ...Item) {
	t.Helper()
	got, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("items = %+v; want %+v", got, want)
	}
}
