package gitnode_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	gitnode "github.com/sailry/sailry-code/modules/code/git/node"
	worktreesnode "github.com/sailry/sailry-code/modules/code/worktrees/node"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/process"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	protocol "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestGitAndWorktreesCallNativeModule(t *testing.T) {
	t.Parallel()
	repoDir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repoDir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("hello\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "initial")

	environment := process.NewEnvironment(os.Environ())
	owner, err := native.StartWithOptions(t.Context(), filepath.Join(t.TempDir(), "profile"), native.Options{
		Assembly:    native.Assembly{Modules: []native.Module{gitnode.Module(), worktreesnode.Module()}},
		Environment: &environment,
		MCP:         sdktest.MCPOptions(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })

	project := nodetest.Command(t, owner, protocol.Command{
		Kind: "create_project",
		Data: protocol.ProjectsDraft{
			Name: "GitNativeCall", Path: repoDir,
			Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
		},
	}).Data.(protocol.Project)

	var worktree protocol.WorktreeID
	for _, wt := range nodetest.Snapshot(t, owner).Worktrees {
		if wt.Project != nil && *wt.Project == project.ID && wt.Main {
			worktree = wt.ID
			break
		}
	}
	if worktree == (protocol.WorktreeID{}) {
		t.Fatal("missing main worktree")
	}

	call := func(module, action string, readOnly bool, input map[string]any) json.RawMessage {
		t.Helper()
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		out := nodetest.Command(t, owner, protocol.Command{
			Kind: nativeprotocol.CallNativeModule,
			Data: &nativeprotocol.NativeModuleCall{
				Module:   module,
				Scope:    nativeprotocol.NativeModuleScopeProfile,
				Action:   action,
				ReadOnly: readOnly,
				Input:    raw,
			},
		})
		res, ok := out.Data.(*nativeprotocol.NativeModuleResult)
		if !ok || res == nil {
			t.Fatalf("%s/%s: unexpected output %T", module, action, out.Data)
		}
		return res.Output
	}

	statusRaw := call("git", "inspect_git", true, map[string]any{"worktree": worktree})
	var status struct {
		Kind   string `json:"kind"`
		Branch string `json:"branch"`
	}
	if err := json.Unmarshal(statusRaw, &status); err != nil || status.Kind != "ready" || status.Branch != "main" {
		t.Fatalf("inspect_git via CallNativeModule = %s (err=%v)", statusRaw, err)
	}

	wtRaw := call("worktrees", "list_worktrees", true, map[string]any{"worktree": worktree})
	var wtOut struct {
		Entries []map[string]any `json:"entries"`
	}
	if err := json.Unmarshal(wtRaw, &wtOut); err != nil || len(wtOut.Entries) == 0 {
		t.Fatalf("list_worktrees via CallNativeModule = %s (err=%v)", wtRaw, err)
	}
}
