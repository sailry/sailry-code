package assistant

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// A Bot is a manager agent of this Node: the built-in Assistant or one the
// owner created. It leads projects and hosts group chats; teams and roles
// execute. A Bot has no skills, tools or members: its session kind decides
// its tools, and it supplies identity, model and instructions.
type Bot struct {
	ID       string `json:"id"`
	Revision uint64 `json:"revision"`
	Name     string `json:"name"`
	// Avatar is an avatar key (icons.Avatar); "" draws one from the name.
	Avatar string `json:"avatar,omitempty"`
	// Model starts the Bot's sessions on this model; nil uses the Node's
	// default. Existing sessions keep the model they started with.
	Model *protocol.RoleModel `json:"model,omitempty"`
	// Instructions join the Bot's turn instruction on every turn.
	Instructions string `json:"instructions,omitempty"`
	// Owner is the user who created the Bot; zero for the built-in Bot and
	// for Bots created before ownership was recorded. The Node sets it.
	Owner protocol.UserID `json:"owner,omitzero"`
	// Visibility is shared (every user of this host) or private (only Owner),
	// like a project. Empty reads as shared.
	Visibility protocol.ProjectVisibility `json:"visibility,omitempty"`
	CreatedAt  int64                      `json:"created_at,omitempty"`
	UpdatedAt  int64                      `json:"updated_at,omitempty"`
}

// VisibleTo reports whether user may see and use the Bot: a shared Bot is
// visible to every user of this host, a private one only to its owner.
func (b Bot) VisibleTo(user protocol.UserID) bool {
	return b.Visibility != protocol.ProjectVisibilityPrivate || b.Owner != (protocol.UserID{}) && b.Owner == user
}

// EditableBy reports whether user may edit or delete the Bot: its owner, or
// the host's local user. A Bot without an owner is the local user's.
func (b Bot) EditableBy(user protocol.UserID, local bool) bool {
	return local || b.Owner != (protocol.UserID{}) && b.Owner == user
}

const (
	// DefaultBotID is the built-in Assistant. It is always listed, cannot be
	// deleted, and its lead is stored as LeadBot for compatibility.
	DefaultBotID = "default"

	maxBots                = 64
	maxBotsPerNonLocalUser = 16
	maxBotNameBytes        = 64
	maxBotAvatarBytes      = 64
	maxBotInstructionBytes = 4096
)

var (
	ErrBotNotFound = errors.New("bot not found")
	// ErrBotLeadsProjects refuses deleting a Bot that still leads projects.
	ErrBotLeadsProjects = errors.New("bot still leads projects")
)

// BotLead is the charter lead naming bot id.
func BotLead(id string) string {
	if id == "" || id == DefaultBotID {
		return LeadBot
	}
	return "bot:" + id
}

// LeadBotID returns the Bot a charter lead names; false for a legacy team or
// role lead.
func LeadBotID(lead string) (string, bool) {
	if lead == LeadBot {
		return DefaultBotID, true
	}
	id, ok := strings.CutPrefix(lead, "bot:")
	if !ok || !validBotID(id) {
		return "", false
	}
	return id, true
}

func validBotID(id string) bool {
	return id != "" && len(id) <= 64 && !strings.Contains(id, ":") &&
		strings.IndexFunc(id, unicode.IsSpace) < 0 && !strings.ContainsFunc(id, unicode.IsControl)
}

func normalizeBot(b Bot) (Bot, error) {
	b.Name = sanitizeSingleLine(b.Name)
	b.Avatar = strings.TrimSpace(b.Avatar)
	b.Instructions = strings.TrimSpace(b.Instructions)
	if b.ID != DefaultBotID && b.Name == "" {
		return Bot{}, errors.New("bot name is required")
	}
	if len(b.Name) > maxBotNameBytes || !utf8.ValidString(b.Name) {
		return Bot{}, fmt.Errorf("bot name exceeds %d bytes", maxBotNameBytes)
	}
	if len(b.Avatar) > maxBotAvatarBytes || strings.ContainsFunc(b.Avatar, unicode.IsSpace) {
		return Bot{}, errors.New("invalid bot avatar")
	}
	if len(b.Instructions) > maxBotInstructionBytes || !utf8.ValidString(b.Instructions) {
		return Bot{}, fmt.Errorf("bot instructions exceed %d bytes", maxBotInstructionBytes)
	}
	switch b.Visibility {
	case "", protocol.ProjectVisibilityShared:
		b.Visibility = protocol.ProjectVisibilityShared
	case protocol.ProjectVisibilityPrivate:
		if b.ID == DefaultBotID || b.Owner == (protocol.UserID{}) {
			return Bot{}, errors.New("only an owned bot can be private")
		}
	default:
		return Bot{}, fmt.Errorf("invalid bot visibility %q", b.Visibility)
	}
	if b.ID == DefaultBotID {
		b.Owner = protocol.UserID{}
	}
	b.Model = normalizeRoleModel(b.Model)
	return b, nil
}

