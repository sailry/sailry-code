package assistant

import (
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestSaveOwnerDigestConfigBotValidationAndSessionReset(t *testing.T) {
	store := NewStore(t.TempDir())
	roleA := protocol.RoleID{1, 2, 3}
	roleB := protocol.RoleID{4, 5, 6}

	if _, err := store.SaveOwnerDigestConfig(OwnerDigestConfig{Enabled: true, Hour: 9, Bot: "team:invalid"}, 0); err == nil {
		t.Fatal("expected invalid digest bot key to fail")
	}

	saved, err := store.SaveOwnerDigestConfig(OwnerDigestConfig{
		Enabled:  true,
		Weekdays: []int{1, 2, 3, 4, 5},
		Hour:     9,
		Minute:   0,
		Bot:      "role:" + roleA.String(),
	}, 0)
	if err != nil {
		t.Fatalf("save digest bot A: %v", err)
	}
	if saved.Bot != "role:"+roleA.String() {
		t.Fatalf("saved bot = %q", saved.Bot)
	}

	sessA := protocol.SessionID{9}
	bound, err := store.BindOwnerDigestSession(protocol.SessionID{}, sessA)
	if err != nil {
		t.Fatalf("bind session A: %v", err)
	}
	if bound.Session != sessA {
		t.Fatalf("bound session = %v", bound.Session)
	}

	// Keeping the same bot preserves the bound session.
	kept, err := store.SaveOwnerDigestConfig(OwnerDigestConfig{
		Enabled:  true,
		Weekdays: []int{1, 2, 3, 4, 5},
		Hour:     10,
		Minute:   0,
		Bot:      "role:" + roleA.String(),
	}, bound.Revision)
	if err != nil {
		t.Fatalf("save same bot: %v", err)
	}
	if kept.Session != sessA {
		t.Fatalf("expected session preserved when bot unchanged, got %v", kept.Session)
	}

	// Switching to a different bot clears the bound session so the next digest binds to roleB.
	switched, err := store.SaveOwnerDigestConfig(OwnerDigestConfig{
		Enabled:  true,
		Weekdays: []int{1, 2, 3, 4, 5},
		Hour:     10,
		Minute:   0,
		Bot:      "role:" + roleB.String(),
	}, kept.Revision)
	if err != nil {
		t.Fatalf("switch digest bot: %v", err)
	}
	if switched.Bot != "role:"+roleB.String() || switched.Session != (protocol.SessionID{}) {
		t.Fatalf("expected bot switched and session reset, got %+v", switched)
	}
}
