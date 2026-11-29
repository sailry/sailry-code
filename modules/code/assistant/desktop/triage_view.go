package desktop

import (
	"strings"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// projectTriageUIState is the Inbox's issue action in flight: an action
// settled after its host, page or project changed is ignored.
type projectTriageUIState struct {
	lastHost     protocol.NodeID
	project      protocol.ProjectID
	pageLifetime uint64
	busyID       uint64
	actionGen    int
}

type projectTriageUIKey struct{}

func projectTriageUIOf(c *ui.Context) *projectTriageUIState {
	return ui.Local(c.Root(), projectTriageUIKey{}, func() projectTriageUIState { return projectTriageUIState{} })
}

func (st *projectTriageUIState) syncHost(host protocol.NodeID) {
	if st.lastHost != host {
		st.lastHost = host
		st.busyID = 0
		st.actionGen++
	}
}

func (st *projectTriageUIState) sync(project protocol.ProjectID, pageLifetime uint64) {
	if st.pageLifetime != pageLifetime || st.project != project {
		st.pageLifetime, st.project = pageLifetime, project
		st.busyID = 0
		st.actionGen++
	}
}

func triageTargetProject(s screen) protocol.ProjectID {
	if s.Project != "" && s.Project != boardAllProjects {
		if pid, err := protocol.ParseProjectID(s.Project); err == nil {
			return pid
		}
	}
	return protocol.ProjectID{}
}

func externalRefChipLabel(ref protocol.ExternalRef) string {
	if key := strings.TrimSpace(ref.Key); key != "" {
		return key
	}
	if _, num, ok := strings.Cut(ref.ID, "#"); ok && num != "" {
		if ref.Kind == "pull_request" {
			return "PR #" + num
		}
		return "#" + num
	}
	return ref.ID
}

func externalRefIcon(ref protocol.ExternalRef) *ui.SVG {
	switch ref.Kind {
	case "pull_request", "ci_run":
		return icons.GitBranch
	case "issue":
		return icons.Hash
	default:
		return icons.Network
	}
}

func externalRefTone(ref protocol.ExternalRef) kit.Tone {
	switch {
	case ref.Provider == "sentry" && ref.Kind == "issue":
		return kit.Negative
	case ref.Provider == "github" && ref.Kind == "pull_request":
		return kit.Info
	case ref.Kind == "ci_run":
		return kit.Caution
	default:
		return kit.Neutral
	}
}

func externalRefKindSubtitle(c *ui.Context, ref protocol.ExternalRef) string {
	switch {
	case ref.Provider == "github" && ref.Kind == "issue":
		return i18n.T(c, "assistant_ext_github_issue")
	case ref.Provider == "github" && ref.Kind == "pull_request":
		return i18n.T(c, "assistant_ext_github_pr")
	case ref.Provider == "github" && ref.Kind == "ci_run":
		return i18n.T(c, "assistant_ext_github_ci")
	case ref.Provider == "sentry" && ref.Kind == "issue":
		return i18n.T(c, "assistant_ext_sentry_issue")
	default:
		return strings.TrimSpace(ref.Provider + " " + ref.Kind)
	}
}

func safeExternalLink(raw string) bool {
	return strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://")
}
