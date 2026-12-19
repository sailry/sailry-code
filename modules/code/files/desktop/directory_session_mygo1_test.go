//go:build mygo1

package desktop_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	fileproto "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestFilesTreeOfSessionWithoutProjectDoesNotReadOnIdleFrames(t *testing.T) {
	w := openFiles(t)
	provider := protocol.DefaultConversationProvider()
	provider.ID, provider.Name, provider.Enabled = protocol.NewProviderID(), "Unassigned Files fixture", true
	provider.Api, provider.Authentication, provider.Endpoint = protocol.ConversationModelApiChatCompletions, protocol.AuthenticationApiKey, "http://127.0.0.1:9/v1"
	model := protocol.DefaultConversationModel()
	model.ID, model.Context, model.Output = "fixture", 32000, 8000
	provider.DefaultModel, provider.Models = model.ID, []protocol.ConversationModel{model}
	secret := protocol.NewSecret("fixture-key")
	w.Do(protocol.Command{Kind: "save_provider", Data: protocol.CommandSaveProviderPayload{Provider: provider, Secret: &secret}})
	config := protocol.DefaultSessionConfig()
	config.Provider, config.Model, config.Effort = provider.ID, model.ID, model.DefaultEffort
	config.Mode, config.Permission = protocol.WorkModeCode, protocol.PermissionFull
	session := support.Result[protocol.Session](t, w.Do(protocol.Command{Kind: "create_session", Data: protocol.CommandCreateSessionPayload{Config: &config}}))
	if session.Project != nil || session.Worktree == (protocol.WorktreeID{}) {
		t.Fatalf("expected an unassigned session with its own workspace: %+v", session)
	}
	w.OpenSession(session.ID.String())
	var workspace *native.Project
	w.Await("the conversation did not resolve its own workspace", func() bool {
		workspace = w.App.Hooks.WorkspaceProject()
		return w.App.Page == native.ConversationPage && w.App.FocusedConversation() == session.ID.String() && workspace != nil && workspace.ID == session.Worktree.String()
	})
	var dispatched atomic.Int32
	w.Controller.OnDispatch(func(kind string) {
		if kind == "list_directory" {
			dispatched.Add(1)
		}
	})

	// Wait for the initial update to be delivered, not just for the connected
	// flag: the Client sets that flag before it dispatches observer callbacks.
	initial := make(chan struct{}, 1)
	release, err := w.Controller.ObserveWorkspace(w.Ctx, session.Worktree, false, func(update fileproto.Update) {
		if update.Kind == "files_changed" {
			select {
			case initial <- struct{}{}:
			default:
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	watching := func() bool {
		state, found := w.Controller.Workspace(session.Worktree, false)
		return found && state.Connected && state.Err == nil
	}
	ready, cancel := context.WithTimeout(w.Ctx, 10*time.Second)
	defer cancel()
	select {
	case <-initial:
	case <-ready.Done():
		t.Fatalf("the Node did not deliver its initial workspace observation: %v", ready.Err())
	}
	if dispatched.Load() != 0 {
		t.Fatal("the workspace was listed before Files was opened")
	}

	var reads, observers int
	host := workspace.FileDirectory
	workspace.FileDirectory.Observe = func(ctx context.Context) func() {
		observers++
		return host.Observe(ctx)
	}
	workspace.FileDirectory.Read = func(ctx context.Context, path string, after *fileproto.DirectoryCursor, done func(*ui.Context, fileproto.Directory, error)) {
		reads++
		if path != "" || after != nil {
			t.Errorf("the first worktree listing requested path %q, cursor %+v", path, after)
		}
		host.Read(ctx, path, after, done)
	}
	w.App.Navigate(native.FilesPage)
	w.App.RevealDetails()
	w.App.Notify()
	empty := support.Label("files_directory_empty")
	w.Await("the real Files page did not show the empty session directory", func() bool {
		return w.App.Page == native.FilesPage && w.Tester.HasText(empty)
	})
	release()
	for range 24 {
		w.Tester.Advance(time.Second / 60)
		w.Tester.Frame()
	}
	if sent := dispatched.Load(); reads != 1 || sent != 1 || observers != 1 || !watching() || !w.Tester.HasText(empty) {
		t.Fatalf("unchanged empty Files page: %d root reads, %d Node listings, %d observers, connected=%t, visible=%q",
			reads, sent, observers, watching(), w.Tester.Texts())
	}

	// Mutate the session worktree through the Node (bypassing Desktop UI
	// actions) so the mounted Files tree refreshes purely via its active
	// ObserveWorkspace subscription, without racing macOS FSEvents
	// kFSEventStreamEventIdSinceNow against an external os.WriteFile.
	const changed = "created-after-idle.txt"
	before, _ := w.Controller.Workspace(session.Worktree, false)
	w.Do(protocol.Command{Kind: "write_file", Data: protocol.CommandWriteFilePayload{
		Worktree: session.Worktree,
		Path:     changed,
		Text:     "A real workspace change\n",
	}})
	w.access(ui.RoleTreeItem, changed)
	after, _ := w.Controller.Workspace(session.Worktree, false)
	if reads <= 1 || dispatched.Load() <= 1 || !watching() || after.Revision <= before.Revision {
		t.Fatalf("the mounted Files tree did not re-read via workspace watch after file creation: reads=%d dispatched=%d watching=%t rev=%d->%d",
			reads, dispatched.Load(), watching(), before.Revision, after.Revision)
	}
	w.App.Navigate(native.ConversationPage)
	w.App.Notify()
	w.Await("leaving Files retained its directory observation", func() bool {
		_, observing := w.Controller.Workspace(session.Worktree, false)
		return !observing
	})
}
