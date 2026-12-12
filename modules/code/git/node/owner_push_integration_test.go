//go:build integration && darwin

package gitnode

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"charm.land/fantasy"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	gitservice "github.com/sailry/sailry-code/modules/code/git/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	process "github.com/sailry/sailry-harness/sdk/native/process"
	p "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	wire "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

// Git re-executes the host binary to read the per-transfer credential pipe.
func TestMain(m *testing.M) {
	if handled, err := gitservice.RunCredentialHelper(os.Args[1:], os.Stdin, os.Stdout); handled {
		if err != nil {
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

func TestOwnerPushPreservesRepositoryHooksAndSystemHelper(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	home := t.TempDir()
	env := process.NewEnvironment([]string{"HOME=" + home, "PATH=" + os.Getenv("PATH")})
	script := nodetest.NewScript(nodetest.Step{ID: "terminal-push", Tool: "run_command", Arguments: nodetest.Arguments(map[string]any{
		"command": "git push origin HEAD:refs/heads/agent-push", "access": "unrestricted", "description": "Push the fixture branch",
	})}, nodetest.Step{})
	host, err := native.StartWithOptions(ctx, filepath.Join(t.TempDir(), "profile"), native.Options{Assembly: native.Assembly{Modules: []native.Module{Module()}}, Environment: &env, MCP: sdktest.MCPOptions(),
		Model: func(context.Context, sdktest.Binding) (fantasy.LanguageModel, error) { return script, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Stop(context.Background())
	root, head := nodetest.GitProject(t, map[string]string{"fixture.txt": "acceptance"})
	remoteDir := filepath.Join(t.TempDir(), "private.git")
	gitRun := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	gitRun(root, "init", "--bare", remoteDir)
	gitRun(remoteDir, "config", "http.receivepack", "true")
	backend := &cgi.Handler{Path: filepath.Join(gitRun(root, "--exec-path"), "git-http-backend"), Env: []string{"GIT_PROJECT_ROOT=" + filepath.Dir(remoteDir), "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=test-bot"}}
	const pass = "synthetic-fixture-service-credential"
	var expected atomic.Value
	expected.Store("fixture-owner")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "test-bot" || p != expected.Load().(string) {
			w.Header().Set("WWW-Authenticate", "Basic realm=fixture")
			w.WriteHeader(401)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	defer server.Close()
	cert := filepath.Join(root, "ca.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	gitRun(root, "config", "http.sslCAInfo", cert)
	const remote = "origin"
	gitRun(root, "remote", "add", remote, server.URL+"/private.git")
	gitRun(root, "config", "push.default", "current")
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	helper := filepath.Join(home, "fixture-helper")
	write(helper, "#!/bin/sh\nif test \"$1\" = get; then echo username=test-bot; echo password=fixture-owner; echo get >> \"$HOME/calls\"; fi\n")
	gitRun(root, "config", "--file", filepath.Join(home, ".gitconfig"), "credential.helper", "")
	gitRun(root, "config", "--file", filepath.Join(home, ".gitconfig"), "--add", "credential.helper", helper)
	hook := filepath.Join(root, ".git", "hooks", "pre-push")
	if err := os.MkdirAll(filepath.Dir(hook), 0700); err != nil {
		t.Fatal(err)
	}
	write(hook, "#!/bin/sh\necho push >> .git/hook-calls\n")
	project := nodetest.Do[wire.Project](t, host, wire.Command{Kind: "register_project", Data: wire.CommandRegisterProjectPayload{Name: "Private push", Path: root}})
	worktree := nodetest.MainWorktree(t, host, project.ID)
	push := func() {
		cmd := func(kind string, data any) wire.Output {
			v := nodetest.Dispatch(t, host, host.ID(), wire.NewRequest(host.ID(), wire.Command{Kind: kind, Data: data}))
			if v.Fault != nil {
				t.Fatal(kind, v.Fault)
			}
			return v.Output
		}
		status := cmd("inspect_git", p.CommandInspectGitPayload{Worktree: worktree}).Data.(p.GitStatus)
		name := remote
		cmd("run_git_action", p.CommandRunGitActionPayload{Worktree: worktree, ExpectedIndex: *status.IndexRevision, ExpectedHead: status.Head, ExpectedBranch: status.Branch, Action: p.GitAction{Kind: "push", Data: p.GitActionPushPayload{Remote: &name}}})
		if ref := gitRun(remoteDir, "rev-parse", *status.Branch); ref != head {
			t.Fatal("pushed ref mismatch", ref, head)
		}
	}
	push()
	origin, _ := url.Parse(server.URL)
	if _, err := sdktest.Inspect(host).ConnectBuiltInSecretAccount(ctx, p.ConnectorKindGitHub, pass, origin.Host, "test-bot"); err != nil {
		t.Fatal(err)
	}
	expected.Store(pass)
	gitRun(root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", "second")
	head = gitRun(root, "rev-parse", "HEAD")
	push()
	session := nodetest.ProjectSession(t, host, project.ID, wire.PermissionAsk)
	_, results := nodetest.Turn(t, host, session, "Publish the test branch", 20*time.Second, func(wire.ConversationApproval) {})
	response := results["terminal-push"]
	if response == nil || response.Status != sdktest.ToolSuccess || strings.Contains(string(response.Result.Value), pass) {
		t.Fatal("the admitted terminal transfer failed or disclosed a credential", response)
	}
	if ref := gitRun(remoteDir, "rev-parse", "refs/heads/agent-push"); ref != head {
		t.Fatal("terminal push did not publish the requested commit", ref)
	}
	// A local owner's SSH transport still uses its configured command.
	// The fixture serves the bare repository through upload-pack without a network.
	ownerSSH := filepath.Join(home, "owner-ssh")
	write(ownerSSH, "#!/bin/sh\nexec /usr/bin/git-upload-pack \""+remoteDir+"\"\n")
	gitRun(root, "config", "--file", filepath.Join(home, ".gitconfig"), "core.sshCommand", ownerSSH)
	gitRun(root, "remote", "add", "owner-ssh", "ssh://fixture.invalid/private")
	gitRun(remoteDir, "update-ref", "refs/tags/authenticated-owner", head)
	listed := nodetest.Dispatch(t, host, host.ID(), wire.NewRequest(host.ID(), nodetest.DecodeCommand(t, "list_git_remote_tags", map[string]any{"worktree": worktree, "remote": "owner-ssh"})))
	if listed.Fault != nil {
		t.Fatal("owner SSH transport", listed.Fault)
	}

	for path, want := range map[string]string{filepath.Join(home, "calls"): "get\n", filepath.Join(root, ".git", "hook-calls"): "push\npush\npush\n"} {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("wrong invocation count for %s: %q, %v", filepath.Base(path), got, err)
		}
	}
}
