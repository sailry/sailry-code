package assistant

import (
	"errors"
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestBotsLifecycle(t *testing.T) {
	store := NewStore(t.TempDir())
	bots, err := store.ListBots()
	if err != nil || len(bots) != 1 || bots[0].ID != DefaultBotID || bots[0].Revision != 0 {
		t.Fatalf("a new store lists %+v, %v; want the built-in bot alone", bots, err)
	}

	created, err := store.SaveBot(Bot{Name: "  Frontend lead  ", Instructions: "Prefer small PRs."}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.Name != "Frontend lead" || created.Revision != 1 {
		t.Fatalf("created %+v", created)
	}
	if _, err := store.SaveBot(Bot{}, 0); err == nil {
		t.Fatal("a bot without a name was saved")
	}
	created.Name = "Web lead"
	if _, err := store.SaveBot(created, 0); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale save err = %v", err)
	}
	updated, err := store.SaveBot(created, 1)
	if err != nil || updated.Revision != 2 || updated.Name != "Web lead" {
		t.Fatalf("update = %+v, %v", updated, err)
	}

	// The built-in bot is edited in place and listed first.
	def, err := store.SaveBot(Bot{ID: DefaultBotID, Instructions: "Be brief."}, 0)
	if err != nil || def.Revision != 1 {
		t.Fatalf("default edit = %+v, %v", def, err)
	}
	bots, _ = store.ListBots()
	if len(bots) != 2 || bots[0].ID != DefaultBotID || bots[0].Instructions != "Be brief." || bots[1].ID != created.ID {
		t.Fatalf("bots = %+v", bots)
	}
	if err := store.DeleteBot(DefaultBotID, 1); err == nil {
		t.Fatal("the built-in bot was deleted")
	}

	// A bot that leads a project is not deleted until the project moves on.
	project := protocol.ProjectID{1}
	if _, err := store.SaveCharter(Charter{Project: project, Lead: BotLead(created.ID)}, 0); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteBot(created.ID, 2); !errors.Is(err, ErrBotLeadsProjects) {
		t.Fatalf("delete of a leading bot err = %v", err)
	}
	charter, _, _ := store.ReadCharter(project)
	charter.Lead = LeadBot
	if _, err := store.SaveCharter(charter, charter.Revision); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteBot(created.ID, 2); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := store.ReadBot(created.ID); ok {
		t.Fatal("the deleted bot is still readable")
	}
}

func TestLeadBotID(t *testing.T) {
	for lead, want := range map[string]string{"bot": DefaultBotID, "bot:abc": "abc", "team:x": "", "role:y": "", "bot:": "", "bot:a:b": ""} {
		got, ok := LeadBotID(lead)
		if got != want || ok != (want != "") {
			t.Errorf("LeadBotID(%q) = %q, %v", lead, got, ok)
		}
	}
	if BotLead(DefaultBotID) != LeadBot || BotLead("abc") != "bot:abc" {
		t.Fatal("BotLead does not round-trip")
	}
	for _, lead := range []string{"bot", "bot:abc", "team:x", "role:y"} {
		if !ValidLead(lead) {
			t.Errorf("ValidLead(%q) = false", lead)
		}
	}
}

func TestMigrateLegacyLead(t *testing.T) {
	store := NewStore(t.TempDir())
	project := protocol.ProjectID{2}
	created, err := store.SaveCharter(Charter{Project: project, Lead: "role:maya"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.BindCharterSession(project, protocol.SessionID{9}); err != nil {
		t.Fatal(err)
	}
	migrated, ok, err := store.MigrateLegacyLead(project, "role:maya", Bot{Name: "Maya Chen"}, 42)
	if err != nil || !ok {
		t.Fatalf("migrate = %v, %v", ok, err)
	}
	id, isBot := LeadBotID(migrated.Lead)
	if !isBot || id == DefaultBotID {
		t.Fatalf("lead after migration = %q", migrated.Lead)
	}
	bot, found, _ := store.ReadBot(id)
	if !found || bot.Name != "Maya Chen" {
		t.Fatalf("migrated bot = %+v, %v", bot, found)
	}
	if migrated.Session != (protocol.SessionID{}) || migrated.LeadGeneration <= created.LeadGeneration ||
		migrated.LeadMinCreationOrder != 42 || len(migrated.RetiredSessions) != 1 {
		t.Fatalf("the old lead session was not retired: %+v", migrated)
	}
	// Running again finds no legacy lead and creates no second bot.
	if _, ok, err := store.MigrateLegacyLead(project, "role:maya", Bot{Name: "Maya Chen"}, 42); ok || err != nil {
		t.Fatalf("second migrate = %v, %v", ok, err)
	}
	if bots, _ := store.ListBots(); len(bots) != 2 {
		t.Fatalf("bots after a repeated migration = %d", len(bots))
	}
}
