package desktop_test

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	terminal "github.com/sailry/sailry-code/modules/code/terminal/desktop"
	terminalnode "github.com/sailry/sailry-code/modules/code/terminal/node"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/node"
	terminalprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestProjectAndConversationTerminals(t *testing.T) {
	host := node.Assembly{Modules: []node.Module{terminalnode.Module()}}
	assembly := native.Assemble(terminal.Register)
	if len(assembly.WorkspacePages) != 0 || len(assembly.SettingsPages) != 1 || !assembly.HasPanelResource(native.Terminal) {
		t.Fatal("Terminal must contribute its panel and settings without a workspace page")
	}
	w := support.Open(t, host, assembly)
	mainPath, detailPath := t.TempDir(), t.TempDir()
	mainProject := w.CreateProject("Project terminal", mainPath)
	detailProject := w.CreateProject("Conversation terminal", detailPath)
	w.ProjectMenu(mainProject.Name)
	if err := w.Tester.ChooseMenuItem(support.Label("workspace_new_terminal")); err != nil {
		t.Fatal(err)
	}
	app := w.App
	var workspaceTerminal terminalprotocol.TerminalID
	w.Await("project right-click did not open one main terminal", func() bool {
		terminals := w.Controller.Snapshot().Terminals
		if len(terminals) != 1 || terminals[0].Status.Kind != "running" {
			return false
		}
		workspaceTerminal = terminals[0].ID
		id := workspaceTerminal.String()
		return app.Page == native.ConversationPage && slices.Equal(app.WorkspaceTerminalIDs(), []string{id}) && app.ActiveTerminal() == id && app.FocusedConversation() == "" && len(app.Panel.Tabs) == 0
	})
	var mainWorktree protocol.WorktreeID
	for _, tree := range w.Controller.Snapshot().Worktrees {
		if tree.Main && tree.Project != nil && *tree.Project == mainProject.ID {
			mainWorktree = tree.ID
			break
		}
	}
	if mainWorktree == (protocol.WorktreeID{}) {
		t.Fatal("the Node did not report the project's main worktree")
	}
	checkTerminalDirectory(w, workspaceTerminal, mainWorktree, mainPath)
	runPTY(w, workspaceTerminal, "code-project")

	session := w.OpenProjectSession(detailProject.ID)
	items := w.DetailsLauncherButtons()
	if len(items) != 1 || items[0].Name != support.Label("terminal") || items[0].Disabled {
		t.Fatalf("the conversation panel should offer one enabled Terminal item: %+v", items)
	}
	w.Click(items[0])
	var panelTerminal terminalprotocol.TerminalID
	w.Await("the conversation's Terminal entry did not open a distinct detail tab", func() bool {
		terminals := w.Controller.Snapshot().Terminals
		if len(terminals) != 2 || !app.PanelOpen || len(app.Panel.Tabs) != 1 || app.FocusedConversation() != session.ID.String() {
			return false
		}
		for _, info := range terminals {
			if info.ID != workspaceTerminal && info.Status.Kind == "running" && app.Panel.Active.Kind == native.Terminal && app.Panel.Active.ID == info.ID.String() {
				panelTerminal = info.ID
				return !app.HasWorkspaceTerminal(info.ID.String()) && slices.Equal(app.ConversationTabs(session.ID.String()), app.Panel.Tabs)
			}
		}
		return false
	})
	checkTerminalDirectory(w, panelTerminal, session.Worktree, detailPath)
	runPTY(w, panelTerminal, "code-detail")
	t.Run("LegacyCommands", func(t *testing.T) {
		legacy := *w
		legacy.T = t
		checkLegacyTerminalPackage(&legacy, mainProject.Name)
	})

	tab := native.PanelTab{Kind: native.Terminal, ID: panelTerminal.String()}
	checkOwnership := func() {
		t.Helper()
		var sidebarIDs []string
		for _, project := range app.Data.Projects {
			for _, item := range app.Sidebar.Actions.Terminals(project) {
				sidebarIDs = append(sidebarIDs, item.ID)
			}
		}
		if !slices.Equal(sidebarIDs, []string{workspaceTerminal.String()}) {
			t.Fatalf("sidebar terminals = %v, want only the independent project terminal %s", sidebarIDs, workspaceTerminal)
		}
		if !slices.Contains(app.ConversationTabs(session.ID.String()), tab) || app.HasWorkspaceTerminal(tab.ID) {
			t.Fatalf("terminal %s must remain in conversation %s and out of the main workspace", tab.ID, session.ID)
		}
	}
	checkOwnership()
	w.OpenProjectSession(mainProject.ID)
	if slices.Contains(app.Panel.Tabs, tab) || !app.HasPanelTab(tab) {
		t.Fatalf("leaving the conversation did not park its terminal: %v", app.Panel.Tabs)
	}
	checkOwnership()
	checkTerminalDirectory(w, panelTerminal, session.Worktree, detailPath)
	w.OpenSession(session.ID.String())
	w.Await("returning to the conversation did not restore the terminal tab", func() bool {
		return app.PanelOpen && app.Panel.Active == tab
	})
	checkOwnership()
	requestClose := func() {
		t.Helper()
		var bounds ui.Rect
		w.Await("the Terminal tab is absent from the strip", func() bool {
			for _, entry := range w.Tester.AccessAll() {
				if entry.Role == ui.RoleButton && entry.Name == support.Label("terminal") && inDetailsStrip(w, entry) {
					bounds = entry.Bounds
					return true
				}
			}
			return false
		})
		w.Tester.RightClickAt(ui.Point{X: bounds.X + bounds.W/2, Y: bounds.Y + bounds.H/2})
		if err := w.Tester.ChooseMenuItem(support.Label("close")); err != nil {
			t.Fatal(err)
		}
		w.Tester.MoveTo(ui.Point{X: 1, Y: 1})
		w.Await("closing a live terminal did not ask for confirmation", func() bool {
			return w.Tester.HasText(support.Label("workspace_close_terminal"))
		})
	}
	requestClose()
	if err := w.Tester.Click(support.Label("settings_cancel")); err != nil {
		t.Fatal(err)
	}
	w.Tester.Frame()
	checkTerminalDirectory(w, panelTerminal, session.Worktree, detailPath)
	requestClose()
	if err := w.Tester.Click(support.Label("close")); err != nil {
		t.Fatal(err)
	}
	w.Await("the confirmed close did not end the PTY and fold the last tab", func() bool {
		for _, info := range w.Controller.Snapshot().Terminals {
			if info.ID == panelTerminal && info.Status.Kind != "closed" {
				return false
			}
		}
		return !app.HasPanelTab(tab) && !app.PanelOpen
	})
	// Close the parked project PTY while the Node can still persist its exit.
	app.Sidebar.Actions.CloseTerminal(workspaceTerminal.String())
	w.Await("the project terminal remained running after close", func() bool {
		for _, info := range w.Controller.Snapshot().Terminals {
			if info.ID == workspaceTerminal && info.Status.Kind != "closed" {
				return false
			}
		}
		return !app.HasWorkspaceTerminal(workspaceTerminal.String())
	})
}

