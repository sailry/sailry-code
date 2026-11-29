package desktop

import (
	"slices"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
)

// botRecipientKind marks an owner-created Bot's own chat among recipients;
// its key is the Bot's lead, "bot:<id>", and its association kind "bot".
const (
	botRecipientKind   = "bot"
	botAssociationKind = "bot"
)

// addBots lists the owner's Bots after the built-in one, keeping each Bot's
// record for its chat, avatar and inspector.
func (c *catalog) addBots(bots []service.Bot) {
	c.bots = make(map[string]service.Bot, len(bots))
	var rows []recipient
	for _, bot := range bots {
		key := service.BotLead(bot.ID)
		c.bots[key] = bot
		if bot.ID == service.DefaultBotID {
			if len(c.recipients) > 0 && c.recipients[0].Key == sailry {
				c.recipients[0].Icon = bot.Avatar
				if bot.Name != "" {
					c.recipients[0].Name, c.recipients[0].nameKey = bot.Name, ""
				}
			}
			continue
		}
		rows = append(rows, recipient{recipientRow: recipientRow{
			Key: key, ID: bot.ID, Group: botRecipientKind, Name: bot.Name, Icon: bot.Avatar,
		}})
	}
	if len(rows) == 0 {
		return
	}
	at := 0
	if len(c.recipients) > 0 && c.recipients[0].Key == sailry {
		at = 1
	}
	c.recipients = slices.Insert(c.recipients, at, rows...)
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
	return a != nil && a.Namespace == assistantNamespace && a.Kind == botAssociationKind && a.Members == nil &&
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

// botDisplayName is a Bot's name; the built-in one's is localized until the
// owner renames it.
func botDisplayName(c *ui.Context, b service.Bot) string {
	return botRecipientRow(b).displayName(c)
}
