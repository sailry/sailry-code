package assistant

import (
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestHistoricalBotVisibilityAndOwnership(t *testing.T) {
	store := NewStore(t.TempDir())
	alice, bob := protocol.UserID{1}, protocol.UserID{2}
	seedLegacyWork(t, store, storeData{Bots: []Bot{
		{ID: "shared", Revision: 1, Name: "Shared", Owner: alice},
		{ID: "mine", Revision: 2, Name: "Mine", Owner: alice, Visibility: protocol.ProjectVisibilityPrivate},
		{ID: DefaultBotID, Revision: 1, Owner: alice},
	}})
	shared, found, err := store.ReadBot("shared")
	if err != nil || !found || shared.Visibility != protocol.ProjectVisibilityShared || shared.Owner != alice || !shared.VisibleTo(bob) {
		t.Fatalf("historical shared Bot %+v, %v", shared, err)
	}
	private, found, err := store.ReadBot("mine")
	if err != nil || !found || !private.VisibleTo(alice) || private.VisibleTo(bob) {
		t.Fatalf("historical private Bot %+v, %v", private, err)
	}
	builtIn, found, err := store.ReadBot(DefaultBotID)
	if err != nil || !found || builtIn.Owner != (protocol.UserID{}) || builtIn.Visibility != protocol.ProjectVisibilityShared {
		t.Fatalf("built-in Bot %+v, %v", builtIn, err)
	}
	for _, bot := range []Bot{
		{Name: "Orphan", Visibility: protocol.ProjectVisibilityPrivate},
		{ID: DefaultBotID, Owner: alice, Visibility: protocol.ProjectVisibilityPrivate},
		{Name: "Odd", Owner: alice, Visibility: "team"},
	} {
		if _, err := normalizeBot(bot); err == nil {
			t.Fatalf("accepted invalid historical Bot %+v", bot)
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
