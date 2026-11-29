package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// seedLegacyWork writes the on-disk format of an existing Work installation.
func seedLegacyWork(t *testing.T, store *Store, data storeData) {
	t.Helper()
	data.Version = 4
	if data.Items == nil {
		data.Items = []Item{}
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// A previous Work release allowed any Bot, role or team to manage a project.
// Write its on-disk fields without routing them through current draft validation.
func seedLegacyCharter(t *testing.T, store *Store, c Charter) {
	t.Helper()
	store.lock()
	defer store.unlock()
	data, err := store.load()
	if err != nil {
		t.Fatal(err)
	}
	i := data.charterIndex(c.Project)
	if i < 0 {
		data.Charters = append(data.Charters, c)
	} else {
		data.Charters[i] = c
	}
	data.recordLeadGeneration(c.Project, c.LeadGeneration)
	if err := store.save(data); err != nil {
		t.Fatal(err)
	}
}

type workMigrationFixture struct {
	roles       []protocol.RoleProfile
	puts        int
	interrupt   bool
	unavailable bool
}

func (f *workMigrationFixture) ListRoles(context.Context) ([]protocol.RoleProfile, error) {
	if f.unavailable {
		return nil, errors.New("catalog unavailable")
	}
	return slices.Clone(f.roles), nil
}

func (f *workMigrationFixture) PutRole(_ context.Context, r protocol.RoleProfile, expected uint64) (protocol.RoleProfile, error) {
	if expected != 0 || slices.ContainsFunc(f.roles, func(candidate protocol.RoleProfile) bool { return candidate.ID == r.ID || candidate.Key == r.Key }) {
		return protocol.RoleProfile{}, ErrRevisionConflict
	}
	r.Revision = 1
	f.roles = append(f.roles, r)
	f.puts++
	if f.interrupt {
		f.interrupt, f.unavailable = false, true
		return protocol.RoleProfile{}, errors.New("connection closed after write")
	}
	return r, nil
}

func (*workMigrationFixture) SessionCreationWatermark(context.Context) (uint64, error) {
	return 42, nil
}

func TestMigrateWorkResumesAfterRoleWriteAndPreservesHistory(t *testing.T) {
	store := NewStore(t.TempDir())
	bot := Bot{ID: "reviewer", Revision: 2, Name: "Reviewer", Avatar: "old-shape", Instructions: "Review changes", Visibility: protocol.ProjectVisibilityPrivate, Owner: protocol.UserID{1}, Model: &protocol.RoleModel{Provider: [16]byte{1}, Model: "review"}}
	seedLegacyWork(t, store, storeData{Bots: []Bot{bot}})
	project, session := protocol.ProjectID{8}, protocol.SessionID{9}
	seedLegacyCharter(t, store, Charter{Project: project, Lead: BotLead(bot.ID), LeadGeneration: 3, Revision: 5, Autonomy: AutonomyObserve, Goal: "Ship", Session: session, RetiredSessions: []protocol.SessionID{{7}}, Status: "In review"})
	original := protocol.DefaultRoleProfile()
	original.ID, original.Key, original.Name = MigratedBotRoleID(bot.ID), "user-reviewer", bot.Name
	host := &workMigrationFixture{roles: []protocol.RoleProfile{original}, interrupt: true}
	if err := store.MigrateWork(t.Context(), host); err == nil {
		t.Fatal("interrupted migration was marked complete")
	}
	old, found, err := store.ReadBot(bot.ID)
	if err != nil || !found || old.Migrated || old.RoleID == original.ID || old.RoleID == (protocol.RoleID{}) {
		t.Fatalf("reserved destination = %+v, %v", old, err)
	}
	if _, err := store.SaveBot(Bot{Name: "During migration"}, 0); err == nil {
		t.Fatal("incomplete migration allowed a new Work Bot")
	}
	edited := old
	edited.Name = "During migration"
	if _, err := store.SaveBot(edited, old.Revision); err == nil {
		t.Fatal("incomplete migration allowed a historical identity to be changed")
	}
	if err := store.DeleteBot(old.ID, old.Revision); err == nil {
		t.Fatal("incomplete migration allowed a historical identity to be removed")
	}
	host.unavailable = false
	if err := store.MigrateWork(t.Context(), host); err != nil {
		t.Fatal(err)
	}
	c, ok, err := store.ReadCharter(project)
	if err != nil || !ok || c.Lead != LeadBot || c.Goal != "Ship" || c.Status != "In review" || c.Autonomy != AutonomyPropose || c.Revision != 6 || c.LeadGeneration != 4 || c.LeadMinCreationOrder != 42 || c.Session != (protocol.SessionID{}) || !slices.Contains(c.RetiredSessions, session) {
		t.Fatalf("migrated settings = %+v, %v", c, err)
	}
	old, found, err = store.ReadBot(bot.ID)
	if err != nil || !found || !old.Migrated || old.Name != bot.Name || host.puts != 1 || len(host.roles) != 2 {
		t.Fatalf("migrated Bot %+v; roles %+v; error %v", old, host.roles, err)
	}
	role := host.roles[1]
	if !reflect.DeepEqual(host.roles[0], original) || role.ID != old.RoleID || role.Name != bot.Name || role.Instructions != bot.Instructions || !reflect.DeepEqual(role.Model, bot.Model) || role.ReadOnly || role.Appearance == nil || !protocol.ValidBotAvatar(role.Appearance.Icon) {
		t.Fatalf("imported role %+v; original %+v", role, host.roles[0])
	}
	host.roles[1].Name = "Edited in Settings"
	if err := store.MigrateWork(t.Context(), host); err != nil || host.roles[1].Name != "Edited in Settings" || host.puts != 1 {
		t.Fatalf("second migration put %d times, %v", host.puts, err)
	}
	projects := map[protocol.ProjectID]string{project: "Visible project"}
	history, err := store.HistoricalBotIdentities(bot.Owner, projects)
	identity := history[bot.ID]
	if err != nil || identity.Name != bot.Name || identity.Role != role.ID || !slices.Equal(identity.ProjectSessions, []protocol.SessionID{session}) {
		t.Fatalf("historical project speaker after retry %+v, %v", identity, err)
	}
	history, err = store.HistoricalBotIdentities(bot.Owner, nil)
	if err != nil || history[bot.ID].Name != bot.Name || len(history[bot.ID].ProjectSessions) != 0 {
		t.Fatalf("inaccessible project session in Bot history %+v, %v", history, err)
	}
	history, err = store.HistoricalBotIdentities(protocol.UserID{2}, projects)
	if err != nil || len(history) != 0 {
		t.Fatalf("private Bot in another user's project history %+v, %v", history, err)
	}
	if bots, err := store.ListBots(); err != nil || len(bots) != 1 || bots[0].ID != DefaultBotID {
		t.Fatalf("Work roster %+v, %v", bots, err)
	}
	if _, err := store.SaveBot(Bot{Name: "After migration"}, 0); err == nil {
		t.Fatal("retired Work Bot creation succeeded")
	}
}

func TestWorkMigrationRetriesAgainstConcurrentCharterEdit(t *testing.T) {
	store := NewStore(t.TempDir())
	project := protocol.ProjectID{5}
	first, second := Bot{ID: "first", Name: "First", Revision: 1}, Bot{ID: "second", Name: "Second", Revision: 1}
	seedLegacyWork(t, store, storeData{Bots: []Bot{first, second}})
	session := protocol.SessionID{7}
	original := Charter{Project: project, Goal: "old", Lead: BotLead(first.ID), Session: protocol.SessionID{6}, Revision: 2, LeadGeneration: 1, Autonomy: AutonomyPropose}
	seedLegacyCharter(t, store, original)
	attempts := 0
	err := store.migrateCharter(t.Context(), project, 7, func(c Charter, expected uint64) (Charter, error) {
		attempts++
		if attempts == 1 {
			original.Goal, original.Autonomy, original.Revision = "new goal", AutonomyAct, 3
			original.Lead, original.Session = BotLead(second.ID), session
			seedLegacyCharter(t, store, original)
		}
		return store.SaveCharter(c, expected)
	})
	c, _, readErr := store.ReadCharter(project)
	if err != nil || readErr != nil || attempts != 2 || c.Lead != LeadBot || c.Revision != 4 || c.Goal != "new goal" || c.Autonomy != AutonomyAct {
		t.Fatalf("attempts=%d settings=%+v errors=%v %v", attempts, c, err, readErr)
	}
	history, err := store.HistoricalBotIdentities(protocol.UserID{1}, map[protocol.ProjectID]string{project: "Visible project"})
	if err != nil || len(history[first.ID].ProjectSessions) != 0 || !slices.Equal(history[second.ID].ProjectSessions, []protocol.SessionID{session}) {
		t.Fatalf("attributed a stale project manager after conflict: %+v, %v", history, err)
	}
}

type rejectingMigrationModel struct {
	workMigrationFixture
	failure  error
	always   bool
	attempts int
}

func (h *rejectingMigrationModel) PutRole(ctx context.Context, role protocol.RoleProfile, expected uint64) (protocol.RoleProfile, error) {
	h.attempts++
	if role.Model != nil || h.always {
		return protocol.RoleProfile{}, h.failure
	}
	return h.workMigrationFixture.PutRole(ctx, role, expected)
}

func TestMigrateWorkFallsBackOnlyForUnavailableRoleModel(t *testing.T) {
	for _, tc := range []struct {
		name     string
		failure  error
		fallback bool
		always   bool
		attempts int
	}{
		{"removed model", &protocol.Fault{Code: protocol.ErrorCodeNotConfigured, Message: "role model is unavailable"}, true, false, 2},
		{"unavailable effort", &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "role reasoning effort is unavailable"}, true, false, 2},
		{"unsupported model choice", &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "reasoning choice is not configured for this model"}, true, false, 2},
		{"invalid role", &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "role key, name or turn limit is invalid"}, false, true, 2},
		{"write failure", errors.New("storage unavailable"), false, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := NewStore(t.TempDir())
			bot := Bot{ID: "review", Name: "Reviewer", Revision: 1, Owner: protocol.UserID{1}, Visibility: protocol.ProjectVisibilityPrivate, Model: &protocol.RoleModel{Provider: [16]byte{1}, Model: "retired-model"}}
			seedLegacyWork(t, store, storeData{Bots: []Bot{bot}})
			host := &rejectingMigrationModel{failure: tc.failure, always: tc.always}
			err := store.MigrateWork(t.Context(), host)
			data, readErr := store.load()
			if readErr != nil {
				t.Fatal(readErr)
			}
			if tc.fallback {
				if err != nil || host.attempts != tc.attempts || len(host.roles) != 1 || host.roles[0].Model != nil || data.WorkMigration != workMigrationVersion || !data.Bots[0].Migrated {
					t.Fatalf("migration = %v, attempts = %d, roles = %+v, version = %d", err, host.attempts, host.roles, data.WorkMigration)
				}
			} else if !errors.Is(err, tc.failure) || host.attempts != tc.attempts || len(host.roles) != 0 || data.WorkMigration != 0 || data.Bots[0].Migrated {
				t.Fatalf("write error = %v, attempts = %d, version = %d", err, host.attempts, data.WorkMigration)
			}
		})
	}
}

