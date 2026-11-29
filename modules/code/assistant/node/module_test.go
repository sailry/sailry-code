package assistantnode

import (
	"encoding/json"
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestBotConversationRequiresMatchingNativeAssociation(t *testing.T) {
	const (
		roleID = "00000000-0000-4000-8000-000000000001"
		teamID = "00000000-0000-4000-8000-000000000002"
		model  = `{"execution":"model","profiles":[],"providers":[]}`
		role   = `{"execution":"team","profiles":[{"id":"` + roleID + `","revision":1,"key":"reviewer","name":"Reviewer","description":"","read_only":true,"skills":[],"instructions":""}],"providers":[]}`
		team   = `{"execution":"team","team":{"id":"` + teamID + `","revision":1},"profiles":[],"providers":[]}`
		group  = `{"namespace":"sailry-code","kind":"named_group_chat","id":"group:00112233445566778899aabbccddeeff","members":{"teams":["` + teamID + `"]}}`
		bot    = `{"namespace":"sailry-code","kind":"group_chat","id":"sailry"}`
	)
	privateChat := func(id string) string { return `{"namespace":"sailry-code","kind":"assistant","id":"` + id + `"}` }
	for _, tc := range []struct {
		name, association, roster string
		projectBound, want        bool
	}{
		{"ordinary chat", `null`, model, false, false},
		{"default group", bot, model, false, true},
		{"legacy bot", privateChat("sailry"), model, false, true},
		{"named group", group, model, false, false},
		{"named group cannot have a pinned execution roster", group, team, false, false},
		{"role bot", privateChat("role:" + roleID), role, false, false},
		{"team bot", privateChat("team:" + teamID), team, false, false},
		{"mismatched role", privateChat("role:" + teamID), role, false, false},
		{"mismatched team", privateChat("team:" + roleID), team, false, false},
		{"legacy project-bound chat", privateChat("role:" + roleID), role, true, false},
		{"foreign association", `{"namespace":"other","kind":"group_chat","id":"sailry"}`, model, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var inv node.AgentInvocation
			if err := json.Unmarshal([]byte(tc.association), &inv.Session.Association); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(tc.roster), &inv.Session.Roles); err != nil {
				t.Fatal(err)
			}
			if tc.projectBound {
				inv.Session.Project = new(protocol.ProjectID{1})
			}
			if got := botConversation(&inv); got != tc.want {
				t.Errorf("botConversation() = %v, want %v", got, tc.want)
			}
		})
	}
}
