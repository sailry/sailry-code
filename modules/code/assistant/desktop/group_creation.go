package desktop

import (
	"errors"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
)

// Creating a recipient saves the definition; its first message starts its first session.
func (p *workbench) createGroup(name string, keys []string, done func(error)) {
	if done == nil {
		return
	}
	if !p.active || !p.visible() || !p.projection.CanCreateGroup {
		done(errors.New("assistant workspace unavailable"))
		return
	}
	draft := service.GroupDraft{Name: name}
	for _, key := range keys {
		row, ok := p.data.recipient(key)
		if !ok || row.Group != "team" && row.Group != "role" {
			done(errors.New("selected member is unavailable"))
			return
		}
		draft.Members = append(draft.Members, service.GroupMember{Kind: service.GroupMemberKind(row.Group), ID: row.ID})
	}
	var group service.Group
	p.runAfter(func() error {
		var err error
		group, err = p.store.CreateGroup(draft)
		return err
	}, func(err error) {
		if err == nil && p.loaded {
			p.selected, p.board, p.opened = group.Key(), false, nil
			p.openedActivity = activityTarget{}
		}
		done(err)
	})
}