func TestDirectionalSplitStartsWorkspaceTerminal(t *testing.T) {
	w := support.Open(t, node.Assembly{Modules: []node.Module{terminalnode.Module()}}, native.Assemble(terminal.Register))
	folder := t.TempDir()
	pr := w.CreateProject("Split fixture", folder)
	session := w.OpenProjectSession(pr.ID)
	w.Tester.Resize(1560, 860)
	w.Tester.Frame()
	if err := w.Tester.Click(support.Label("composer")); err != nil {
		t.Fatal(err)
	}
	w.Tester.Frame()
	w.Tester.Key(ui.Cmd|ui.Shift, ui.KeyRight)
	name := support.Label("workspace_new_terminal")
	w.Await("missing terminal split choice", func() bool {
		return w.Tester.HasText(name) && w.Tester.HasText(support.Label("workspace_new_session"))
	})
	if len(w.Controller.Snapshot().Terminals) != 0 {
		t.Fatal("opening the picker created a terminal")
	}
	w.Tester.Advance(500 * time.Millisecond)
	w.Tester.Frame()
	if err := w.Tester.Click(name); err != nil {
		t.Fatal(err)
	}
	var id terminalprotocol.TerminalID
	w.Await("split did not start one terminal", func() bool {
		terms := w.Controller.Snapshot().Terminals
		if len(terms) != 1 || terms[0].Status.Kind != "running" {
			return false
		}
		id = terms[0].ID
		return w.App.ActiveTerminal() == id.String() && len(w.App.Panel.Tabs) == 0
	})
	checkTerminalDirectory(w, id, session.Worktree, folder)
	runPTY(w, id, "directional-split")
	w.App.Sidebar.Actions.CloseTerminal(id.String())
	w.Await("closing the split did not restore the session", func() bool {
		return !w.App.HasWorkspaceTerminal(id.String()) && w.App.FocusedConversation() == session.ID.String()
	})
}

