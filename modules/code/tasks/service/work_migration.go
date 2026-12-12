package tasks

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	sdklogging "github.com/sailry/sailry-harness/sdk/logging"
	"slices"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const workMigrationVersion = 2

// MigratedBotRoleID identifies the Harness Bot imported from a Work identity.
// The namespace separates old Code IDs from independently created Harness IDs.
func MigratedBotRoleID(id string) protocol.RoleID {
	sum := sha256.Sum256([]byte("sailry-code/work-bot/" + id))
	var role protocol.RoleID
	copy(role[:], sum[:])
	role[6] = role[6]&0x0f | 0x80
	role[8] = role[8]&0x3f | 0x80
	return role
}

type migrationHost interface {
	ListRoles(context.Context) ([]protocol.RoleProfile, error)
	PutRole(context.Context, protocol.RoleProfile, uint64) (protocol.RoleProfile, error)
	SessionCreationWatermark(context.Context) (uint64, error)
}

func migratedRoleKey(id protocol.RoleID) string { return "work-bot-" + id.String() }

// MigrateWork converts Work-owned identities once per Node profile. Reserving
// the destination before writing Harness lets a restarted module recognize its
// own completed write without adopting an unrelated Bot with the same name.
func (s *Store) MigrateWork(ctx context.Context, host migrationHost) error {
	s.lock()
	data, err := s.load()
	s.unlock()
	if err != nil || data.WorkMigration == workMigrationVersion {
		return err
	}
	if data.WorkMigration > workMigrationVersion {
		return fmt.Errorf("unsupported Work migration version %d", data.WorkMigration)
	}
	var failures []error
	for _, old := range data.Bots {
		if old.ID == DefaultBotID || old.Migrated {
			continue
		}
		if err := s.migrateBot(ctx, host, old.ID); err != nil {
			failures = append(failures, fmt.Errorf("migrate Bot %q: %w", old.ID, err))
		}
	}
	for _, c := range data.Charters {
		if (c.Lead == LeadBot || currentContactLead(c.Lead)) && c.Autonomy != AutonomyObserve {
			continue
		}
		watermark, err := host.SessionCreationWatermark(ctx)
		if err != nil {
			return err
		}
		if err := s.migrateCharter(ctx, c.Project, watermark, s.SaveCharter); err != nil {
			failures = append(failures, err)
		}
	}
	if err := errors.Join(failures...); err != nil {
		return err
	}

	s.lock()
	defer s.unlock()
	data, err = s.load()
	if err != nil || data.WorkMigration == workMigrationVersion {
		return err
	}
	for _, b := range data.Bots {
		if b.ID != DefaultBotID && !b.Migrated {
			return errors.New("the Work roster changed during migration")
		}
	}
	for _, c := range data.Charters {
		if (c.Lead != LeadBot && !currentContactLead(c.Lead)) || c.Autonomy == AutonomyObserve {
			return errors.New("project settings changed during Work migration")
		}
	}
	data.WorkMigration = workMigrationVersion
	return s.save(data)
}

func (s *Store) migrateCharter(ctx context.Context, project protocol.ProjectID, watermark uint64, save func(Charter, uint64) (Charter, error)) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		c, found, err := s.readStoredCharter(project)
		if err != nil || !found || (c.Lead == LeadBot || currentContactLead(c.Lead)) && c.Autonomy != AutonomyObserve {
			return err
		}
		if c.Autonomy == AutonomyObserve {
			c.Autonomy = AutonomyPropose
		}
		if !currentContactLead(c.Lead) {
			c.Lead = LeadBot
		}
		c.LeadRevision = 0
		c.LeadMinCreationOrder = max(watermark, c.LeadMinCreationOrder)
		if _, err := save(c, c.Revision); !errors.Is(err, ErrRevisionConflict) {
			return err
		}
	}
}

func botRoleOccupied(roles []protocol.RoleProfile, id protocol.RoleID) bool {
	return slices.ContainsFunc(roles, func(r protocol.RoleProfile) bool {
		return (r.ID == id) != (r.Key == migratedRoleKey(id))
	})
}

func (s *Store) reserveBotRole(id string, roles []protocol.RoleProfile) (Bot, error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return Bot{}, err
	}
	i := data.botIndex(id)
	if i < 0 {
		return Bot{}, ErrBotNotFound
	}
	bot := &data.Bots[i]
	// A user can claim the destination in Harness between the two stores'
	// writes. Relocate only when the reserved ID/key belongs to another role.
	if bot.RoleID == (protocol.RoleID{}) || !bot.Migrated && botRoleOccupied(roles, bot.RoleID) {
		roleID := MigratedBotRoleID(id)
		// Preserve both identities even when an imported profile already uses
		// our deterministic ID or key. The fallback is durable before use.
		for slices.ContainsFunc(roles, func(r protocol.RoleProfile) bool {
			return r.ID == roleID || r.Key == migratedRoleKey(roleID)
		}) {
			roleID = protocol.NewRoleID()
		}
		bot.RoleID = roleID
		if err := s.save(data); err != nil {
			return Bot{}, err
		}
	}
	return cloneBot(*bot), nil
}

func (s *Store) migrateBot(ctx context.Context, host migrationHost, id string) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		roles, err := host.ListRoles(ctx)
		if err != nil {
			return err
		}
		bot, err := s.reserveBotRole(id, roles)
		if err != nil || bot.Migrated {
			return err
		}
		if !slices.ContainsFunc(roles, func(r protocol.RoleProfile) bool { return r.ID == bot.RoleID && r.Key == migratedRoleKey(bot.RoleID) }) {
			role := protocol.DefaultRoleProfile()
			role.ID, role.Key, role.Name = bot.RoleID, migratedRoleKey(bot.RoleID), bot.Name
			role.Instructions, role.Model = bot.Instructions, cloneRoleModel(bot.Model)
			icon := bot.Avatar
			if !protocol.ValidBotAvatar(icon) {
				icon = protocol.BotAvatarFor(bot.ID)
			}
			appearance := protocol.DefaultProjectsAppearance()
			appearance.Icon = icon
			role.Appearance = &appearance
			_, err = host.PutRole(ctx, role, 0)
			var fault *protocol.Fault
			if model := role.Model; model != nil && errors.As(err, &fault) &&
				(fault.Code == protocol.ErrorCodeNotConfigured || fault.Code == protocol.ErrorCodeInvalidRequest) {
				// The same role must pass validation with only its saved model removed.
				role.Model = nil
				_, err = host.PutRole(ctx, role, 0)
				if err == nil {
					sdklogging.Warn("tasks", "migrate_work_default_model", sdklogging.Reason("fallback_default_model"))
				}
			}
			if err != nil {
				// A concurrent startup can have committed Harness before marking
				// the local record. Inspect its reserved ID; never update by name.
				current, readErr := host.ListRoles(ctx)
				if readErr == nil && botRoleOccupied(current, bot.RoleID) {
					continue
				}
				if readErr != nil || !slices.ContainsFunc(current, func(r protocol.RoleProfile) bool { return r.ID == bot.RoleID && r.Key == migratedRoleKey(bot.RoleID) }) {
					return err
				}
			}
		}
		return s.markBotMigrated(bot)
	}
}

func (s *Store) markBotMigrated(bot Bot) error {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	i := data.botIndex(bot.ID)
	if i < 0 || data.Bots[i].RoleID != bot.RoleID || data.Bots[i].Revision != bot.Revision {
		return ErrRevisionConflict
	}
	if data.Bots[i].Migrated {
		return nil
	}
	data.Bots[i].Migrated = true
	return s.save(data)
}
