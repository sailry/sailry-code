package assistant

import "github.com/sailry/sailry-harness/sdk/native/protocol"

// Native contact discussions use the catalog identity as their association ID.
// The retired "bot" kind still identifies earlier read-only conversations.
const (
	BotDeskAssociation   = protocol.BotDeskAssociation
	SquadDeskAssociation = protocol.SquadDeskAssociation
)