func checkTerminalDirectory(w *support.Window, id terminalprotocol.TerminalID, worktree protocol.WorktreeID, path string) {
	w.T.Helper()
	want, err := filepath.EvalSymlinks(path)
	if err != nil {
		w.T.Fatal(err)
	}
	for _, info := range w.Controller.Snapshot().Terminals {
		if info.ID != id {
			continue
		}
		if info.Status.Kind != "running" || info.Worktree == nil || *info.Worktree != worktree || info.Directory == nil || info.Ssh != nil || info.Tool != nil {
			w.T.Fatalf("terminal %s is not a running local shell in worktree %s: %+v", id, worktree, info)
		}
		if resolved, err := filepath.EvalSymlinks(*info.Directory); err != nil || resolved != want {
			w.T.Fatalf("terminal %s started in %q (%v), want %q", id, *info.Directory, err, want)
		}
		return
	}
	w.T.Fatalf("the Node is missing terminal %s", id)
}

func runPTY(w *support.Window, id terminalprotocol.TerminalID, marker string) {
	w.T.Helper()
	body, err := json.Marshal(map[string]any{"kind": "inspect_terminal", "data": map[string]any{"terminal": id}})
	if err != nil {
		w.T.Fatal(err)
	}
	var inspect protocol.Command
	if err := json.Unmarshal(body, &inspect); err != nil {
		w.T.Fatalf("decode inspect_terminal: %v", err)
	}
	w.Await("the terminal did not take keyboard focus", func() bool {
		// The split container can hold focus through its Terminal heading
		// before the grid attaches. Only the grid accepts typed input.
		active, _ := w.Tester.TextInputActive()
		return active && w.Tester.Focused(support.Label("terminal"))
	})
	w.Tester.Type("[ -t 0 ] && [ -t 1 ] && echo " + marker + "-$((6*7))")
	w.Tester.Key(0, ui.KeyEnter)
	w.Await("the Node PTY did not execute the command typed in "+id.String(), func() bool {
		out := w.Do(inspect)
		if out.Kind != "terminal_snapshot" {
			w.T.Fatalf("inspect_terminal returned %q", out.Kind)
		}
		body, err := json.Marshal(out.Data)
		if err != nil {
			w.T.Fatal(err)
		}
		var snapshot struct {
			Screen struct {
				VT *struct{ Bytes terminalprotocol.Bytes } `json:"vt"`
			} `json:"screen"`
		}
		if err := json.Unmarshal(body, &snapshot); err != nil {
			w.T.Fatal(err)
		}
		return snapshot.Screen.VT != nil && strings.Contains(string(snapshot.Screen.VT.Bytes), marker+"-42")
	})
}

// The resource strip sits in the window band above the details card.
func inDetailsStrip(w *support.Window, entry ui.AccessInfo) bool {
	b := entry.Bounds
	return w.InDetails(entry) && b.Y >= 0 && b.Y+b.H <= native.HeaderHeight
}
