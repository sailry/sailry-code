package desktop

import (
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
)

// botRecipientKind marks an owner-created Bot's own chat among recipients;
// its key is the Bot's lead, "bot:<id>", and its association kind "bot".
const (
	botRecipientKind   = "bot"
	botAssociationKind = "bot"
)

// Retain legacy identities for history. Only Sailry has an active conversation.
func (c *catalog) addBots(bots []service.Bot) {
	c.bots = make(map[string]service.Bot, len(bots))
	for _, bot := range bots {
		c.bots[service.BotLead(bot.ID)] = bot
		if bot.ID == service.DefaultBotID && len(c.recipients) > 0 && c.recipients[0].Key == sailry {
			c.recipients[0].Icon = bot.Avatar
		}
	}
}

// bot is the Bot whose chat or lead key names it: "sailry" and "bot" are
// the built-in one.
func (c catalog) bot(key string) (service.Bot, bool) {
	if key == sailry {
		key = service.LeadBot
	}
	b, ok := c.bots[key]
	if !ok && key == service.LeadBot {
		return service.Bot{ID: service.DefaultBotID}, true
	}
	return b, ok
}

// isOwnerBotSession reports a session in an owner-created Bot's own chat.
func isOwnerBotSession(session view.Session) bool {
	a := session.Association
	if a == nil || a.Namespace != assistantNamespace || a.Kind != botAssociationKind || a.Members != nil {
		return false
	}
	id, valid := service.LeadBotID(a.ID)
	return valid && id != service.DefaultBotID &&
		session.Project == nil && session.Delegation == nil && session.Config.Resource == nil && session.Config.Assistant == nil
}

// botRecipientRow is an owner Bot's row as the catalog lists it.
func botRecipientRow(b service.Bot) recipientRow {
	if b.ID == service.DefaultBotID {
		row := recipientRow{Key: sailry, Name: b.Name, Icon: b.Avatar, nameKey: assistantBotNameKey}
		if b.Name != "" {
			row.nameKey = ""
		}
		return row
	}
	return recipientRow{Key: service.BotLead(b.ID), ID: b.ID, Group: botRecipientKind, Name: b.Name, Icon: b.Avatar}
}
