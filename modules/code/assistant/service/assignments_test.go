package assistant

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestImportAssignmentsPreservesBoardOnReplay(t *testing.T) {
	profile := t.TempDir()
	store := NewStore(profile)
	a := Assignment{Node: protocol.NodeID{1}, Project: protocol.ProjectID{2}, Session: protocol.SessionID{3}, Child: protocol.SessionID{4}, Title: "  Review  ", Target: "reviewer", CreatedAt: 1_690_000_000_123}
	manual, err := store.Create(Draft{Title: "Manual follow-up", Node: a.Node, Session: a.Child})
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := os.ReadFile(store.path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(legacy, []byte(`"assignment"`)) {
		t.Fatalf("manual card unexpectedly encoded an assignment: %s", legacy)
	}
	binding := Binding{Scope: Scope{Node: a.Node, Project: a.Project, Target: a.Target}, Session: a.Session, Ready: true}
	if err := store.SaveBinding(Binding{Scope: binding.Scope}, binding); err != nil {
		t.Fatal(err)
	}
	other := a
	other.Node = protocol.NodeID{5}
	replay := a
	replay.CreatedAt += 1_000
	replay.Session, replay.Project, replay.Title, replay.Target = protocol.SessionID{6}, protocol.ProjectID{}, "Later title", "other"
	if err := store.ImportAssignments([]Assignment{a, replay, other}); err != nil {
		t.Fatal(err)
	}
	first := Item{ID: 2, Revision: 1, Title: "Review", Target: a.Target, Status: Todo, Node: a.Node, Project: a.Project, Session: a.Session, Assignment: a.Child, CreatedAt: a.CreatedAt, UpdatedAt: a.CreatedAt}
	second := first
	second.ID, second.Node = 3, other.Node
	assertItems(t, NewStore(profile), manual, first, second)
	moved, err := store.Move(first.ID, first.Revision, InReview)
	if err != nil {
		t.Fatal(err)
	}
	if moved.UpdatedAt <= first.UpdatedAt {
		t.Fatalf("move time = %d; want later than dispatch at %d", moved.UpdatedAt, first.UpdatedAt)
	}
	first.Status, first.Revision, first.UpdatedAt = InReview, 2, moved.UpdatedAt
	if _, err := store.Link(first.ID, first.Revision, a.Child); err == nil {
		t.Fatal("rebound a delegated item to its child")
	}
	before, err := os.Stat(store.path)
	if err != nil {
		t.Fatal(err)
	}
	if linked, err := store.Link(first.ID, first.Revision, a.Session); err != nil || linked != first {
		t.Fatalf("linking the original parent = %+v, %v; want %+v", linked, err, first)
	}
	if err := NewStore(profile).ImportAssignments([]Assignment{other, replay, a}); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(store.path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Fatal("replaying existing assignments replaced the store file")
	}
	assertItems(t, store, manual, first, second)
	_, bindings, err := store.Read()
	if err != nil || len(bindings) != 1 || bindings[0] != binding {
		t.Fatalf("bindings after import = %+v, %v; want %+v", bindings, err, binding)
	}
}

func TestImportAssignmentsIsAtomic(t *testing.T) {
	if err := NewStore("").ImportAssignments(nil); err != nil {
		t.Fatalf("empty import accessed the store: %v", err)
	}
	profile := t.TempDir()
	path := filepath.Join(profile, storeFilename)
	const legacy = `{"version":1,"items":[{"id":1,"revision":4,"title":"Old card","status":"done","target":""}]}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	store := NewStore(profile)
	good := Assignment{Node: protocol.NodeID{1}, Session: protocol.SessionID{2}, Child: protocol.SessionID{3}, Title: "Accepted"}
	for _, tc := range []struct {
		name       string
		invalidate func(*Assignment)
	}{
		{"missing node", func(a *Assignment) { a.Node = protocol.NodeID{} }},
		{"missing parent", func(a *Assignment) { a.Session = protocol.SessionID{} }},
		{"missing child", func(a *Assignment) { a.Child = protocol.SessionID{} }},
		{"child is parent", func(a *Assignment) { a.Session = a.Child }},
		{"blank title", func(a *Assignment) { a.Title = "  " }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := good
			bad.Child = protocol.SessionID{4}
			tc.invalidate(&bad)
			if err := store.ImportAssignments([]Assignment{good, bad}); err == nil {
				t.Fatal("accepted an invalid batch")
			}
			got, err := os.ReadFile(path)
			if err != nil || string(got) != legacy {
				t.Fatalf("store after failed import = %q, %v; want original v1 bytes", got, err)
			}
		})
	}
	if err := store.ImportAssignments([]Assignment{good}); err != nil {
		t.Fatal(err)
	}
	old := Item{ID: 1, Revision: 4, Title: "Old card", Status: Done}
	imported := Item{ID: 2, Revision: 1, Title: good.Title, Status: Todo, Node: good.Node, Session: good.Session, Assignment: good.Child}
	assertItems(t, NewStore(profile), old, imported)
	encoded, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte(`"created_at"`)) || bytes.Contains(encoded, []byte(`"updated_at"`)) {
		t.Fatalf("encoded unknown timestamps: %s", encoded)
	}
	if same, err := store.Move(old.ID, old.Revision, old.Status); err != nil || same != old {
		t.Fatalf("no-op move = %+v, %v; want %+v", same, err, old)
	}
	linked, err := store.Link(old.ID, old.Revision, good.Session)
	if err != nil {
		t.Fatal(err)
	}
	if linked.UpdatedAt <= 0 {
		t.Fatalf("link time = %d; want a timestamp", linked.UpdatedAt)
	}
	old.Revision++
	old.Session, old.UpdatedAt = good.Session, linked.UpdatedAt
	assertItems(t, NewStore(profile), old, imported)
}

func TestStoreRejectsDuplicatePersistedAssignment(t *testing.T) {
	store := NewStore(t.TempDir())
	first := Item{ID: 1, Revision: 1, Title: "First", Status: Todo, Node: protocol.NodeID{1}, Session: protocol.SessionID{2}, Assignment: protocol.SessionID{3}}
	second := first
	second.ID, second.Session = 2, protocol.SessionID{4}
	original, err := json.Marshal(storeData{Version: storeVersion, Items: []Item{first, second}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.List(); err == nil {
		t.Fatal("listed a store with a duplicate assignment identity")
	}
	if _, err := store.Create(Draft{Title: "Another card"}); err == nil {
		t.Fatal("added an item to a store with a duplicate assignment identity")
	}
	got, err := os.ReadFile(store.path)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatalf("store changed after duplicate assignment error: %s, %v", got, err)
	}
}