func TestWorkMigrationPersistsObservedCharterWithCurrentLead(t *testing.T) {
	for _, version := range []uint64{0, 1} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			store := NewStore(t.TempDir())
			charter := Charter{Project: protocol.ProjectID{3}, Revision: 4, Lead: LeadBot, Autonomy: AutonomyObserve, Goal: "Keep settings", Session: protocol.SessionID{9}}
			seedLegacyWork(t, store, storeData{WorkMigration: version, Charters: []Charter{charter}})
			host := &workMigrationFixture{}
			for range 2 {
				if err := store.MigrateWork(t.Context(), host); err != nil {
					t.Fatal(err)
				}
			}
			raw, err := os.ReadFile(store.path)
			if err != nil {
				t.Fatal(err)
			}
			var saved storeData
			if err := json.Unmarshal(raw, &saved); err != nil {
				t.Fatal(err)
			}
			if saved.WorkMigration != workMigrationVersion || len(saved.Charters) != 1 {
				t.Fatalf("invalid migrated data: %+v", saved)
			}
			got := saved.Charters[0]
			if got.Autonomy != AutonomyPropose || got.Revision != 5 || got.Goal != charter.Goal || got.Session != charter.Session {
				t.Fatalf("stored charter after migration: %+v", got)
			}
		})
	}
}
