package tasks

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// Bot is the legacy Work identity retained for migration and historical speakers.
type Bot struct {
	ID       string          `json:"id"`
	RoleID   protocol.RoleID `json:"migrated_role,omitzero"`
	Migrated bool            `json:"migrated,omitempty"`
	Revision uint64          `json:"revision"`
	Name     string          `json:"name"`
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

const (
	// DefaultBotID is the built-in Assistant. It is always listed, cannot be
	// deleted, and its lead is stored as LeadBot for compatibility.
	DefaultBotID = "default"

	maxBotNameBytes        = 64
	maxBotAvatarBytes      = 64
	maxBotInstructionBytes = 4096
)

var ErrBotNotFound = errors.New("bot not found")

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

// botsWithDefault returns the one active Work identity.
func (data *storeData) botsWithDefault() []Bot {
	if i := data.botIndex(DefaultBotID); i >= 0 {
		return []Bot{cloneBot(data.Bots[i])}
	}
	return []Bot{{ID: DefaultBotID, Visibility: protocol.ProjectVisibilityShared}}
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

// HistoricalBotIdentity preserves the speaker captured by Work even after
// the corresponding shared Bot is renamed or removed in Settings.
type HistoricalBotIdentity struct {
	Name            string               `json:"name"`
	Avatar          string               `json:"avatar,omitempty"`
	Role            protocol.RoleID      `json:"role,omitzero"`
	ProjectSessions []protocol.SessionID `json:"project_sessions,omitempty"`
}

// A legacy project_lead association names only its project. The charter's bound
// session and Bot identify its original speaker at the time that lead retires.
type retiredBotSession struct {
	Project protocol.ProjectID `json:"project"`
	Session protocol.SessionID `json:"session"`
	Bot     string             `json:"bot"`
}

func (data *storeData) historicalBotIdentities(user protocol.UserID, projects map[protocol.ProjectID]string) map[string]HistoricalBotIdentity {
	var identities map[string]HistoricalBotIdentity
	for _, bot := range data.Bots {
		if bot.ID == DefaultBotID || !bot.VisibleTo(user) {
			continue
		}
		if identities == nil {
			identities = make(map[string]HistoricalBotIdentity)
		}
		identities[bot.ID] = HistoricalBotIdentity{Name: bot.Name, Avatar: bot.Avatar, Role: bot.RoleID}
	}
	for _, lead := range data.RetiredBotSessions {
		identity, hasBot := identities[lead.Bot]
		_, hasProject := projects[lead.Project]
		if hasBot && hasProject {
			identity.ProjectSessions = append(identity.ProjectSessions, lead.Session)
			identities[lead.Bot] = identity
		}
	}
	return identities
}

func (s *Store) HistoricalBotIdentities(user protocol.UserID, projects map[protocol.ProjectID]string) (map[string]HistoricalBotIdentity, error) {
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return nil, err
	}
	return data.historicalBotIdentities(user, projects), nil
}

// ListBots returns the Work manager. Historical Bots remain addressable by ID.
func (s *Store) ListBots() ([]Bot, error) {
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return nil, err
	}
	return data.botsWithDefault(), nil
}

// ReadBot returns one Bot; the built-in one always exists.
func (s *Store) ReadBot(id string) (Bot, bool, error) {
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return Bot{}, false, err
	}
	if idx := data.botIndex(id); idx >= 0 {
		return cloneBot(data.Bots[idx]), true, nil
	}
	if id == DefaultBotID {
		return data.botsWithDefault()[0], true, nil
	}
	return Bot{}, false, nil
}

// SaveBot rejects the legacy Work edit API on every profile. The shared
// Harness roster owns Bot creation and edits.
func (*Store) SaveBot(Bot, uint64) (Bot, error) {
	return Bot{}, errors.New("manage Bots in the Harness roster")
}

// DeleteBot preserves historical identities for existing transcripts.
func (*Store) DeleteBot(string, uint64) error {
	return errors.New("historical Bots are read-only")
}
