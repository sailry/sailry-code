package git

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"lukechampine.com/blake3"
)

func TestDiscardPreservesReplacementDirectory(t *testing.T) {
	root, repo, commit := fixture(t)
	file := filepath.Join(root, "file.txt")
	if err := os.Rename(file, file+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0755); err != nil {
		t.Fatal(err)
	}
	contents := map[string]string{
		".gitignore":             "*.local\n",
		"file.txt/new.txt":       "new",
		"file.txt/ignored.local": "ignored",
	}
	for name, text := range contents {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	revision, err := indexRevision(root, repo)
	if err != nil {
		t.Fatal(err)
	}
	s := New(Options{Run: func(_ context.Context, _ string, args []string, _ []byte) (CommandResult, error) {
		t.Fatalf("discard executed before checking the full selection: %v", args)
		return CommandResult{}, nil
	}})
	for _, action := range []protocol.GitAction{
		{Kind: "discard", Data: protocol.GitActionDiscardPayload{Paths: []string{"file.txt"}}},
		{Kind: "discard_all", Data: protocol.GitActionDiscardAllPayload{Paths: []string{"file.txt/new.txt", "file.txt"}}},
	} {
		input := protocol.CommandRunGitActionPayload{ExpectedIndex: revision, ExpectedHead: &commit, ExpectedBranch: ptr("main"), Action: action}
		requireFault(t, s.Action(t.Context(), root, input), protocol.ErrorCodeConflict)
		if got, err := indexRevision(root, repo); err != nil || got != revision {
			t.Fatalf("index changed after %s: %q %v", action.Kind, got, err)
		}
		for name, want := range contents {
			if body, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(body) != want {
				t.Fatalf("%s after %s = %q, %v", name, action.Kind, body, err)
			}
		}
	}
}

func TestBranchMutationRequiresCompleteWorktreeList(t *testing.T) {
	root, repo, commit := fixture(t)
	ref := plumbing.NewBranchReferenceName("other")
	if err := repo.Storer.SetReference(plumbing.NewHashReference(ref, plumbing.NewHash(commit))); err != nil {
		t.Fatal(err)
	}
	record := func(path, branch string) string {
		return "worktree " + path + "\x00HEAD " + commit + "\x00branch refs/heads/" + branch + "\x00\x00"
	}
	main := record(root, "main")
	many := main
	for i := 1; i <= 100; i++ {
		many += record(filepath.Join(root, fmt.Sprintf("tree-%d", i)), fmt.Sprintf("branch-%d", i))
	}
	for name, result := range map[string]CommandResult{
		"unrepresentable path": {Stdout: []byte(main + record(root+"\tlinked", "other"))},
		"display limit":        {Stdout: []byte(many + record(root+"-linked", "other"))},
		"capture limit":        {Stdout: []byte(main), Truncated: true},
	} {
		t.Run(name, func(t *testing.T) {
			s := New(Options{Run: func(_ context.Context, _ string, args []string, _ []byte) (CommandResult, error) {
				if strings.Join(args, " ") != "--git-dir=.git worktree list --porcelain -z" {
					t.Fatalf("unexpected command %v", args)
				}
				return result, nil
			}})
			_, err := s.RenameBranch(t.Context(), root, "other", "new", commit)
			requireFault(t, err, protocol.ErrorCodeConflict)
			err = s.DeleteBranch(t.Context(), root, protocol.CommandDeleteGitBranchPayload{Name: "other", Commit: commit, ExpectedHead: commit, ExpectedBranch: ptr("main")})
			requireFault(t, err, protocol.ErrorCodeConflict)
			if got, err := repo.Reference(ref, false); err != nil || got.Hash().String() != commit {
				t.Fatal(got, err)
			}
		})
	}
}

func TestBranchMutationsPreserveUnrelatedConfig(t *testing.T) {
	root, _, commit := fixture(t)
	path := filepath.Join(root, ".git", "config")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	unchanged := string(raw) + "[remote \"origin\"]\n\turl = https://example.test/fetch\n\tpushurl = https://example.test/push\n" +
		"[branch \"main\"]\n\tmerge = refs/heads/first\n\tmerge = refs/heads/last\n" +
		"[custom]\n\tvalue = one\n\tvalue = two\n"
	if err := os.WriteFile(path, []byte(unchanged+"[branch \"other\"]\n\tremote = origin\n\tmerge = refs/heads/topic\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s := New(Options{})
	if _, err := s.CreateBranch(t.Context(), root, "other", commit); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RenameBranch(t.Context(), root, "other", "renamed", commit); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || !strings.HasPrefix(string(data), unchanged) || !strings.Contains(string(data), "[branch \"renamed\"]") || !strings.Contains(string(data), "refs/heads/topic") {
		t.Fatalf("renamed config: %s %v", data, err)
	}
	err = s.DeleteBranch(t.Context(), root, protocol.CommandDeleteGitBranchPayload{Name: "renamed", Commit: commit, ExpectedHead: commit, ExpectedBranch: ptr("main")})
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != unchanged {
		t.Fatalf("remaining config: %s %v", data, err)
	}
}

func TestIndexUpdatesPreserveUnrelatedFlags(t *testing.T) {
	root, repo, commit := fixture(t)
	s := New(Options{})
	git := func(args ...string) string {
		t.Helper()
		out, err := s.command(t.Context(), root, args, nil, false)
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out.Stderr)
		}
		return strings.TrimSpace(string(out.Stdout))
	}
	git("update-index", "--assume-unchanged", "file.txt")
	writeWorktreeReadFixture(t, filepath.Join(root, "file.txt"), "private local settings")
	writeWorktreeReadFixture(t, filepath.Join(root, "other.txt"), "other")
	git("add", "--", "other.txt")
	revision, err := indexRevision(root, repo)
	if err != nil {
		t.Fatal(err)
	}
	checkFlags := func() {
		t.Helper()
		if got := git("ls-files", "-v", "--", "file.txt"); got != "h file.txt" {
			t.Fatalf("unrelated entry lost assume-unchanged: %q", got)
		}
	}
	checkFlags()
	result, err := s.UpdateIndex(t.Context(), root, protocol.CommandUpdateGitIndexPayload{Paths: []string{"other.txt"}, ExpectedIndex: revision, ExpectedHead: &commit, Operation: protocol.GitIndexChangeUnstage})
	if err != nil {
		t.Fatal(err)
	}
	checkFlags()
	if got := git("ls-files", "--", "other.txt"); got != "" {
		t.Fatal("unstage kept other.txt in index")
	}
	source := fmt.Sprintf("%x", blake3.Sum256([]byte("other")))
	if _, err := s.EditIndex(t.Context(), root, "other.txt", result.Revision, &commit, source, func(string) (string, error) { return "partial", nil }); err != nil {
		t.Fatal(err)
	}
	checkFlags()
	if got := git("show", ":other.txt"); got != "partial" {
		t.Fatalf("staged content: %q", got)
	}
	if leftover, err := filepath.Glob(filepath.Join(root, ".git", "sailry-index-*")); err != nil || len(leftover) > 0 {
		t.Fatalf("temporary index left behind: %v %v", leftover, err)
	}
}
