package desktop

import (
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
)

const groupRecipientKind = "group"

type groupMemberRow struct {
	recipientRow
	Member    service.GroupMember
	Available bool
}

func (c catalog) groupMemberOptions() []groupMemberRow {
	var rows []groupMemberRow
	for _, r := range c.recipients {
		kind := service.GroupMemberKind(r.Group)
		if kind == service.GroupMemberTeam || kind == service.GroupMemberRole {
			rows = append(rows, groupMemberRow{
				recipientRow: r.recipientRow,
				Member:       service.GroupMember{Kind: kind, ID: r.ID},
				Available:    true,
			})
		}
	}
	return rows
}

// groupMembers projects saved IDs against the current team and role catalog.
// An unavailable member stays visible under its original kind and identity;
// it is never replaced by another team or role with the same name.
func (c catalog) groupMembers(key string) []groupMemberRow {
	if key == sailry {
		return c.groupMemberOptions()
	}
	group, ok := c.groups[key]
	if !ok {
		return nil
	}
	rows := make([]groupMemberRow, 0, len(group.Members))
	for _, member := range group.Members {
		if r, ok := c.recipient(member.Key()); ok {
			rows = append(rows, groupMemberRow{recipientRow: r.recipientRow, Member: member, Available: true})
		} else {
			rows = append(rows, groupMemberRow{
				recipientRow: recipientRow{Key: member.Key(), ID: member.ID, Group: string(member.Kind), Name: member.ID},
				Member:       member,
			})
		}
	}
	return rows
}
