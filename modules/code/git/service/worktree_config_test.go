package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestServiceReadWorktreeConfig(t *testing.T) {
	main, repository, commit := fixture(t)
	common := filepath.Join(main, ".git")
	linked, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	admin := filepath.Join(common, "worktrees", "linked")
	if err := os.MkdirAll(admin, 0700); err != nil {
		t.Fatal(err)
	}
	for path, value := range map[string]string{
		filepath.Join(linked, ".git"):     "gitdir: " + filepath.ToSlash(admin) + "\n",
		filepath.Join(admin, "gitdir"):    filepath.ToSlash(filepath.Join(linked, ".git")) + "\n",
		filepath.Join(admin, "commondir"): "../..\n",
		filepath.Join(admin, "HEAD"):      "ref: refs/heads/linked\n",
		filepath.Join(linked, "file.txt"): "one\nlinked\nthree\n",
		filepath.Join(admin, "config.worktree"): "[core]\n\tworktree = " + filepath.ToSlash(linked) + "\n" +
			"[branch \"linked\"]\n\tmerge = refs/heads/actual\n[filter \"Fixture.Driver\"]\n\tclean = fixture-filter-program\n",
	} {
		writeWorktreeReadFixture(t, path, value)
	}
	if err := repository.Storer.SetReference(plumbing.NewHashReference("refs/heads/linked", plumbing.NewHash(commit))); err != nil {
		t.Fatal(err)
	}
	checkout, err := gogit.PlainOpenWithOptions(linked, &gogit.PlainOpenOptions{EnableDotGitCommonDir: true})
	if err != nil {
		t.Fatal(err)
	}
	worktree, err := checkout.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	linkedBlob, err := worktree.Add("file.txt")
	if err != nil {
		t.Fatal(err)
	}
	mainBlob := plumbing.ComputeHash(plumbing.BlobObject, []byte("one\ntwo\nthree\n"))
	mainIndex, err := indexRevision(main, repository)
	if err != nil {
		t.Fatal(err)
	}
	linkedIndex, err := indexRevision(linked, checkout)
	if err != nil || linkedIndex == "absent" || linkedIndex == mainIndex {
		t.Fatal(linkedIndex, err)
	}
	writeWorktreeReadFixture(t, filepath.Join(common, "config"), "[core]\n\trepositoryformatversion = 1\n\tbare = false\n"+
		"[extensions]\n\tworktreeConfig = true\n[branch \"linked\"]\n\tremote = origin\n\tmerge = refs/heads/base\n")

	for _, test := range []struct{ root, gitDir, branch, index string }{
		{main, common, "main", mainIndex},
		{linked, admin, "linked", linkedIndex},
	} {
		t.Run(test.branch, func(t *testing.T) {
			const config = "local\x00core.repositoryformatversion\n1\x00local\x00extensions.worktreeconfig\ntrue\x00" +
				"local\x00branch.linked.remote\norigin\x00local\x00branch.linked.merge\nrefs/heads/base\x00"
			status := "# branch.oid " + commit + "\x00# branch.head " + test.branch + "\x00"
			runner := func(ctx context.Context, root string, args []string, _ []byte) (CommandResult, error) {
				read, _ := ctx.Value(gitReadKey{}).(bool)
				if root != test.root || !read {
					return CommandResult{}, fmt.Errorf("unexpected Git read at %q", root)
				}
				switch {
				case slices.Contains(args, "rev-parse") && args[0] == "--git-dir=.git":
					return CommandResult{Stdout: []byte(test.gitDir + "\n" + common + "\n" + root + "\n")}, nil
				case slices.Contains(args, "config") && args[0] == "--git-dir=.git":
					cfg := config
					if root == linked {
						cfg += "worktree\x00branch.linked.merge\nrefs/heads/actual\x00worktree\x00filter.Fixture.Driver.clean\nfixture-filter-program\x00"
					}
					return CommandResult{Stdout: []byte(cfg)}, nil
				case slices.Equal(args, StatusArgs(nil)):
					if root == linked {
						return CommandResult{ExitCode: 128}, nil
					}
					return CommandResult{Stdout: []byte(status)}, nil
				case slices.Equal(args, StatusArgs([]string{"Fixture.Driver"})) && root == linked:
					return CommandResult{Stdout: fmt.Appendf([]byte(status), "1 M. N... 100644 100644 100644 %s %s file.txt\x00", mainBlob, linkedBlob)}, nil
				case slices.Contains(args, "stash"):
					return CommandResult{}, nil
				default:
					return CommandResult{}, fmt.Errorf("unexpected Git arguments: %v", args)
				}
			}
			s := New(Options{Run: runner})
			got, err := s.Status(context.Background(), test.root)
			if err != nil || got.Kind != protocol.RepositoryKindReady ||
				!sameString(got.Head, &commit) || !sameString(got.Branch, &test.branch) || !sameString(got.IndexRevision, &test.index) {
				t.Fatalf("inspect_git = %+v, %v", got, err)
			}
			if test.root == linked {
				if len(got.Entries) != 1 {
					t.Fatalf("linked status = %+v", got.Entries)
				}
				entry := got.Entries[0]
				if entry.Path != "file.txt" || entry.Staged == nil || *entry.Staged != protocol.GitChangeKindModified ||
					entry.StagedDiff != (protocol.GitLineStats{Additions: 1, Deletions: 1}) {
					t.Fatalf("linked status = %+v", entry)
				}
			}
			branches, err := s.Branches(context.Background(), test.root)
			if err != nil || branches.Kind != protocol.RepositoryKindReady ||
				!sameString(branches.Current, &test.branch) || len(branches.Entries) != 2 || !sameString(branches.Sync.HeadSummary, ptr("Initial commit")) {
				t.Fatalf("list_git_branches = %+v, %v", branches, err)
			}
			if test.root == linked && !sameString(branches.Sync.Upstream, ptr("origin/actual")) {
				t.Fatalf("linked upstream = %v", branches.Sync.Upstream)
			}
			if strings.Contains(s.Output(test.root), "fixture-filter-program") {
				t.Fatal("Git output exposed config values")
			}
		})
	}
}

