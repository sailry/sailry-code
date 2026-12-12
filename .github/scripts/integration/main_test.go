package main

import (
	"go/build"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func TestSelector(t *testing.T) {
	dir := t.TempDir()
	for name, source := range map[string]string{
		"ordinary_test.go":          "package fixture\nfunc TestOrdinary() {}",
		"named_integration_test.go": "package fixture\nfunc TestOrdinaryDespiteFilename() {}",
		"server_test.go":            "//go:build integration\n\npackage fixture\nfunc TestMain() {}\nfunc TestServer() {}\nfunc Testhelper() {}\nfunc (s suite) TestMethod() {}",
		"platform_test.go":          "//go:build darwin && integration\n\npackage fixture_test\nfunc TestDarwin() {}",
		"fixture_windows_test.go":   "//go:build integration\n\npackage fixture\nfunc TestWindows() {}",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for platform, want := range map[string]string{
		"linux":   "^(TestServer)$",
		"darwin":  "^(TestDarwin|TestServer)$",
		"windows": "^(TestServer|TestWindows)$",
	} {
		ctx := build.Default
		ctx.GOOS = platform
		got, err := selector(ctx, dir)
		if err != nil || got != want {
			t.Errorf("%s: selector = %q, %v, want %q", platform, got, err, want)
		}
	}
	if err := os.Remove(filepath.Join(dir, "server_test.go")); err != nil {
		t.Fatal(err)
	}
	ctx := build.Default
	ctx.GOOS = "linux"
	if pattern, err := selector(ctx, dir); err == nil {
		t.Fatalf("missing tagged tests yielded %q", pattern)
	}
}

func TestReleaseSelectors(t *testing.T) {
	for _, tc := range []struct {
		os, arch, pkg, name string
	}{
		{"linux", "amd64", "modules/code/ssh/service", "TestSftpIntegration"},
		{"linux", "amd64", "modules/code/databases/service", "TestServerDatabases"},
		{"linux", "amd64", "modules/code/git/service", "TestLinuxNativeGitReadScope"},
		{"linux", "amd64", "modules/code/git/node", "TestGitTransferDoesNotHoldWorkspaceEffects"},
		{"linux", "amd64", "modules/code/worktrees/node", "TestManagedWorktreeSubmoduleProtection"},
		{"linux", "amd64", "modules/code/terminal/service", "TestTerminalCapturedLoginEnvironmentIntegration"},
		{"linux", "amd64", "internal/assembly/codehost", "TestSSHTerminalIntegration"},
		{"windows", "amd64", "modules/code/git/service", "TestWindowsNativeGitBackgroundCommands"},
		{"darwin", "arm64", "modules/code/git/service", "TestNetworkGitIntegration"},
		{"darwin", "arm64", "modules/code/git/node", "TestOwnerPushPreservesRepositoryHooksAndSystemHelper"},
	} {
		ctx := build.Default
		ctx.GOOS, ctx.GOARCH, ctx.CgoEnabled = tc.os, tc.arch, false
		pattern, err := selector(ctx, filepath.Join("../../..", tc.pkg))
		if err != nil {
			t.Fatalf("%s %s: %v", tc.os, tc.pkg, err)
		}
		if ok, err := regexp.MatchString(pattern, tc.name); !ok || err != nil {
			t.Errorf("%s %s: %q did not select %s (%v)", tc.os, tc.pkg, pattern, tc.name, err)
		}
	}
}
