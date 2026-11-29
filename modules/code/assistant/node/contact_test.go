package assistantnode

import (
	"testing"

	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestGroupAssignmentPolicy(t *testing.T) {
	lead := protocol.RoleReference{ID: protocol.RoleID{1}, Revision: 2}
	member := protocol.RoleReference{ID: protocol.RoleID{2}, Revision: 5}
	outsider := protocol.RoleReference{ID: protocol.RoleID{3}, Revision: 1}
	team := protocol.TeamSelection{ID: protocol.TeamID{9}}
	base := native.GroupTaskAssignment{
		Team:    team,
		Lead:    lead.ID,
		Members: []protocol.RoleReference{lead, member},
	}

	// Coordinator can assign to any live member and refreshes stale revision.
	a := base
	a.Speaker = &lead
	a.Requested = protocol.ProjectTaskOwnerSelection{Role: &protocol.RoleReference{ID: member.ID, Revision: 1}}
	got, err := groupAssignment(a)
	if err != nil || got.Role == nil || got.Role.ID != member.ID || got.Role.Revision != member.Revision {
		t.Fatalf("coordinator assign member: %+v, %v", got, err)
	}

	// Empty request defaults to speaker (or lead during approval re-check).
	a.Requested = protocol.ProjectTaskOwnerSelection{}
	got, err = groupAssignment(a)
	if err != nil || got.Role == nil || got.Role.ID != lead.ID {
		t.Fatalf("default lead owner: %+v, %v", got, err)
	}
	a.Speaker = &member
	got, err = groupAssignment(a)
	if err != nil || got.Role == nil || got.Role.ID != member.ID {
		t.Fatalf("default member owner: %+v, %v", got, err)
	}

	// Non-coordinator member can only assign to self.
	a.Requested = protocol.ProjectTaskOwnerSelection{Role: &lead}
	if _, err := groupAssignment(a); err == nil {
		t.Fatal("member should not assign to coordinator")
	}

	// Rejects human, team-as-owner, and non-members.
	a.Speaker = &lead
	for _, bad := range []protocol.ProjectTaskOwnerSelection{
		{Human: true},
		{Team: &team},
		{Role: &outsider},
	} {
		a.Requested = bad
		if _, err := groupAssignment(a); err == nil {
			t.Fatalf("expected error for %+v", bad)
		}
	}

	// Approval phase (Speaker == nil) still validates current membership.
	a.Speaker = nil
	a.Requested = protocol.ProjectTaskOwnerSelection{Role: &member}
	got, err = groupAssignment(a)
	if err != nil || got.Role == nil || got.Role.Revision != member.Revision {
		t.Fatalf("approval check failed: %+v, %v", got, err)
	}
}
