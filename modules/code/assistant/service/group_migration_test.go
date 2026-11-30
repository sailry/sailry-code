package assistant

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type groupMigrationFixture struct {
	teams         []protocol.TeamProfile
	puts          int
	conflictOnce  bool
	rejectModels  bool
	rejectForever bool
}

func (f *groupMigrationFixture) ListTeams(context.Context) ([]protocol.TeamProfile, error) {
	return slices.Clone(f.teams), nil
}

func (f *groupMigrationFixture) PutTeam(_ context.Context, team protocol.TeamProfile, expected uint64) (protocol.TeamProfile, error) {
	if f.conflictOnce {
		f.conflictOnce = false
		return protocol.TeamProfile{}, &protocol.Fault{Code: protocol.ErrorCodeRevisionConflict, Message: "conflict"}
	}
	if f.rejectModels && (team.Model != nil || len(team.MemberModels) > 0) {
		return protocol.TeamProfile{}, &protocol.Fault{Code: protocol.ErrorCodeNotConfigured, Message: "role model is unavailable"}
	}
	if f.rejectForever {
		return protocol.TeamProfile{}, errors.New("write failed")
	}
	for i := range f.teams {
		if f.teams[i].ID != team.ID {
			continue
		}
		if f.teams[i].Revision != expected {
			return protocol.TeamProfile{}, &protocol.Fault{Code: protocol.ErrorCodeRevisionConflict, Message: "revision mismatch"}
		}
		team.Revision++
		f.teams[i] = team
		f.puts++
		return team, nil
	}
	return protocol.TeamProfile{}, &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: "missing"}
}

func TestMigrateGroupsSingleMultiEmptyAndIdempotent(t *testing.T) {
	s := NewStore(t.TempDir())
	seedLegacyWork(t, s, storeData{WorkMigration: workMigrationVersion})

	r1, r2 := protocol.NewRoleID(), protocol.NewRoleID()
	single := protocol.DefaultTeamProfile()
	single.ID, single.Revision, single.Key, single.Name = protocol.NewTeamID(), 3, "solo", "Solo"
	single.Members = []protocol.RoleID{r1}
	model := protocol.RoleModel{Model: "gpt-5"}
	model.Provider[0] = 1
	single.Model = &model

	multi := protocol.DefaultTeamProfile()
	multi.ID, multi.Revision, multi.Key, multi.Name = protocol.NewTeamID(), 1, "multi", "Multi"
	multi.Members = []protocol.RoleID{r1, r2}

	empty := protocol.DefaultTeamProfile()
	empty.ID, empty.Revision, empty.Key, empty.Name = protocol.NewTeamID(), 1, "empty", "Empty"

	host := &groupMigrationFixture{teams: []protocol.TeamProfile{single, multi, empty}}
	if err := s.MigrateGroups(t.Context(), host); err != nil {
		t.Fatalf("first MigrateGroups failed: %v", err)
	}
	if host.puts != 1 {
		t.Fatalf("puts = %d, want 1", host.puts)
	}
	if host.teams[0].Lead == nil || *host.teams[0].Lead != r1 || host.teams[0].MemberModels[r1].Model != "gpt-5" {
		t.Fatalf("single-member team not migrated properly: %+v", host.teams[0])
	}
	if host.teams[1].Lead != nil || host.teams[2].Lead != nil {
		t.Fatalf("multi/empty teams should keep Lead nil: multi=%+v empty=%+v", host.teams[1], host.teams[2])
	}

	// Second run is a no-op (idempotent).
	if err := s.MigrateGroups(t.Context(), host); err != nil {
		t.Fatalf("second MigrateGroups failed: %v", err)
	}
	if host.puts != 1 {
		t.Fatalf("expected idempotent second run, got puts=%d", host.puts)
	}
}

func TestMigrateGroupsConflictRetryAndInvalidModelFallback(t *testing.T) {
	r1 := protocol.NewRoleID()

	t.Run("revision conflict retries", func(t *testing.T) {
		s := NewStore(t.TempDir())
		seedLegacyWork(t, s, storeData{WorkMigration: workMigrationVersion})
		team := protocol.DefaultTeamProfile()
		team.ID, team.Revision, team.Key, team.Name = protocol.NewTeamID(), 2, "solo", "Solo"
		team.Members = []protocol.RoleID{r1}
		host := &groupMigrationFixture{teams: []protocol.TeamProfile{team}, conflictOnce: true}
		if err := s.MigrateGroups(t.Context(), host); err != nil {
			t.Fatalf("MigrateGroups after conflict failed: %v", err)
		}
		if host.teams[0].Lead == nil || *host.teams[0].Lead != r1 || host.teams[0].Revision != 3 {
			t.Fatalf("unexpected team after conflict retry: %+v", host.teams[0])
		}
	})

	t.Run("invalid model drops seeded override and still sets lead", func(t *testing.T) {
		s := NewStore(t.TempDir())
		seedLegacyWork(t, s, storeData{WorkMigration: workMigrationVersion})
		team := protocol.DefaultTeamProfile()
		team.ID, team.Revision, team.Key, team.Name = protocol.NewTeamID(), 1, "solo", "Solo"
		team.Members = []protocol.RoleID{r1}
		model := protocol.RoleModel{Model: "removed-model"}
		model.Provider[0] = 1
		team.Model = &model
		host := &groupMigrationFixture{teams: []protocol.TeamProfile{team}, rejectModels: true}
		if err := s.MigrateGroups(t.Context(), host); err != nil {
			t.Fatalf("MigrateGroups with invalid model failed: %v", err)
		}
		if host.teams[0].Lead == nil || *host.teams[0].Lead != r1 || host.teams[0].Model != nil || len(host.teams[0].MemberModels) != 0 {
			t.Fatalf("expected lead set without invalid group/member model: %+v", host.teams[0])
		}
	})
}
