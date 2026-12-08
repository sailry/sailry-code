package git

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestChangesValidDirsCacheRejectsSymlinkEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks require elevated privileges on Windows")
	}
	root, _, _ := fixture(t)
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("top-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Nested legitimate directory + symlink pointing outside the repository root.
	nested := filepath.Join(root, "sub", "dir")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "b.txt"), []byte("b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}

	svc := New(Options{})
	changes, err := svc.Changes(context.Background(), root, protocol.CommandListGitChangesPayload{
		Target: &protocol.GitChangeTarget{Kind: "worktree", Data: protocol.GitChangeTargetWorktreePayload{Scope: protocol.GitDiffScopeAll}},
		Limit:  100,
	})
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	var sawA, sawB, sawSecret bool
	for _, item := range changes.Entries {
		switch item.Path {
		case "sub/dir/a.txt":
			sawA = true
		case "sub/dir/b.txt":
			sawB = true
		case "escape/secret.txt":
			sawSecret = true
		}
	}
	if !sawA || !sawB {
		t.Fatalf("expected nested untracked files sub/dir/{a,b}.txt, got %+v", changes.Entries)
	}
	if sawSecret {
		t.Fatalf("symlink escape leaked outside file into Changes: %+v", changes.Entries)
	}
	if _, err := safePath(root, "escape/secret.txt"); err == nil {
		t.Fatal("expected safePath to reject symlink escape")
	}
}
