//go:build integration

package integration_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	"github.com/sailry/sailry-code/internal/mobile/resources"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-code/internal/product"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

// Exercise the production resource view over an authenticated connection.
// The fixture has two independent changes and never contacts a Git remote.
func TestMobileGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git not installed")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	dir := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %q", args, err, b)
		}
		return strings.ReplaceAll(strings.TrimSpace(string(b)), "\r\n", "\n")
	}
	run("init", "-q", "-b", "main")
	run("config", "user.name", "Mobile Fixture")
	run("config", "user.email", "mobile@example.invalid")
	write := func(name, content string) { check(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0600)) }
	write("doc.md", "first\n")
	run("add", "doc.md")
	run("commit", "-qm", "Initial commit")
	run("branch", "testing")
	write("doc.md", "second\n")
	write("changes.txt", "extra\nmore\n")
	run("add", "changes.txt")

	n := nodetest.Start(t, filepath.Join(t.TempDir(), "node"), nodetest.NewScript(), native.Options{
		Assembly: codehost.Assembly(), SoftwareVersion: product.Version, Network: &sdktest.NetworkScope{Bind: "127.0.0.1:0"},
	})
	defer n.Stop(context.Background())
	nodetest.SeedDefaults(t, n, nodetest.SessionConfig(t, n, 200000, protocol.PermissionAsk))
	project := nodetest.Do[protocol.Project](t, n, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Git", Path: dir, Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})
	phone := filepath.Join(t.TempDir(), "phone")
	pair(t, ctx, n, phone)
	ctrl, err := wire.OpenLocal(ctx, phone, product.Version)
	check(t, err)
	defer ctrl.Close()
	saved, err := ctrl.Saved(ctx)
	check(t, err)
	if len(saved) != 1 {
		t.Fatal("missing paired host")
	}
	conn, err := ctrl.Connect(ctx, saved[0])
	check(t, err)
	defer conn.Close()
	info := overview(t, ctx, conn)
	scope := info.Project(project.ID.String())
	scope["worktrees"] = info.Worktrees
	updates := make(chan func(), 4)
	v := resources.New(ctx, conn, scope, "git", func(fn func()) { updates <- fn }, func() {})
	defer v.Close()
	screen := ui.NewTester(func() { v.Draw(ui.Current()) }, 390, 844)
	defer screen.Close()
	defer func() {
		for _, sites := range [][]string{screen.Untracked(), screen.OwnedWrites(), screen.StoreWrites(), screen.StaticEffects()} {
			if len(sites) != 0 {
				t.Errorf("unexpected mobile Git signal diagnostics: %v", sites)
			}
		}
	}()
	screen.SetInsets(48, 0, 34, 0)
	frame := func() { screen.Frame(); screen.Advance(320 * time.Millisecond); screen.Frame() }
	waitFor := func(label string, ready func() bool) {
		t.Helper()
		for !ready() {
			select {
			case fn := <-updates:
				fn()
				frame()
			case <-ctx.Done():
				t.Fatalf("missing %q in %v", label, screen.Texts())
			}
		}
	}
	wait := func(label string) {
		t.Helper()
		waitFor(label, func() bool { return slices.Contains(screen.Texts(), label) })
	}
	tap := func(role ui.AccessRole, label string) {
		t.Helper()
		item, ok := screen.AccessByRole(role, label)
		if !ok || item.Disabled {
			t.Fatalf("no enabled %q in %v", label, screen.Texts())
		}
		screen.ClickAt(item.Bounds.Center())
		frame()
	}
	frame()
	wait("doc.md")
	for _, text := range []string{"+1", "−1", "+2"} {
		if !slices.Contains(screen.Texts(), text) {
			t.Fatalf("missing %q from Git status: %v", text, screen.Texts())
		}
	}
	tap(ui.RoleTab, "History")
	wait("Initial commit")
	tap(ui.RoleButton, "Initial commit")
	wait("Commit details")
	tap(ui.RoleButton, "Close")
	tap(ui.RoleTab, "Branches")
	wait("testing")
	tap(ui.RoleTab, "Changes")
	tap(ui.RoleButton, "doc.md")
	wait("Stage file")
	tap(ui.RoleButton, "Stage file")
	tap(ui.RoleButton, "Confirm")
	wait("2 files")
	if paths := run("diff", "--cached", "--name-only"); paths != "changes.txt\ndoc.md" {
		t.Fatalf("unexpected index after staging: %q", paths)
	}
	tap(ui.RoleTextField, "Commit message")
	screen.Type("New commit")
	frame()
	tap(ui.RoleButton, "Commit staged changes")
	tap(ui.RoleButton, "Confirm commit")
	wait("Working tree clean")
	if subject := run("log", "-1", "--pretty=%s"); subject != "New commit" {
		t.Fatalf("unexpected commit subject: %q", subject)
	}
	tap(ui.RoleTab, "Trees")
	tap(ui.RoleButton, "Create worktree")
	tap(ui.RoleTextField, "Branch name")
	screen.Type("topic")
	frame()
	tap(ui.RoleButton, "Create worktree")
	tap(ui.RoleButton, "Confirm")
	// The editor itself exposes "topic" while the host is still creating the worktree.
	waitFor("topic in worktree list", func() bool {
		_, editing := screen.AccessByRole(ui.RoleTextField, "Branch name")
		return !editing && slices.Contains(screen.Texts(), "topic")
	})
	if trees := run("worktree", "list", "--porcelain"); !strings.Contains(trees, "branch refs/heads/topic") {
		t.Fatalf("missing linked worktree: %q", trees)
	}
}