func TestServiceReadWorktreeConfigGuards(t *testing.T) {
	for _, name := range []string{"unsupported_extension", "outside_worktree", "bare_worktree", "invalid_marker", "changed_HEAD", "changed_index"} {
		t.Run(name, func(t *testing.T) {
			root, _, commit := fixture(t)
			admin := filepath.Join(root, ".git")
			config := "[core]\n\trepositoryformatversion = 0\n[extensions]\n\tworktreeConfig = true\n"
			top := root
			switch name {
			case "unsupported_extension":
				config = "[core]\n\trepositoryformatversion = 1\n[extensions]\n\tworktreeConfig = true\n\trefStorage = reftable\n"
			case "outside_worktree":
				top = t.TempDir()
				writeWorktreeReadFixture(t, filepath.Join(admin, "config.worktree"), "[core]\n\tworktree = "+filepath.ToSlash(top)+"\n")
			case "bare_worktree":
				writeWorktreeReadFixture(t, filepath.Join(admin, "config.worktree"), "[core]\n\tbare = true\n")
			case "invalid_marker":
				root = filepath.Join(root, "nested")
				admin = filepath.Join(root, ".git")
				if err := os.MkdirAll(admin, 0700); err != nil {
					t.Fatal(err)
				}
			}
			writeWorktreeReadFixture(t, filepath.Join(admin, "config"), config)
			statusCalls := 0
			s := New(Options{Run: func(_ context.Context, _ string, args []string, _ []byte) (CommandResult, error) {
				switch {
				case name == "bare_worktree" && slices.Contains(args, "rev-parse"):
					return CommandResult{ExitCode: 128}, nil
				case name != "unsupported_extension" && name != "invalid_marker" && slices.Contains(args, "rev-parse"):
					return CommandResult{Stdout: []byte(admin + "\n" + admin + "\n" + top + "\n")}, nil
				case name == "outside_worktree" || name == "bare_worktree" || name == "unsupported_extension" || name == "invalid_marker":
					return CommandResult{}, fmt.Errorf("unexpected Git command: %v", args)
				case slices.Contains(args, "config"):
					return CommandResult{Stdout: []byte("local\x00core.repositoryformatversion\n0\x00local\x00extensions.worktreeconfig\ntrue\x00")}, nil
				case slices.Equal(args, StatusArgs(nil)):
					statusCalls++
					var err error
					if name == "changed_HEAD" {
						err = os.WriteFile(filepath.Join(admin, "HEAD"), []byte("ref: refs/heads/unborn\n"), 0600)
					} else {
						index := filepath.Join(admin, "index")
						from, to := index, index+".saved"
						if statusCalls%2 == 0 {
							from, to = to, from
						}
						err = os.Rename(from, to)
					}
					return CommandResult{Stdout: []byte("# branch.oid " + commit + "\x00# branch.head main\x00")}, err
				default:
					return CommandResult{}, fmt.Errorf("unexpected Git arguments: %v", args)
				}
			}})
			switch name {
			case "unsupported_extension", "outside_worktree", "bare_worktree", "invalid_marker":
				_, statusErr := s.Status(context.Background(), root)
				_, branchErr := s.Branches(context.Background(), root)
				for _, err := range []error{statusErr, branchErr} {
					switch name {
					case "unsupported_extension":
						requireFault(t, err, protocol.ErrorCodeUnavailable)
						if !strings.Contains(err.Error(), "refstorage") {
							t.Fatal(err)
						}
					case "invalid_marker":
						requireFault(t, err, protocol.ErrorCodeNotFound)
					default:
						requireFault(t, err, protocol.ErrorCodeInvalidRequest)
					}
				}
			case "changed_index":
				got, err := s.Status(context.Background(), root)
				if err != nil || statusCalls != 2 || got.IndexRevision == nil {
					t.Fatalf("%d status calls, status=%+v, err=%v, want 2 calls and snapshot", statusCalls, got, err)
				}
				statusCalls = 0
				_, err = s.FreshStatus(context.Background(), root)
				var f *protocol.Fault
				if !errors.As(err, &f) || f.Code != protocol.ErrorCodeConflict || f.GitInspectionReason != protocol.GitInspectionIndexChanged || statusCalls != 4 {
					t.Fatalf("%d FreshStatus calls, fault %+v, want 4 calls and conflict/index_changed", statusCalls, f)
				}
			default:
				_, err := s.Status(context.Background(), root)
				var f *protocol.Fault
				if !errors.As(err, &f) || f.Code != protocol.ErrorCodeConflict || f.GitInspectionReason != protocol.GitInspectionHeadChanged || statusCalls != 2 {
					t.Fatalf("%d status calls, fault %+v, want 2 calls and conflict/head_changed", statusCalls, f)
				}
			}
		})
	}
}

