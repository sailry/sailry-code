package assistant

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const groupMigrationVersion = 1

type groupMigrationHost interface {
	ListTeams(context.Context) ([]protocol.TeamProfile, error)
	PutTeam(context.Context, protocol.TeamProfile, uint64) (protocol.TeamProfile, error)
}

// MigrateGroups promotes existing single-member squads into coordinator-led
// groups once per Node profile without touching default squads, legacy
// read-only group chats, or Bot profiles.
func (s *Store) MigrateGroups(ctx context.Context, host groupMigrationHost) error {
	s.lock()
	data, err := s.load()
	s.unlock()
	if err != nil || data.GroupMigration == groupMigrationVersion {
		return err
	}
	if data.GroupMigration > groupMigrationVersion {
		return fmt.Errorf("unsupported group migration version %d", data.GroupMigration)
	}
	teams, err := host.ListTeams(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, team := range teams {
		if team.Source != nil || team.Lead != nil || len(team.Members) != 1 {
			continue
		}
		if err := s.migrateSingleMemberGroup(ctx, host, team.ID); err != nil {
			failures = append(failures, fmt.Errorf("migrate group %s: %w", team.ID, err))
		}
	}
	if err := errors.Join(failures...); err != nil {
		return err
	}

	s.lock()
	defer s.unlock()
	data, err = s.load()
	if err != nil || data.GroupMigration == groupMigrationVersion {
		return err
	}
	data.GroupMigration = groupMigrationVersion
	return s.save(data)
}

func (s *Store) migrateSingleMemberGroup(ctx context.Context, host groupMigrationHost, id protocol.TeamID) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		teams, err := host.ListTeams(ctx)
		if err != nil {
			return err
		}
		var team *protocol.TeamProfile
		for i := range teams {
			if teams[i].ID == id {
				candidate := teams[i]
				team = &candidate
				break
			}
		}
		if team == nil || team.Source != nil || team.Lead != nil || len(team.Members) != 1 {
			return nil
		}
		lead := team.Members[0]
		team.Lead = &lead
		seededOverride := false
		if team.Model != nil {
			if _, ok := team.MemberModels[lead]; !ok {
				models := maps.Clone(team.MemberModels)
				if models == nil {
					models = map[protocol.RoleID]protocol.RoleModel{}
				}
				models[lead] = *team.Model
				team.MemberModels = models
				seededOverride = true
			}
		}
		_, err = host.PutTeam(ctx, *team, team.Revision)
		var fault *protocol.Fault
		if (seededOverride || team.Model != nil) && errors.As(err, &fault) &&
			(fault.Code == protocol.ErrorCodeNotConfigured || fault.Code == protocol.ErrorCodeInvalidRequest) {
			staleModel := team.Model
			if seededOverride {
				delete(team.MemberModels, lead)
				if len(team.MemberModels) == 0 {
					team.MemberModels = nil
				}
			}
			team.Model = nil
			_, err = host.PutTeam(ctx, *team, team.Revision)
			if err == nil && staleModel != nil {
				slog.Warn("migrating single-member group without invalid model override", "team", team.ID.String(), "provider", staleModel.Provider.String(), "model", staleModel.Model)
			}
		}
		if errors.Is(err, ErrRevisionConflict) || (errors.As(err, &fault) && fault.Code == protocol.ErrorCodeRevisionConflict) {
			continue
		}
		return err
	}
}