func cloneBot(b Bot) Bot {
	if b.Model != nil {
		m := *b.Model
		if m.Effort != nil {
			e := *m.Effort
			m.Effort = &e
		}
		if m.Features != nil {
			f := make(map[string]string, len(*m.Features))
			for k, v := range *m.Features {
				f[k] = v
			}
			m.Features = &f
		}
		b.Model = &m
	}
	return b
}

func (data *storeData) botIndex(id string) int {
	return slices.IndexFunc(data.Bots, func(b Bot) bool { return b.ID == id })
}

// botsWithDefault lists the stored Bots with the built-in one first, as
// stored or as its zero record when never edited.
func (data *storeData) botsWithDefault() []Bot {
	out := make([]Bot, 0, len(data.Bots)+1)
	if i := data.botIndex(DefaultBotID); i >= 0 {
		out = append(out, cloneBot(data.Bots[i]))
	} else {
		out = append(out, Bot{ID: DefaultBotID, Visibility: protocol.ProjectVisibilityShared})
	}
	for _, b := range data.Bots {
		if b.ID != DefaultBotID {
			out = append(out, cloneBot(b))
		}
	}
	return out
}

// validateBots drops invalid stored Bots, which a hand edit could leave, and
// keeps every other record readable.
func (data *storeData) validateBots() bool {
	kept := data.Bots[:0]
	seen := map[string]bool{}
	dropped := false
	for _, b := range data.Bots {
		if !validBotID(b.ID) || seen[b.ID] || b.Revision == 0 {
			dropped = true
			continue
		}
		normalized, err := normalizeBot(b)
		if err != nil {
			dropped = true
			continue
		}
		seen[b.ID] = true
		kept = append(kept, normalized)
	}
	data.Bots = kept
	return dropped
}

// ListBots returns the built-in Bot first, then the owner's in creation order.
func (s *Store) ListBots() ([]Bot, error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, err
	}
	return data.botsWithDefault(), nil
}

// ReadBot returns one Bot; the built-in one always exists.
func (s *Store) ReadBot(id string) (Bot, bool, error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return Bot{}, false, err
	}
	for _, b := range data.botsWithDefault() {
		if b.ID == id {
			return b, true, nil
		}
	}
	return Bot{}, false, nil
}