func writeWorktreeReadFixture(t *testing.T, path, value string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestServiceMutationsWorktreeConfig(t *testing.T) {
	for _, version := range []string{"0", "1"} {
		t.Run("repositoryformatversion_"+version, func(t *testing.T) {
			root, _, commit := fixture(t)
			admin := filepath.Join(root, ".git")
			cfg := "[core]\n\trepositoryformatversion = " + version + "\n\tbare = false\n[extensions]\n\tworktreeConfig = true\n"
			writeWorktreeReadFixture(t, filepath.Join(admin, "config"), cfg)

			s := New(Options{})
			ctx := context.Background()

			created, err := s.CreateBranch(ctx, root, "feat/wt-test", commit)
			if err != nil || created.Name != "feat/wt-test" {
				t.Fatalf("CreateBranch with worktreeConfig failed: %+v, %v", created, err)
			}

			status, err := s.Status(ctx, root)
			if err != nil || status.IndexRevision == nil {
				t.Fatalf("Status failed: %+v, %v", status, err)
			}
			switched, err := s.SwitchBranch(ctx, root, protocol.CommandSwitchGitBranchPayload{
				Name:           "feat/wt-test",
				Commit:         commit,
				ExpectedIndex:  *status.IndexRevision,
				ExpectedHead:   status.Head,
				ExpectedBranch: status.Branch,
			})
			if err != nil || switched.Name != "feat/wt-test" {
				t.Fatalf("SwitchBranch with worktreeConfig failed: %+v, %v", switched, err)
			}

			renamed, err := s.RenameBranch(ctx, root, "feat/wt-test", "feat/wt-renamed", commit)
			if err != nil || renamed.Name != "feat/wt-renamed" {
				t.Fatalf("RenameBranch with worktreeConfig failed: %+v, %v", renamed, err)
			}

			// Switch back to main so we can delete feat/wt-renamed.
			status, err = s.Status(ctx, root)
			if err != nil || status.IndexRevision == nil {
				t.Fatalf("Status after rename failed: %+v, %v", status, err)
			}
			if _, err := s.SwitchBranch(ctx, root, protocol.CommandSwitchGitBranchPayload{
				Name:           "main",
				Commit:         commit,
				ExpectedIndex:  *status.IndexRevision,
				ExpectedHead:   status.Head,
				ExpectedBranch: status.Branch,
			}); err != nil {
				t.Fatalf("SwitchBranch back to main failed: %v", err)
			}

			if err := s.DeleteBranch(ctx, root, protocol.CommandDeleteGitBranchPayload{
				Name:           "feat/wt-renamed",
				Commit:         commit,
				ExpectedHead:   commit,
				ExpectedBranch: ptr("main"),
			}); err != nil {
				t.Fatalf("DeleteBranch with worktreeConfig failed: %v", err)
			}

			// Ensure extensions.worktreeConfig was preserved in .git/config.
			rawCfg, err := os.ReadFile(filepath.Join(admin, "config"))
			if err != nil || !strings.Contains(strings.ToLower(string(rawCfg)), "worktreeconfig") {
				t.Fatalf("extensions.worktreeConfig was lost from .git/config: %q, err=%v", string(rawCfg), err)
			}

			// Verify staging an untracked file works via s.NewWatchFilter on worktreeConfig repos.
			if err := os.WriteFile(filepath.Join(root, "untracked.txt"), []byte("hello\n"), 0o644); err != nil {
				t.Fatalf("write untracked: %v", err)
			}
			status, err = s.Status(ctx, root)
			if err != nil || status.IndexRevision == nil {
				t.Fatalf("Status before stage failed: %+v, %v", status, err)
			}
			if _, err := s.stage(ctx, root, protocol.CommandUpdateGitIndexPayload{
				Paths:         []string{"untracked.txt"},
				ExpectedIndex: *status.IndexRevision,
				ExpectedHead:  status.Head,
			}); err != nil {
				t.Fatalf("stage untracked file on worktreeConfig repo failed: %v", err)
			}

			// Verify transferRepositories resolves HTTPS remote URLs on worktreeConfig repos.
			if _, err := s.command(ctx, root, []string{"remote", "add", "origin", "https://github.com/example/repo.git"}, nil, false); err != nil {
				t.Fatalf("git remote add failed: %v", err)
			}
			urls := transferRepositories(ctx, root, []string{"fetch", "origin"}, s.openWorktreeConfig)
			if !urls["https://github.com/example/repo.git"] {
				t.Fatalf("transferRepositories missed origin URL on worktreeConfig repo: %+v", urls)
			}
		})
	}
}
