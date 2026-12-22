package desktop

import (
	"fmt"
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestProjectSharingKeepsPressedChoice(t *testing.T) {
	w := newWorkspace(t.Context(), func() bool { return true }, view.Services{})
	defer w.close()
	cat := i18n.New(workspaceLocales)
	ed := newEditorDraft(nil, "")
	ed.engine, ed.method, ed.sharingScope = "postgres", "ssh", "projects"
	ssh := sshChoice{ID: protocol.SshID{1}, Name: "Tunnel"}
	ed.sshID = ssh.ID.String()
	w.ssh = []sshChoice{ssh}
	w.projects = []protocol.Project{{ID: protocol.ProjectID{1}, Name: "Alpha"}, {ID: protocol.ProjectID{2}, Name: "Beta"}}
	w.changed(changeProfiles)
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		ui.Column().Style(s.Size(s.Fill)).Children(func() { w.renderEditorFields(c, ed) })
	}, 680, 1550, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, ReduceTransparency: true}})
	defer tt.Close()
	defer CheckDatabaseSignals(t, tt)
	tt.SetLocale("en")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Tunnel") {
		t.Fatal(tt.Texts())
	}
	press := func(update func(), want bool) {
		t.Helper()
		label, ok := tt.Find("Alpha")
		if !ok {
			t.Fatal(tt.Texts())
		}
		point := label.Center()
		tt.Press(point, 0)
		tt.Frame()
		w.projects = slices.Clone(w.projects)
		update()
		w.changed(changeProfiles)
		tt.Frame()
		tt.Release(point)
		tt.Frame()
		if slices.Contains(ed.projects, w.projects[0].ID) != want {
			t.Fatalf("checkbox press lost after refresh; selected %v", ed.projects)
		}
	}
	press(func() { w.projects[0].Path = "/moved" }, true)
	press(func() { w.projects[1].Name = "Gamma" }, false)
	if tt.HasText("Beta") || !tt.HasText("Gamma") {
		t.Fatal(tt.Texts())
	}
	press(func() { w.ssh = []sshChoice{{ID: ssh.ID, Name: "Changed tunnel"}} }, true)
	if ed.sshID != ssh.ID.String() || !tt.HasText("Changed tunnel") {
		t.Fatal(tt.Texts())
	}
	w.projects = nil
	w.changed(changeProfiles)
	tt.Frame()
	if !tt.HasText(cat.In("en", "db_sharing_empty")) || tt.HasText("Alpha") {
		t.Fatal(tt.Texts())
	}
}

func TestResultPagePressSurvivesProfileRefresh(t *testing.T) {
	w := newWorkspace(t.Context(), func() bool { return true }, view.Services{})
	defer w.close()
	cat := i18n.New(workspaceLocales)
	w.result = &protocol.DatabaseResultSet{Columns: []string{"Value"}}
	for i := range 51 {
		w.result.Rows = append(w.result.Rows, []protocol.DatabaseValue{{Kind: "text", Data: fmt.Sprintf("record %d", i+1)}})
	}
	w.epoch++
	w.changed(changeResults)
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		w.renderResults(c)
	}, 900, 600, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, ReduceTransparency: true}})
	defer tt.Close()
	defer CheckDatabaseSignals(t, tt)
	tt.SetLocale("en")
	tt.Frame()
	tt.Frame()
	next, ok := tt.Find("2")
	if !ok || !tt.HasText("record 1") || tt.HasText("record 51") {
		t.Fatal(tt.Texts())
	}
	tt.Press(next.Center(), 0)
	tt.Frame()
	w.changed(changeProfiles | changeResults)
	tt.Frame()
	tt.Release(next.Center())
	tt.Frame()
	tt.Frame()
	if w.page != 1 || !tt.HasText("record 51") || tt.HasText("record 1") {
		t.Fatalf("page %d: %q", w.page, tt.Texts())
	}
	if err := tt.Click("1"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if w.page != 0 || !tt.HasText("record 1") || tt.HasText("record 51") {
		t.Fatalf("page %d: %q", w.page, tt.Texts())
	}
}
