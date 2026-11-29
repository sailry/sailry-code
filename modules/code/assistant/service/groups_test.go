package assistant

import (
	"slices"
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestStorePersistsGroupsWithoutChangingLegacyBindings(t *testing.T) {
	profile := t.TempDir()
	store := NewStore(profile)
	id1, id2 := (protocol.TeamID{1}).String(), (protocol.TeamID{2}).String()
	members := []GroupMember{
		{Kind: GroupMemberTeam, ID: id1}, {Kind: GroupMemberRole, ID: id1},
		{Kind: GroupMemberTeam, ID: id2}, {Kind: GroupMemberRole, ID: id2},
	}
	first := Group{ID: "00112233445566778899aabbccddeeff", Name: "Review", Members: members}
	second := Group{ID: "00112233445566778899aabbccddeeaa", Name: "Review", Members: members[1:2]}
	seedLegacyWork(t, store, storeData{Groups: []Group{first, second}})
	item, err := store.Create(Draft{Title: "Existing work"})
	if err != nil {
		t.Fatal(err)
	}
	scope := Scope{Node: protocol.NodeID{1}, Target: "sailry"}
	legacy := Binding{Scope: scope, Session: protocol.SessionID{2}, Ready: true}
	if err := store.SaveBinding(Binding{Scope: scope}, legacy); err != nil {
		t.Fatal(err)
	}
	if first.Name != second.Name || first.Key() == second.Key() || !IsGroupKey(first.Key()) || !IsGroupKey(second.Key()) {
		t.Fatalf("same-named groups have incorrect identities: %+v, %+v", first, second)
	}
	items, bindings, groups, err := NewStore(profile).ReadWithGroups()
	if err != nil || !slices.Equal(items, []Item{item}) || !slices.Equal(bindings, []Binding{legacy}) {
		t.Fatalf("stored Work or conversation bindings changed: %+v, %+v, %v", items, bindings, err)
	}
	if len(groups) != 2 || groups[0].ID != first.ID || groups[1].ID != second.ID ||
		!slices.Equal(groups[0].Members, members) || !slices.Equal(groups[1].Members, members[1:2]) {
		t.Fatalf("reopened groups = %+v", groups)
	}
}

func TestStoreRejectsGroupCreation(t *testing.T) {
	store := NewStore(t.TempDir())
	team := GroupMember{Kind: GroupMemberTeam, ID: (protocol.TeamID{1}).String()}
	for _, draft := range []GroupDraft{
		{Name: "Review", Members: []GroupMember{team}},
		{Name: " ", Members: []GroupMember{team}},
		{Name: "Review"},
		{Name: "Review", Members: []GroupMember{team, team}},
		{Name: "Review", Members: []GroupMember{{Kind: "group", ID: team.ID}}},
		{Name: "Review", Members: []GroupMember{{Kind: GroupMemberRole, ID: "a role name"}}},
	} {
		if _, err := store.CreateGroup(draft); err == nil {
			t.Errorf("accepted retired group creation %+v", draft)
		}
	}
	if _, _, groups, err := store.ReadWithGroups(); err != nil || len(groups) != 0 {
		t.Fatalf("rejected drafts persisted groups: %+v, %v", groups, err)
	}
}
