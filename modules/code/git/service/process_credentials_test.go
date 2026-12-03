package git

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestProvisionedCredentialPushToPrivateRepository(t *testing.T) {
	binary, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git is unavailable")
	}
	dir := t.TempDir()
	repository, remotes, home := filepath.Join(dir, "workspace"), filepath.Join(dir, "server"), filepath.Join(dir, "user")
	for _, p := range []string{repository, remotes, home} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0"}
	git := func(root string, args ...string) string {
		cmd := exec.CommandContext(t.Context(), binary, args...)
		cmd.Dir = root
		cmd.Env = env
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v, %s", args[0], err, b)
		}
		return strings.TrimSpace(string(b))
	}
	git(remotes, "init", "--bare", "--initial-branch=main", "private.git")
	remote := filepath.Join(remotes, "private.git")
	git(remote, "config", "http.receivepack", "true")
	backend := filepath.Join(git(repository, "--exec-path"), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skip("smart HTTP backend unavailable")
	}
	git(repository, "init", "--initial-branch=main")
	git(repository, "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-m", "fixture")
	const password = "ephemeral-test-password"
	var accepted atomic.Int32
	var reflectError atomic.Bool
	serve := &cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + remotes, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=fixture"}}
	httpServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "fixture" || pass != password {
			w.Header().Set("WWW-Authenticate", `Basic realm="fixture"`)
			w.WriteHeader(401)
			return
		}
		accepted.Add(1)
		if reflectError.Load() {
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, "fixture error "+pass+" "+base64.StdEncoding.EncodeToString([]byte(user+":"+pass))+"\n")
			return
		}
		serve.ServeHTTP(w, r)
	}))
	defer httpServer.Close()
	cert := filepath.Join(repository, "ca.pem")
	b := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: httpServer.Certificate().Raw})
	if err := os.WriteFile(cert, b, 0600); err != nil {
		t.Fatal(err)
	}
	git(repository, "config", "http.sslCAInfo", cert)
	target := httpServer.URL + "/private.git"
	git(repository, "remote", "add", "origin", target)
	lookup := func(_ context.Context, url string, _ []protocol.ConnectorKind) (*native.ProcessCredential, error) {
		if url != target {
			t.Fatal("unadmitted repository requested a credential")
		}
		return &native.ProcessCredential{Username: "fixture", Password: protocol.NewSecret(password)}, nil
	}
	s := newService(t.Context(), Options{Environment: env}, lookup)
	result, err := s.network(t.Context(), repository, []string{"push", "origin", "HEAD:refs/heads/main"})
	if err != nil {
		t.Fatal(err, string(result.Stderr))
	}
	if accepted.Load() == 0 || git(remote, "rev-parse", "main") != git(repository, "rev-parse", "HEAD") {
		t.Fatal("authenticated push did not publish the commit")
	}
	if bytes.Contains(result.Stderr, []byte(password)) || bytes.Contains(result.Stdout, []byte(password)) {
		t.Fatal("credential in Git output")
	}
	reflectError.Store(true)
	failure, err := s.network(t.Context(), repository, []string{"push", "origin", "HEAD:refs/heads/main"})
	if err == nil || !strings.Contains(string(failure.Stderr), "fixture error") {
		t.Fatal("missing fixture rejection")
	}
	for _, sensitive := range []string{password, base64.StdEncoding.EncodeToString([]byte("fixture:" + password))} {
		if strings.Contains(string(failure.Stderr), sensitive) || strings.Contains(s.Output(repository), sensitive) {
			t.Fatal("Git exposed the configured credential in diagnostics")
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".git-credentials")); !os.IsNotExist(err) {
		t.Fatal("Git touched the global credential file")
	}
}

func TestScopedHelperEnforcesProcessAndRepository(t *testing.T) {
	bin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git is unavailable")
	}
	const repo = "https://repo.example.test/owner/scope.git"
	const pass = "scope-test-fixture"
	root := t.TempDir()
	lookup := func(context.Context, string, []protocol.ConnectorKind) (*native.ProcessCredential, error) {
		return &native.ProcessCredential{Username: "fixture", Password: protocol.NewSecret(pass)}, nil
	}
	pipe, err := openCredentialPipe(t.Context(), root, []string{"clone", repo, root}, lookup)
	if err != nil {
		t.Fatal(err)
	}
	defer pipe.close()
	fields := func(path string) string { return "protocol=https\nhost=repo.example.test\npath=" + path + "\n\n" }
	pipe.process.Store(1)
	pipe.markReady()
	// A separate process with the endpoint cannot act as this command's helper.
	unrelated := exec.CommandContext(t.Context(), pipe.binary, "--git-credential", pipe.endpoint, "get")
	unrelated.Stdin = strings.NewReader(fields("owner/scope.git"))
	output, _ := unrelated.Output()
	if len(output) != 0 {
		t.Fatal("unrelated process received credentials")
	}

	for _, tc := range []struct {
		path    string
		allowed bool
	}{{"owner/scope.git", true}, {"owner/other.git", false}} {
		args := append(helperArguments(pipe), "credential", "fill")
		git := exec.CommandContext(t.Context(), bin, args...)
		git.Dir = root
		git.Env = minimalGitTestEnv(root)
		input, err := git.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		var output, stderr bytes.Buffer
		git.Stdout = &output
		git.Stderr = &stderr
		if err := git.Start(); err != nil {
			t.Fatal(err)
		}
		pipe.process.Store(int64(git.Process.Pid))
		pipe.markReady()
		_, _ = io.WriteString(input, fields(tc.path))
		_ = input.Close()
		err = git.Wait()
		if tc.allowed != (err == nil) || tc.allowed != strings.Contains(output.String(), "password="+pass) {
			t.Fatalf("wrong per-repository helper decision %s: err=%v stdout=%q stderr=%q", tc.path, err, output.String(), stderr.String())
		}
	}
}

