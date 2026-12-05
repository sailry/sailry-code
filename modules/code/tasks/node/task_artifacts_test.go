package tasksnode

import (
	"context"
	"strings"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type artifactTestHost struct {
	native.Host
	artifacts map[protocol.SessionID][]protocol.ArtifactSummary
}

func (h *artifactTestHost) ListSessionArtifacts(_ context.Context, session protocol.SessionID) ([]protocol.ArtifactSummary, error) {
	return h.artifacts[session], nil
}

func TestFormatTaskArtifactLinksDeduplicatesAndCaps(t *testing.T) {
	sessionID := protocol.SessionID{1, 2, 3}
	art1 := protocol.ArtifactID{1}
	art2 := protocol.ArtifactID{2}
	art3 := protocol.ArtifactID{3}
	host := &artifactTestHost{
		artifacts: map[protocol.SessionID][]protocol.ArtifactSummary{
			sessionID: {
				{ID: art1, Session: sessionID, Title: "Architecture Plan"},
				{ID: art2, Session: sessionID, Title: "Migration [v2]"},
				{ID: art3, Session: sessionID, Title: "   "},
			},
		},
	}
	svc := &BoardService{host: host}
	item := assistant.Item{ID: 7, Assignment: sessionID}

	// art1 already cited in body -> only art2 should be appended; empty title art3 skipped.
	existing := "Summary with [Architecture Plan](sailry-artifact://" + sessionID.String() + "/" + art1.String() + ")"
	got := svc.formatTaskArtifactLinks(context.Background(), item, existing)
	wantURL2 := "sailry-artifact://" + sessionID.String() + "/" + art2.String()
	if strings.Contains(got, art1.String()) {
		t.Fatalf("duplicate artifact link was appended: %q", got)
	}
	if got != "[Migration (v2)]("+wantURL2+")" {
		t.Fatalf("got %q, want %q", got, "[Migration (v2)]("+wantURL2+")")
	}
}