// SaveBot creates a Bot (empty ID, expectedRevision 0) or updates one at
// expectedRevision. The built-in Bot is created on its first edit.
func (s *Store) SaveBot(draft Bot, expectedRevision uint64) (Bot, error) {
	if draft.ID != "" && !validBotID(draft.ID) {
		return Bot{}, errors.New("invalid bot id")
	}
	normalized, err := normalizeBot(draft)
	if err != nil {
		return Bot{}, err
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return Bot{}, err
	}
	now := time.Now().UnixMilli()
	idx := -1
	if normalized.ID != "" {
		idx = data.botIndex(normalized.ID)
	}
	switch {
	case idx >= 0:
		current := data.Bots[idx]
		if current.Revision != expectedRevision {
			return Bot{}, ErrRevisionConflict
		}
		if normalized.Owner != current.Owner {
			return Bot{}, errors.New("a bot's owner cannot change")
		}
		normalized.Revision = current.Revision + 1
		normalized.CreatedAt = current.CreatedAt
		normalized.UpdatedAt = now
		data.Bots[idx] = normalized
	case normalized.ID == DefaultBotID:
		if expectedRevision != 0 {
			return Bot{}, ErrRevisionConflict
		}
		normalized.Revision, normalized.CreatedAt, normalized.UpdatedAt = 1, now, now
		data.Bots = append([]Bot{normalized}, data.Bots...)
	case normalized.ID != "":
		return Bot{}, ErrBotNotFound
	default:
		if expectedRevision != 0 {
			return Bot{}, ErrRevisionConflict
		}
		if len(data.Bots) >= maxBots {
			return Bot{}, fmt.Errorf("at most %d bots", maxBots)
		}
		if normalized.Owner != (protocol.UserID{}) {
			owned := 0
			for _, b := range data.Bots {
				if b.Owner == normalized.Owner {
					owned++
				}
			}
			if owned >= maxBotsPerNonLocalUser {
				return Bot{}, fmt.Errorf("at most %d bots per user", maxBotsPerNonLocalUser)
			}
		}
		normalized.ID = newBotID()
		normalized.Revision, normalized.CreatedAt, normalized.UpdatedAt = 1, now, now
		data.Bots = append(data.Bots, normalized)
	}
	if err := s.save(data); err != nil {
		return Bot{}, err
	}
	return cloneBot(normalized), nil
}

// DeleteBot removes an owner-created Bot that leads no project.
func (s *Store) DeleteBot(id string, expectedRevision uint64) error {
	if id == DefaultBotID {
		return errors.New("the built-in bot cannot be deleted")
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	idx := data.botIndex(id)
	if idx < 0 {
		return ErrBotNotFound
	}
	if data.Bots[idx].Revision != expectedRevision {
		return ErrRevisionConflict
	}
	lead := BotLead(id)
	for _, c := range data.Charters {
		if c.Lead == lead {
			return ErrBotLeadsProjects
		}
	}
	data.Bots = slices.Delete(data.Bots, idx, idx+1)
	return s.save(data)
}

// newBotID is a random 128-bit hex ID.
func newBotID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// MigrateLegacyLead moves a project led by the legacy team or role lead
// legacy to a new Bot in one write: the Bot is created and the charter's
// lead changes as an owner edit would, retiring the old lead session. It
// reports false, changing nothing, when the charter no longer has that lead.
func (s *Store) MigrateLegacyLead(project protocol.ProjectID, legacy string, bot Bot, minCreationOrder uint64) (Charter, bool, error) {
	if _, ok := LeadBotID(legacy); ok || !ValidLead(legacy) {
		return Charter{}, false, errors.New("not a legacy project lead")
	}
	bot.ID, bot.Owner, bot.Visibility = "", protocol.UserID{}, protocol.ProjectVisibilityShared
	normalized, err := normalizeBot(bot)
	if err != nil {
		return Charter{}, false, err
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return Charter{}, false, err
	}
	idx := data.charterIndex(project)
	if idx < 0 || data.Charters[idx].Lead != legacy {
		return Charter{}, false, nil
	}
	if len(data.Bots) >= maxBots {
		return Charter{}, false, fmt.Errorf("at most %d bots", maxBots)
	}
	now := time.Now().UnixMilli()
	normalized.ID = newBotID()
	normalized.Revision, normalized.CreatedAt, normalized.UpdatedAt = 1, now, now
	data.Bots = append(data.Bots, normalized)

	c := cloneCharter(data.Charters[idx])
	gen := max(c.LeadGeneration, data.leadGenerationFor(project), 1)
	c.Lead = BotLead(normalized.ID)
	c.LeadRevision = normalized.Revision
	c.Revision++
	c.UpdatedAt = max(c.UpdatedAt, now)
	c.RetiredSessions = appendRetiredSession(c.RetiredSessions, c.Session)
	c.Session = protocol.SessionID{}
	c.LeadGeneration = gen + 1
	c.LeadChangedAt = max(c.LeadChangedAt+1, now)
	c.LeadMinCreationOrder = max(c.LeadMinCreationOrder, minCreationOrder)
	data.recordLeadGeneration(project, c.LeadGeneration)
	data.Charters[idx] = c
	if err := s.save(data); err != nil {
		return Charter{}, false, err
	}
	return cloneCharter(c), true, nil
}
