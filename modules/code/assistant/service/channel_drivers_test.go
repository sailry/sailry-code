package assistant

import (
	"errors"
	"fmt"
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestBuiltinChannelBindingIsolationAndPersistence(t *testing.T) {
	root := t.TempDir()
	store := NewStore(root)
	teamA := "team:" + protocol.NewTeamID().String()
	teamB := "team:" + protocol.NewTeamID().String()
	source := ProjectSource{Kind: SourceKindChannel, Driver: "feishu", Target: "oc_group", TargetRecipient: teamA, Config: map[string]string{"app_id": "cli_first", "app_secret": "fixture"}, Enabled: true}
	first, err := store.SaveProjectSource(source, 0)
	if err != nil {
		t.Fatal(err)
	}
	source.TargetRecipient = teamB
	if _, err := store.SaveProjectSource(source, 0); err == nil {
		t.Fatal("a second group captured the same bot and target")
	}
	for _, group := range []string{teamA, teamB} {
		source.TargetRecipient = group
		for i := 0; i < MaxProjectSources; i++ {
			source.Target = fmt.Sprintf("%s-%d", group, i)
			_, err := store.SaveProjectSource(source, 0)
			if group == teamA && i == MaxProjectSources-1 {
				if !errors.Is(err, ErrSourceLimitExceeded) {
					t.Fatal(err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		}
	}
	sources, err := NewStore(root).ListProjectSources(protocol.ProjectID{})
	if err != nil || len(sources) != 2*MaxProjectSources {
		t.Fatalf("group capacity lost after reload: %d %v", len(sources), err)
	}
	edited := first.PublicChannel()
	edited.Config["app_id"] = "cli_other"
	edited.RetainChannelSecrets(first)
	if _, err := store.SaveProjectSource(edited, first.Revision); err == nil {
		t.Fatal("a different bot inherited the saved secret")
	}
}
