package assistant

import (
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestBotVisibilityDefaultsOwnershipAndAccess(t *testing.T) {
	store := NewStore(t.TempDir())
	alice, bob := protocol.UserID{1}, protocol.UserID{2}

	shared, err := store.SaveBot(Bot{Name: "Shared", Owner: alice}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if shared.Visibility != protocol.ProjectVisibilityShared || shared.Owner != alice {
		t.Fatalf("new bot = %+v, want shared and owned by alice", shared)
	}
	private, err := store.SaveBot(Bot{Name: "Mine", Owner: alice, Visibility: protocol.ProjectVisibilityPrivate}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !private.VisibleTo(alice) || private.VisibleTo(bob) || !shared.VisibleTo(bob) {
		t.Fatal("private bots must be visible only to their owner; shared bots to everyone")
	}
	if !private.EditableBy(alice, false) || private.EditableBy(bob, false) || !private.EditableBy(bob, true) {
		t.Fatal("bots are editable by their owner or the local user")
	}

	// The owner never changes on update.
	moved := private
	moved.Owner = bob
	if _, err := store.SaveBot(moved, private.Revision); err == nil {
		t.Fatal("changing a bot's owner was accepted")
	}

	// Only an owned bot can be private; the built-in one never is.
	if _, err := store.SaveBot(Bot{Name: "Orphan", Visibility: protocol.ProjectVisibilityPrivate}, 0); err == nil {
		t.Fatal("an unowned private bot was accepted")
	}
	if _, err := store.SaveBot(Bot{ID: DefaultBotID, Owner: alice, Visibility: protocol.ProjectVisibilityPrivate}, 0); err == nil {
		t.Fatal("the built-in bot was made private")
	}
	builtIn, err := store.SaveBot(Bot{ID: DefaultBotID, Owner: alice}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if builtIn.Owner != (protocol.UserID{}) || builtIn.Visibility != protocol.ProjectVisibilityShared {
		t.Fatalf("built-in bot = %+v, want shared without owner", builtIn)
	}
	if _, err := store.SaveBot(Bot{Name: "Odd", Owner: alice, Visibility: "team"}, 0); err == nil {
		t.Fatal("an unknown visibility was accepted")
	}
}

func TestStoredBotsWithoutVisibilityReadAsShared(t *testing.T) {
	store := NewStore(t.TempDir())
	if _, err := store.SaveBot(Bot{Name: "Legacy"}, 0); err != nil {
		t.Fatal(err)
	}
	bots, err := store.ListBots()
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bots {
		if b.Visibility != protocol.ProjectVisibilityShared || !b.VisibleTo(protocol.UserID{9}) {
			t.Fatalf("bot %q = %+v, want shared", b.ID, b)
		}
	}
}

func TestCharterExecutorModelIsNormalizedAndPersisted(t *testing.T) {
	store := NewStore(t.TempDir())
	project := protocol.ProjectID{7}
	provider := protocol.RoleModel{}.Provider
	provider[0] = 3
	model := &protocol.RoleModel{Provider: provider, Model: " fast "}

	saved, err := store.SaveCharter(Charter{Project: project, Lead: LeadBot, ExecutorModel: model}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if saved.ExecutorModel == nil || saved.ExecutorModel.Model != "fast" || saved.ExecutorModel.Provider != provider {
		t.Fatalf("executor model = %+v", saved.ExecutorModel)
	}
	model.Model = "mutated"
	read, _, err := store.ReadCharter(project)
	if err != nil || read.ExecutorModel == nil || read.ExecutorModel.Model != "fast" {
		t.Fatalf("persisted executor model = %+v, %v", read.ExecutorModel, err)
	}

	// An empty provider or model clears the selection.
	cleared, err := store.SaveCharter(Charter{Project: project, Lead: LeadBot, ExecutorModel: &protocol.RoleModel{Provider: provider}}, read.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if cleared.ExecutorModel != nil {
		t.Fatalf("empty executor model kept: %+v", cleared.ExecutorModel)
	}
}
