package assistant

import (
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestFeedbackSourceConfiguration(t *testing.T) {
	project := protocol.ProjectID{9}
	account := protocol.NewConnectorAccountID()
	for _, src := range []ProjectSource{
		{Kind: SourceKindGitHubRepo, Owner: "a", Repo: "b", IncludeIssues: true},
		{Kind: SourceKindGiteeRepo, Owner: "a", Repo: "b", IncludeIssues: true},
		{Kind: SourceKindGiteaRepo, Owner: "a", Repo: "b", IncludePRs: true},
		{Kind: SourceKindBitbucketRepo, Owner: "a", Repo: "b", IncludeCI: true},
		{Kind: SourceKindGitLabProject, GitLabProjectPath: "group/subgroup/repo", IncludeCI: true},
		{Kind: SourceKindSentryProject, SentryOrg: "a", SentryProject: "b"},
		{Kind: SourceKindLinearTeam, LinearTeamKey: "ENG", LinearStates: []string{"Todo"}},
		{Kind: SourceKindJiraProject, JiraProjectKey: "EX", JiraJQL: "priority = High"},
		{Kind: SourceKindRSSFeed, FeedURL: "https://feed.example.test/rss"},
	} {
		t.Run(string(src.Kind), func(t *testing.T) {
			src.Project = project
			if src.Kind != SourceKindRSSFeed {
				src.Account = account
			}
			dir := t.TempDir()
			saved, err := NewStore(dir).SaveProjectSource(src, 0)
			if err != nil || !src.Kind.Polled() || saved.TwoWay != (SourceTwoWay{}) {
				t.Fatalf("create %+v: %v", saved, err)
			}
			got, ok, err := NewStore(dir).ReadProjectSource(project, saved.ID)
			if err != nil || !ok || got.Kind != src.Kind {
				t.Fatal(got, err)
			}
			if src.Kind != SourceKindRSSFeed {
				src.Account = protocol.ConnectorAccountID{}
			} else {
				src.TwoWay.CloseIssueOnDone = true
			}
			if _, err := normalizeProjectSourceDraft(src); err == nil {
				t.Fatal("invalid source accepted")
			}
		})
	}
	for _, src := range []ProjectSource{
		{Kind: SourceKindGitLabProject, GitLabProjectPath: "org/../repo", IncludeIssues: true},
		{Kind: SourceKindGiteaRepo, Owner: "a", Repo: "b", IncludeCI: true},
		{Kind: SourceKindRSSFeed, FeedURL: "http://example.test/feed"},
		{Kind: SourceKindRSSFeed, FeedURL: "https://secret@feed.test/feed"},
	} {
		src.Project, src.Account = project, account
		if _, err := normalizeProjectSourceDraft(src); err == nil {
			t.Fatalf("accepted %+v", src)
		}
	}
}

func TestGroupChannelRebindRetiresDelivery(t *testing.T) {
	store := NewStore(t.TempDir())
	src, err := store.SaveProjectSource(ProjectSource{Kind: SourceKindPlugin, Enabled: true, PackageID: "im", TargetRecipient: "team:" + protocol.NewTeamID().String(), Target: "r1"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	next := src
	next.Target = "r2"
	next.Project = protocol.ProjectID{1}
	updated, err := store.SaveProjectSource(next, src.Revision)
	if err != nil || updated.Binding == src.Binding || updated.ID != src.ID {
		t.Fatalf("rebind %+v %v", updated, err)
	}
	if _, _, err := store.ClaimSourceEffect(src, "old"); err == nil {
		t.Fatal("retired binding retained access")
	}
	updated.Project = protocol.ProjectID{}
	if _, err := store.SaveProjectSource(updated, updated.Revision); err != nil {
		t.Fatal(err)
	}
}

func TestLegacySourceInboxRecoversTriageLink(t *testing.T) {
	project := protocol.ProjectID{1}
	data := storeData{
		Sources:      []ProjectSource{{ID: "adapter", Binding: "binding", Project: project, TargetRecipient: "team:a"}},
		Inbox:        []InboxItem{{ID: 5, Key: "source:event", State: InboxOpen, Project: project}, {ID: 9, State: InboxOpen}},
		SourceEvents: map[string]SourceReceipt{"original": {Binding: "binding", Inbox: 5, Triage: 2}},
	}
	data.restoreSourceInboxLinks()
	row := data.Inbox[0]
	if row.SourceID != "adapter" || row.Recipient != "team:a" || row.TriageID != 2 {
		t.Fatalf("lost legacy report link: %+v", row)
	}
	data.closeTriageInbox(TriageItem{ID: 2, Project: project}, InboxResolved, 100)
	if data.Inbox[0].State != InboxResolved || data.Inbox[1].State != InboxOpen {
		t.Fatalf("incorrect inbox resolution: %+v", data.Inbox)
	}
}

func TestFeedAccountAllowsOnlyConfiguredOrigins(t *testing.T) {
	hosts := []string{"feed.example", "internal.example:8443"}
	for raw, want := range map[string]bool{
		"https://Feed.Example:443/alerts": true, "https://internal.example:8443/status": true,
		"http://feed.example": false, "https://feed.example:9443": false, "https://user@feed.example": false, "https://feed.example.other": false,
	} {
		if got := FeedAccountAllowsURL(raw, hosts); got != want {
			t.Errorf("FeedAccountAllowsURL(%q) = %v", raw, got)
		}
	}
}
