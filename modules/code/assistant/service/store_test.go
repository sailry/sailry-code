package assistant

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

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
		{"version", `{"version":2,"items":[]}`},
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
