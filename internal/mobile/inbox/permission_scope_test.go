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