func TestScopedGitDoesNotUseGlobalCredentialHelper(t *testing.T) {
	bin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git is unavailable")
	}
	root := t.TempDir()
	fixture := filepath.Join(root, "credentials")
	if err := os.WriteFile(fixture, []byte("https://system:fixture@repo.example.test\n"), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"-c", "credential.helper=store --file=" + fixture}
	args = append(args, helperArguments(nil)...)
	args = append(args, "credential", "fill")
	cmd := exec.CommandContext(t.Context(), bin, args...)
	cmd.Dir = root
	cmd.Env = minimalGitTestEnv(root)
	cmd.Stdin = strings.NewReader("protocol=https\nhost=repo.example.test\npath=team/repo.git\n\n")
	out, err := cmd.Output()
	if err == nil || len(out) > 0 {
		t.Fatal("Git fell back to the system account")
	}
}

func minimalGitTestEnv(home string) []string {
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"USERPROFILE=" + home,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
	}
	for _, key := range []string{"SYSTEMROOT", "WINDIR", "COMSPEC", "TEMP", "TMP", "TMPDIR"} {
		if val := os.Getenv(key); val != "" {
			env = append(env, key+"="+val)
		}
	}
	return env
}

func TestCredentialPipeWaitsForProcessAndShortSocketPath(t *testing.T) {
	const repo = "https://repo.example.test/owner/race.git"
	const pass = "race-test-secret"
	base, err := os.MkdirTemp("", "sgt-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	deep := base
	if len(deep) < 74 {
		deep = filepath.Join(deep, strings.Repeat("d", 74-len(deep)))
	}
	if err := os.MkdirAll(deep, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", deep)
	lookup := func(context.Context, string, []protocol.ConnectorKind) (*native.ProcessCredential, error) {
		return &native.ProcessCredential{Username: "fixture", Password: protocol.NewSecret(pass)}, nil
	}
	pipe, err := openCredentialPipe(t.Context(), deep, []string{"clone", repo, deep}, lookup)
	if err != nil {
		t.Fatal(err)
	}
	dir := pipe.directory
	if filepath.Base(pipe.endpoint) != "c.sock" || !strings.HasPrefix(filepath.Base(dir), "sg-") {
		pipe.close()
		t.Fatalf("unexpected credential socket path: %s", pipe.endpoint)
	}
	if err := os.WriteFile(filepath.Join(dir, "extra"), []byte("x"), 0o600); err != nil {
		pipe.close()
		t.Fatal(err)
	}
	conn, err := net.Dial("unix", pipe.endpoint)
	if err != nil {
		pipe.close()
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, repo+"\n"); err != nil {
		_ = conn.Close()
		pipe.close()
		t.Fatal(err)
	}
	go func() {
		time.Sleep(20 * time.Millisecond)
		pipe.process.Store(int64(os.Getpid()))
		pipe.markReady()
	}()
	got, err := io.ReadAll(conn)
	_ = conn.Close()
	if err != nil || string(got) != "username=fixture\npassword="+pass+"\n" {
		pipe.close()
		t.Fatalf("early credential connection got %q, err %v", got, err)
	}
	pipe.close()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("credential pipe directory was not removed: %v", err)
	}
}

func TestRemoteGitRefusesMachineSSHTransport(t *testing.T) {
	root := t.TempDir()
	setup := exec.Command("git", "init", root)
	if err := setup.Run(); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "-C", root, "config", "core.sshCommand", "false").Run(); err != nil {
		t.Fatal(err)
	}
	// Any attempted SSH connection would use the local stub. The policy must
	// reject the transport itself before choosing an SSH implementation.
	lookup := func(context.Context, string, []protocol.ConnectorKind) (*native.ProcessCredential, error) {
		t.Fatal("SSH must not request an HTTPS credential")
		return nil, nil
	}
	runner := nativeRunner([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "SSH_AUTH_SOCK=" + filepath.Join(t.TempDir(), "unused-agent")}, "", lookup)
	for _, target := range []string{"ssh://git@fixture.invalid/owner/project", "git@fixture.invalid:owner/project"} {
		result, err := runner(t.Context(), root, []string{"ls-remote", target}, nil)
		if err == nil && result.ExitCode == 0 || !bytes.Contains(result.Stderr, []byte("transport 'ssh' not allowed")) {
			t.Fatalf("Git SSH transport for %q: exit=%d err=%v stderr=%q", target, result.ExitCode, err, result.Stderr)
		}
	}
}
