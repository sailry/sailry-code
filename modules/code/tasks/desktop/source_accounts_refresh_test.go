package desktop

import (
	"context"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestSourceAccountRefreshKeepsUnrelatedControls(t *testing.T) {
	b := newBoardView()
	b.services.Prepare = func(cmd protocol.Command) protocol.Request { return protocol.Request{Command: cmd} }
	b.services.Execute = func(context.Context, protocol.Request) (protocol.Output, error) {
		t.Fatal("unexpected task command")
		return protocol.Output{}, nil
	}
	b.fetching, b.sourceAccountsLoaded = true, true
	id := protocol.ConnectorAccountID{1}
	b.sourceAccounts = []connectorAccountOption{
		{ID: id, Kind: "github", Label: "Workspace", Account: "hidden"},
		{ID: protocol.ConnectorAccountID{2}, Kind: "sentry", Label: "Other"},
		{ID: protocol.ConnectorAccountID{3}, Kind: "github", Label: "Second account"},
	}
	b.state.Sources = []service.ProjectSource{{ID: "feed", Kind: service.SourceKindGitHubRepo, Owner: "org", Repo: "repo", Account: id}}
	v := intakeWindow{b: b, tab: sourcesTab}
	catalog := i18n.New(Locales)
	var c *ui.Context
	tt := ui.NewTesterWith(func() {
		c = ui.Current()
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Dark)
		v.details(c)
		renderSourcesDialog(c, b)
	}, 920, 810, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	defer tt.Close()
	tt.SetLocale("en")
	tt.Frame()
	if !tt.HasText("Workspace") {
		t.Fatalf("missing current account in inspector: %v", tt.Texts())
	}
	publish := func() {
		b.changed(boardChange{kind: "accounts"})
		tt.Frame()
	}
	check := func(step string) {
		t.Helper()
		start := len(tt.Remakes())
		publish()
		for _, r := range tt.Remakes()[start:] {
			if r.Remade() && (strings.Contains(r.At, "intake_list.go") || strings.Contains(r.At, "sources_dialog.go")) {
				t.Errorf("%s rebuilt %d nodes at %s", step, r.Made, r.At)
			}
		}
	}
	check("identical response")
	b.sourceAccounts[1].Label = "Other organization"
	check("unrelated connector")
	b.sourceAccounts[0].Label = "Updated workspace"
	publish()
	if !tt.HasText("Updated workspace") || tt.HasText("Workspace") {
		t.Fatal("inspector missed account rename")
	}
	b.editSource(c, nil, service.LeadBot)
	tt.Frame()
	if !tt.HasText(catalog.In("en", "tasks_sources_target")) {
		t.Fatalf("missing source dialog: %v", tt.Texts())
	}
	active, ok := tt.Find("Updated workspace")
	if !ok {
		t.Fatal("missing account trigger")
	}
	tt.Press(active.Center(), 0)
	b.sourceAccounts[1].Label = "Another organization"
	check("unrelated connector while pressed")
	tt.Release(active.Center())
	tt.Frame()
	if !tt.HasText("Second account") {
		t.Fatalf("lost account press: %v", tt.Texts())
	}
	b.sourcePackages = []string{"example.integration"}
	publish()
	if !tt.HasText("Second account") {
		t.Fatal("a plugin update closed the account menu")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	b.sourceAccounts[0].Account = "renamed fallback"
	check("hidden account name")
	b.sourceAccounts[0].Label = ""
	publish()
	if !tt.HasText("renamed fallback") || tt.HasText("Updated workspace") {
		t.Fatal("missing account fallback")
	}
	b.sourceAccounts = nil
	publish()
	if tt.HasText("renamed fallback") || !tt.HasText(catalog.In("en", "tasks_sources_no_account")) {
		t.Fatalf("stale deleted account: %v", tt.Texts())
	}

	if len(tt.OwnedWrites())+len(tt.Untracked())+len(tt.StaticEffects())+len(tt.DisposedMemos()) != 0 {
		t.Fatalf("unexpected diagnostics: owned=%v untracked=%v static=%v disposed=%v", tt.OwnedWrites(), tt.Untracked(), tt.StaticEffects(), tt.DisposedMemos())
	}
}
