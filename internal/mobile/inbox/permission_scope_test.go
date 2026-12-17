package inbox

import "testing"

func TestPermissionScopeRequiresExactAssociation(t *testing.T) {
	for _, tc := range []struct {
		kind, directory string
		want            PermissionScope
	}{
		{"bot_desk", "role", PermissionDirectory},
		{"squad_desk", "team", PermissionDirectory},
		{"bot_desk", "team", PermissionAskOnly},
		{"squad_desk", "", PermissionAskOnly},
		{"bot", "role", PermissionAskOnly},
		{"group_chat", "team", PermissionAskOnly},
		{"unknown", "", PermissionAskOnly},
	} {
		session := record{"id": "chat", "config": record{"permission": "ask"}, "association": record{"namespace": "sailry-code", "kind": tc.kind, "directory": tc.directory, "id": "user"}}
		if ch, ok := sessionChat(session); !ok || ch.PermissionScope != tc.want {
			t.Fatalf("%s/%s: scope %d, want %d", tc.kind, tc.directory, ch.PermissionScope, tc.want)
		}
	}
	association := record{"namespace": "other", "kind": "bot_desk", "directory": "role", "id": "user"}
	session := record{"id": "chat", "config": record{"permission": "ask"}, "association": association}
	check := func(want PermissionScope) {
		t.Helper()
		if ch, ok := sessionChat(session); !ok || ch.PermissionScope != want {
			t.Fatalf("scope %d, want %d, session %+v", ch.PermissionScope, want, session)
		}
	}
	check(PermissionAskOnly)
	association["namespace"], association["channel"] = "sailry-code", "remote"
	check(PermissionAskOnly)
	delete(association, "channel")
	session["project"] = "root"
	check(PermissionAskOnly)
	delete(session, "association")
	check(PermissionWorkspace)
	delete(session, "config")
	check(PermissionAskOnly)
}

func TestOneCurrentDeskAndReadOnlyHistory(t *testing.T) {
	desk := func(id, kind, dir string, order int64, archived bool) record {
		return record{"id": id, "creation_order": order, "archived": archived, "config": record{"permission": "ask"}, "association": record{"namespace": "sailry-code", "kind": kind, "directory": dir, "id": "one"}}
	}
	view := projectOverview(record{"snapshot": record{"sessions": []any{
		desk("old", "bot_desk", "role", 1, false),
		desk("group", "squad_desk", "team", 2, false),
		desk("current", "bot_desk", "role", 4, false),
		desk("past", "squad_desk", "team", 3, true),
		record{"id": "project", "project": "root", "archived": true},
	}}})
	if len(view.Chats) != 2 || len(view.Archived) != 3 || view.Chats[0].ID != "current" || view.Chats[1].ID != "group" || view.Chats[0].ReadOnly || view.Chats[1].ReadOnly {
		t.Fatalf("current desks: %+v", view.Chats)
	}
	if view.Archived[0].ID != "past" || view.Archived[1].ID != "old" || !view.Archived[0].ReadOnly || !view.Archived[1].ReadOnly || view.Archived[2].ReadOnly {
		t.Fatalf("unexpected history: %+v", view.Archived)
	}
}
