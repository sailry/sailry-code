package desktop

import (
	"slices"
	"strings"
	"testing"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestAssistantLocalesKeyParity(t *testing.T) {
	readKeys := func(path string) []string {
		raw, err := Locales.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		var keys []string
		for _, line := range strings.Split(string(raw), "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			key, _, ok := strings.Cut(trimmed, ":")
			if !ok {
				t.Fatalf("malformed locale line in %s: %q", path, line)
			}
			keys = append(keys, strings.TrimSpace(key))
		}
		return keys
	}
	enKeys := readKeys("locales/en.yml")
	zhKeys := readKeys("locales/zh-CN.yml")
	slices.Sort(enKeys)
	slices.Sort(zhKeys)
	if !slices.Equal(enKeys, zhKeys) {
		enSet := make(map[string]bool, len(enKeys))
		for _, k := range enKeys {
			enSet[k] = true
		}
		zhSet := make(map[string]bool, len(zhKeys))
		for _, k := range zhKeys {
			zhSet[k] = true
		}
		for _, k := range enKeys {
			if !zhSet[k] {
				t.Errorf("key %q missing in locales/zh-CN.yml", k)
			}
		}
		for _, k := range zhKeys {
			if !enSet[k] {
				t.Errorf("key %q missing in locales/en.yml", k)
			}
		}
	}
}

func TestExternalRefChipAndSourcesHelpers(t *testing.T) {
	cases := []struct {
		ref  protocol.ExternalRef
		want string
		tone kit.Tone
	}{
		{protocol.ExternalRef{Provider: "github", Kind: "issue", ID: "acme/app#123", Key: "#123"}, "#123", kit.Neutral},
		{protocol.ExternalRef{Provider: "github", Kind: "pull_request", ID: "acme/app#45"}, "PR #45", kit.Info},
		{protocol.ExternalRef{Provider: "github", Kind: "issue", ID: "acme/app#9"}, "#9", kit.Neutral},
		{protocol.ExternalRef{Provider: "sentry", Kind: "issue", ID: "acme/api/99", Key: "SENTRY-42"}, "SENTRY-42", kit.Negative},
		{protocol.ExternalRef{Provider: "github", Kind: "ci_run", ID: "acme/app@44", Key: "CI/main"}, "CI/main", kit.Caution},
		{protocol.ExternalRef{Provider: "feishu", Kind: "chat", ID: "thread"}, "thread", kit.Neutral},
	}
	for _, tc := range cases {
		if got := externalRefChipLabel(tc.ref); got != tc.want {
			t.Errorf("externalRefChipLabel(%+v) = %q, want %q", tc.ref, got, tc.want)
		}
		if got := externalRefTone(tc.ref); got != tc.tone {
			t.Errorf("externalRefTone(%+v) = %v, want %v", tc.ref, got, tc.tone)
		}
	}

	if safeExternalLink("javascript:alert(1)") || safeExternalLink("file:///etc/passwd") {
		t.Fatal("non-http URL allowed by safeExternalLink")
	}
	if !safeExternalLink("https://github.com/acme/app/issues/1") {
		t.Fatal("https URL rejected by safeExternalLink")
	}

	ghID := protocol.ConnectorAccountID{1}
	sentryID := protocol.ConnectorAccountID{2}
	accounts := []protocol.ConnectorAccountSummary{
		{ID: ghID, Kind: protocol.ConnectorKindGitHub, Label: "GitHub", AccountName: "octocat", Enabled: true, AllowedHosts: []string{"api.github.com"}},
		{ID: sentryID, Kind: protocol.ConnectorKindSentry, Label: "Sentry", Enabled: true, AllowedHosts: []string{"sentry.io"}},
	}
	if got := defaultAccountKeyForKind(accounts, service.SourceKindGitHubRepo); got != ghID.String() {
		t.Fatalf("default GitHub account = %q, want %q", got, ghID.String())
	}
	if got := defaultAccountKeyForKind(accounts, service.SourceKindSentryProject); got != sentryID.String() {
		t.Fatalf("default Sentry account = %q, want %q", got, sentryID.String())
	}
	ghOpts := sourceAccountSelectOptions(accounts, service.SourceKindGitHubRepo)
	if len(ghOpts) != 1 || ghOpts[0].Value != ghID.String() || !strings.Contains(ghOpts[0].Label, "api.github.com") || strings.Contains(ghOpts[0].Label, "·") {
		t.Fatalf("unexpected GitHub account options: %+v", ghOpts)
	}
	if labels := parseLabelsCSV(" bug , p0, , security "); !slices.Equal(labels, []string{"bug", "p0", "security"}) {
		t.Fatalf("unexpected parsed labels: %+v", labels)
	}
}

func TestTriageAndSourcesUIStateLifetimeAndProjectReset(t *testing.T) {
	projA := protocol.ProjectID{1}
	projB := protocol.ProjectID{2}

	// 1. projectTriageUIState clears a stuck issue action and invalidates
	// its callback on page hide (pageLifetime advance) and project switch.
	st := projectTriageUIState{}
	st.sync(projA, 1)
	st.busyID = 42
	genA := st.actionGen

	// Same project + same lifetime preserves state.
	st.sync(projA, 1)
	if st.busyID != 42 || st.actionGen != genA {
		t.Fatalf("same project/lifetime unexpectedly reset state: %+v", st)
	}

	// Page hide advances pageLifetime -> clears busyID and invalidates in-flight callbacks!
	st.sync(projA, 2)
	if st.busyID != 0 || st.actionGen == genA {
		t.Fatalf("page hide did not clear a stuck triage action: %+v", st)
	}

	// Project switch clears busyID and invalidates callbacks.
	st.busyID = 7
	genBeforeSwitch := st.actionGen
	st.sync(projB, 2)
	if st.project != projB || st.busyID != 0 || st.actionGen == genBeforeSwitch {
		t.Fatalf("project switch leaked triage UI state: %+v", st)
	}

	// 2. sourcesDialogState clears stuck busy/polling flags and invalidates callbacks on page hide.
	dlg := sourcesDialogState{}
	dlg.sync(projA, 1)
	dlg.busy = true
	dlg.polling = true
	attBefore, pollAttBefore := dlg.attempt, dlg.pollAttempt
	dlg.sync(projA, 2)
	if dlg.busy || dlg.polling || dlg.attempt == attBefore || dlg.pollAttempt == pollAttBefore {
		t.Fatalf("page hide did not clear stuck sources dialog flags: %+v", dlg)
	}
}
