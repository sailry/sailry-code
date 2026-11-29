package desktop

import (
	"errors"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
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
	useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
	var group service.Group
	p.runAfter(func() error {
		var err error
		if useNode {
			group, err = callNodeBoard[service.Group](services, ctx, "group_create", protocol.ProjectID{}, draft)
			return err
		}
		if store == nil {
			return errors.New("assistant workspace unavailable")
		}
		group, err = store.CreateGroup(draft)
		return err
	}, func(err error) {
		if err == nil && p.loaded {
			p.stopOverviewUsage(true)
			p.selected, p.view, p.board, p.opened = group.Key(), viewRecipient, false, nil
			p.openedActivity = activityTarget{}
		}
		done(err)
	})
}
