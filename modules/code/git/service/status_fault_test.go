package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestStatusDriverTimeout(t *testing.T) {
	root, repo, commit := fixture(t)
	cfg, err := repo.Config()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Raw.Section("filter").Subsection("example").SetOption("clean", "private-filter-command")
	if err := repo.SetConfig(cfg); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name            string
		strict, stalled bool
	}{
		{name: "recover"},
		{name: "both commands stall", stalled: true},
		{name: "fresh read keeps full filter budget", strict: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				calls := 0
				s := New(Options{Run: func(ctx context.Context, _ string, args []string, _ []byte) (CommandResult, error) {
					calls++
					if calls == 1 {
						if !slices.Equal(args, StatusArgs(nil)) {
							t.Fatalf("unexpected status command: %v", args)
						}
						<-ctx.Done()
						return CommandResult{}, ctx.Err()
					}
					if calls > 2 || tc.strict || ctx.Err() != nil || !slices.Equal(args, StatusArgs([]string{"example"})) {
						t.Fatalf("unexpected status retry: %v, %v", args, ctx.Err())
					}
					if tc.stalled {
						<-ctx.Done()
						return CommandResult{}, ctx.Err()
					}
					return CommandResult{Stdout: []byte("# branch.oid " + commit + "\x00# branch.head main\x00? new.txt\x00")}, nil
				}})
				s.stats = 0
				status, err := s.readStatus(t.Context(), root, tc.strict)
				if strings.Contains(s.Output(root), "private-filter-command") {
					t.Fatal("status exposed the configured filter command")
				}
				if tc.strict || tc.stalled {
					var f *protocol.Fault
					if !errors.As(err, &f) || f.Code != protocol.ErrorCodeBusy || f.GitInspectionReason != protocol.GitInspectionDeadlineExceeded || time.Since(start) != readTimeout {
						t.Fatalf("deadline: elapsed=%s, fault=%+v", time.Since(start), f)
					}
					return
				}
				if err != nil || calls != 2 || time.Since(start) >= readTimeout || len(status.Entries) != 1 || !status.Entries[0].Untracked || status.Entries[0].Path != "new.txt" {
					t.Fatalf("retry: calls=%d, elapsed=%s, status=%+v, err=%v", calls, time.Since(start), status, err)
				}
			})
		})
	}
}

func TestInspectGitResamplesChangingMetadata(t *testing.T) {
	for _, reason := range []protocol.GitInspectionReason{protocol.GitInspectionIndexChanged, protocol.GitInspectionHeadChanged} {
		for _, continuous := range []bool{false, true} {
			name := string(reason) + "/settled"
			if continuous {
				name = string(reason) + "/continuous"
			}
			t.Run(name, func(t *testing.T) {
				root, repo, commit := fixture(t)
				index := filepath.Join(root, ".git", "index")
				calls := 0
				service := New(Options{Run: func(_ context.Context, _ string, args []string, _ []byte) (CommandResult, error) {
					if !slices.Equal(args, StatusArgs(nil)) {
						return CommandResult{}, errors.New("unexpected Git command")
					}
					calls++
					branch, staged := "main", ""
					if calls == 2 {
						if reason == protocol.GitInspectionHeadChanged {
							branch = "(detached)"
						} else {
							staged = "1 D. N... 100644 000000 000000 abc def file.txt\x00"
						}
					}
					if calls == 1 || continuous {
						var err error
						if reason == protocol.GitInspectionHeadChanged {
							ref := commit
							if calls == 2 {
								ref = "ref: refs/heads/main"
							}
							err = os.WriteFile(filepath.Join(root, ".git", "HEAD"), []byte(ref+"\n"), 0o600)
						} else if calls == 1 {
							err = os.Rename(index, index+".previous")
						} else {
							err = os.Rename(index+".previous", index)
						}
						if err != nil {
							return CommandResult{}, err
						}
					}
					return CommandResult{Stdout: []byte("# branch.oid " + commit + "\x00# branch.head " + branch + "\x00" + staged)}, nil
				}})
				status, err := service.Status(t.Context(), root)
				if calls != 2 {
					t.Fatalf("inspect_git ran %d status commands: %v", calls, err)
				}
				if continuous && reason == protocol.GitInspectionHeadChanged {
					var fault *protocol.Fault
					if !errors.As(err, &fault) || fault.Code != protocol.ErrorCodeConflict || fault.GitInspectionReason != reason {
						t.Fatalf("persistent metadata changes: %v", err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				revision, err := indexRevision(root, repo)
				if err != nil || status.IndexRevision == nil || *status.IndexRevision != revision ||
					(reason == protocol.GitInspectionHeadChanged && status.Branch != nil) ||
					(reason == protocol.GitInspectionIndexChanged && (len(status.Entries) != 1 || status.Entries[0].Staged == nil)) {
					t.Fatalf("inspect_git did not return the new snapshot: %+v, %v", status, err)
				}
			})
		}
	}
}

func TestInspectGitRejectsUnverifiedResample(t *testing.T) {
	root, _, commit := fixture(t)
	for _, tc := range []struct {
		name, headers string
		runErr        error
		code          protocol.ErrorCode
		reason        protocol.GitInspectionReason
	}{
		{"stale commit", "# branch.oid " + strings.Repeat("1", 40) + "\x00# branch.head (detached)\x00", nil, protocol.ErrorCodeConflict, protocol.GitInspectionHeadChanged},
		{"stale branch", "# branch.oid " + commit + "\x00# branch.head main\x00", nil, protocol.ErrorCodeConflict, protocol.GitInspectionHeadChanged},
		{"missing branch", strings.Repeat("# branch.oid "+commit+"\x00", 2), nil, protocol.ErrorCodeUnavailable, protocol.GitInspectionIncompleteHeaders},
		{"runner not found", "", os.ErrNotExist, protocol.ErrorCodeNotFound, protocol.GitInspectionStatusCommandFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headPath := filepath.Join(root, ".git", "HEAD")
			if err := os.WriteFile(headPath, []byte("ref: refs/heads/main\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			calls := 0
			s := New(Options{Run: func(_ context.Context, _ string, args []string, _ []byte) (CommandResult, error) {
				if !slices.Equal(args, StatusArgs(nil)) {
					return CommandResult{}, errors.New("unexpected Git command")
				}
				calls++
				if calls == 1 {
					err := os.WriteFile(headPath, []byte(commit+"\n"), 0o600)
					return CommandResult{Stdout: []byte("# branch.oid " + commit + "\x00# branch.head main\x00")}, err
				}
				return CommandResult{Stdout: []byte(tc.headers)}, tc.runErr
			}})
			_, err := s.Status(t.Context(), root)
			var f *protocol.Fault
			if !errors.As(err, &f) || f.Code != tc.code || f.GitInspectionReason != tc.reason || calls != 2 {
				t.Fatalf("%d status calls, fault %+v, want 2 calls and %s/%s", calls, f, tc.code, tc.reason)
			}
		})
	}
}

func TestInspectGitFailureDiagnostics(t *testing.T) {
	const localCause = "could not start in /private/worktree"
	const stderr = "fatal: unexpected object /private/entry"
	for _, tc := range []struct {
		name, message string
		prepare       func(*testing.T, string)
		result        CommandResult
		runErr        error
		code          protocol.ErrorCode
		reason        protocol.GitInspectionReason
	}{
		{
			name: "nonregular index", message: "expected a bounded regular Git index",
			prepare: func(t *testing.T, root string) {
				index := filepath.Join(root, ".git", "index")
				if err := os.Remove(index); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(index, 0o700); err != nil {
					t.Fatal(err)
				}
			},
			code: protocol.ErrorCodeInvalidRequest, reason: protocol.GitInspectionIndexReadFailed,
		},
		{
			name: "runner error", message: "Git repository operation failed: " + localCause,
			runErr: errors.New(localCause), code: protocol.ErrorCodeUnavailable, reason: protocol.GitInspectionStatusCommandFailed,
		},
		{
			name: "Git exited", message: "Git operation failed (exit 128)",
			result: CommandResult{ExitCode: 128, Stderr: []byte(stderr)}, code: protocol.ErrorCodeInvalidRequest, reason: protocol.GitInspectionStatusNonzeroExit,
		},
		{
			name: "path encoding", message: "Git status contains unsupported path encoding",
			result: CommandResult{Stdout: []byte("? /private/\xff\x00"), InvalidUTF8: true}, code: protocol.ErrorCodeUnavailable, reason: protocol.GitInspectionUnsupportedEncoding,
		},
		{
			name: "cancelled", message: "Git read cancelled", runErr: context.Canceled, code: protocol.ErrorCodeCancelled,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, _, _ := fixture(t)
			if tc.prepare != nil {
				tc.prepare(t, root)
			}
			service := New(Options{Run: func(_ context.Context, _ string, args []string, _ []byte) (CommandResult, error) {
				if !slices.Equal(args, StatusArgs(nil)) {
					t.Errorf("unexpected Git args: %q", args)
				}
				return tc.result, tc.runErr
			}})
			_, err := service.Status(t.Context(), root)
			var fault *protocol.Fault
			if !errors.As(err, &fault) || fault.Code != tc.code || fault.GitInspectionReason != tc.reason || fault.Message != tc.message {
				t.Fatalf("inspect_git failure = %#v, %v", fault, err)
			}
			if tc.result.ExitCode != 0 && !strings.Contains(service.Output(root), stderr) {
				t.Fatal("native stderr is missing from the local Git output")
			}
		})
	}
}

func TestFreshStatusRetriesIndexChurn(t *testing.T) {
	if readTimeout != 20*time.Second || statBudget != 3*time.Second || statusRetryBackoff != 25*time.Millisecond {
		t.Fatalf("unexpected timeouts: read=%s stat=%s backoff=%s", readTimeout, statBudget, statusRetryBackoff)
	}
	for _, tc := range []struct {
		name      string
		churns    int
		wantCalls int
		wantErr   bool
	}{
		{name: "settles on third retry", churns: 3, wantCalls: 4, wantErr: false},
		{name: "persistent churn fails after three retries", churns: 4, wantCalls: 4, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, repo, commit := fixture(t)
			index := filepath.Join(root, ".git", "index")
			original, err := os.ReadFile(index)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			service := New(Options{Run: func(_ context.Context, _ string, args []string, _ []byte) (CommandResult, error) {
				if !slices.Equal(args, StatusArgs(nil)) {
					return CommandResult{}, errors.New("unexpected Git command")
				}
				calls++
				if calls <= tc.churns {
					if calls%2 == 1 {
						err = os.Remove(index)
					} else {
						err = os.WriteFile(index, original, 0o600)
					}
					if err != nil {
						return CommandResult{}, err
					}
				}
				return CommandResult{Stdout: []byte("# branch.oid " + commit + "\x00# branch.head main\x001 M. N... 100644 100644 100644 abc def file.txt\x00")}, nil
			}})
			started := time.Now()
			status, err := service.FreshStatus(t.Context(), root)
			elapsed := time.Since(started)
			if calls != tc.wantCalls {
				t.Fatalf("FreshStatus ran %d status commands, want %d (err=%v)", calls, tc.wantCalls, err)
			}
			if elapsed < 3*statusRetryBackoff {
				t.Fatalf("FreshStatus did not apply 25ms retry backoff: elapsed=%s", elapsed)
			}
			if tc.wantErr {
				var fault *protocol.Fault
				if !errors.As(err, &fault) || fault.Code != protocol.ErrorCodeConflict || fault.GitInspectionReason != protocol.GitInspectionIndexChanged {
					t.Fatalf("FreshStatus persistent churn = %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			revision, err := indexRevision(root, repo)
			if err != nil || status.IndexRevision == nil || *status.IndexRevision != revision || len(status.Entries) != 1 {
				t.Fatalf("FreshStatus snapshot = %+v, err=%v", status, err)
			}
		})
	}
}

func TestInspectGitLineStatsSubDeadline(t *testing.T) {
	root, _, commit := fixture(t)
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("one\nchanged\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	service := New(Options{Run: func(ctx context.Context, _ string, args []string, _ []byte) (CommandResult, error) {
		if slices.Contains(args, "hash-object") {
			<-ctx.Done()
			return CommandResult{}, ctx.Err()
		}
		if slices.Equal(args, StatusArgs(nil)) {
			return CommandResult{Stdout: []byte("# branch.oid " + commit + "\x00# branch.head main\x001 .M N... 100644 100644 100644 abc def file.txt\x00? added.txt\x00")}, nil
		}
		return CommandResult{}, errors.New("unexpected Git command")
	}})
	if err := os.WriteFile(filepath.Join(root, "added.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Outer context has 300ms; lineStats sub-deadline caps at <=150ms so status still succeeds.
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	status, err := service.FreshStatus(ctx, root)
	if err != nil {
		t.Fatalf("FreshStatus failed when lineStats timed out: %v", err)
	}
	if len(status.Entries) != 2 {
		t.Fatalf("entries = %+v", status.Entries)
	}
	for _, entry := range status.Entries {
		if entry.StagedDiff != (protocol.GitLineStats{}) || !entry.UnstagedDiff.Truncated || !entry.Diff.Truncated {
			t.Fatalf("expected uncounted unstaged/total stats and zero staged stats for %s, got %+v", entry.Path, entry)
		}
	}
}

func TestReadGitDiffConcurrentDeletionAndErrorMapping(t *testing.T) {
	t.Run("deleted file and directory-replaced-by-file render deletion diff", func(t *testing.T) {
		root, r, _ := fixture(t)
		nested := filepath.Join(root, "nested", "deep")
		if err := os.MkdirAll(nested, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(nested, "gone.txt"), []byte("alpha\nbeta\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		w, err := r.Worktree()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Add("nested/deep/gone.txt"); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(filepath.Join(root, "nested")); err != nil {
			t.Fatal(err)
		}
		// Replace parent directory "nested" with a regular file in the working tree.
		if err := os.WriteFile(filepath.Join(root, "nested"), []byte("replacement file\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		s := fixtureService()
		diff, err := s.Diff(t.Context(), root, "nested/deep/gone.txt", protocol.GitDiffScopeUnstaged)
		if err != nil {
			t.Fatalf("Diff failed on deleted nested file: %v", err)
		}
		if diff.Deletions != 2 || diff.Additions != 0 || !strings.Contains(diff.Text, "-alpha\n-beta\n") {
			t.Fatalf("unexpected deletion diff: %+v", diff)
		}
		if !isWorktreeFileGone(&protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: "missing"}, filepath.Join(root, "nested", "deep", "gone.txt")) {
			t.Fatal("expected concurrent ErrorCodeNotFound from worktree open to be treated as deleted file")
		}
	})

	t.Run("missing worktree, missing blob, deadline, and unknown revisions map cleanly", func(t *testing.T) {
		root, r, _ := fixture(t)
		s := fixtureService()

		// Missing worktree root -> ErrorCodeNotFound + GitInspectionWorktreeOpenFailed
		_, err := s.Diff(t.Context(), filepath.Join(t.TempDir(), "absent"), "file.txt", protocol.GitDiffScopeAll)
		var f *protocol.Fault
		if !errors.As(err, &f) || f.Code != protocol.ErrorCodeNotFound || f.GitInspectionReason != protocol.GitInspectionWorktreeOpenFailed {
			t.Fatalf("missing worktree diff = %#v (%v)", f, err)
		}

		// Deadline exceeded -> ErrorCodeBusy + GitInspectionDeadlineExceeded
		expired, cancel := context.WithDeadline(t.Context(), time.Unix(0, 0))
		defer cancel()
		_, err = s.Diff(expired, root, "file.txt", protocol.GitDiffScopeAll)
		if !errors.As(err, &f) || f.Code != protocol.ErrorCodeBusy || f.GitInspectionReason != protocol.GitInspectionDeadlineExceeded {
			t.Fatalf("expired diff = %#v (%v)", f, err)
		}

		// Invalid scope -> ErrorCodeInvalidRequest
		_, err = s.Diff(t.Context(), root, "file.txt", protocol.GitDiffScope("invalid"))
		requireFault(t, err, protocol.ErrorCodeInvalidRequest)

		// Unknown revision -> ErrorCodeNotFound; invalid revision syntax -> ErrorCodeInvalidRequest
		if _, err := resolve(r, "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef"); !errors.As(err, &f) || f.Code != protocol.ErrorCodeNotFound {
			t.Fatalf("unknown commit revision = %#v (%v)", f, err)
		}
		if _, err := resolve(r, "HEAD~99"); !errors.As(err, &f) || f.Code != protocol.ErrorCodeNotFound {
			t.Fatalf("unknown ancestor revision = %#v (%v)", f, err)
		}
		if _, err := resolve(r, "HEAD~notanumber"); !errors.As(err, &f) || f.Code != protocol.ErrorCodeInvalidRequest {
			t.Fatalf("invalid revision syntax = %#v (%v)", f, err)
		}

		// Missing loose blob in index -> ErrorCodeNotFound (never ErrorCodeUnavailable)
		idx, err := r.Storer.Index()
		if err != nil {
			t.Fatal(err)
		}
		idx.Entries[0].Hash = plumbing.NewHash("1111111111111111111111111111111111111111")
		if err := r.Storer.SetIndex(idx); err != nil {
			t.Fatal(err)
		}
		_, err = s.Diff(t.Context(), root, "file.txt", protocol.GitDiffScopeUnstaged)
		requireFault(t, err, protocol.ErrorCodeNotFound)
	})
}

func TestInspectGitWithoutHome(t *testing.T) {
	root, _, commit := fixture(t)
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	var result CommandResult
	service := New(Options{Run: func(ctx context.Context, dir string, args []string, _ []byte) (CommandResult, error) {
		if dir != root || ctx.Value(gitReadKey{}) != true {
			t.Fatalf("unexpected Git scope: %q", dir)
		}
		if slices.Contains(args, "config") {
			if !slices.Contains(args, "--name-only") {
				t.Fatalf("read config values: %q", args)
			}
			return result, nil
		}
		if !slices.Equal(args, StatusArgs(nil)) {
			t.Fatalf("unexpected command: %q", args)
		}
		return CommandResult{Stdout: []byte("# branch.oid " + commit + "\x00# branch.head main\x00")}, nil
	}})
	result = CommandResult{ExitCode: 1}
	if _, err := service.FreshStatus(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	result = CommandResult{Stdout: []byte("filter.my.lfs.clean\x00filter.my.lfs.required\x00")}
	if drivers, err := service.nativeFilterDrivers(t.Context(), root); err != nil || !slices.Equal(drivers, []string{"my.lfs"}) {
		t.Fatalf("drivers %v: %v", drivers, err)
	}
	result.Truncated = true
	if _, err := service.nativeFilterDrivers(t.Context(), root); err == nil {
		t.Fatal("accepted truncated filter config")
	}
}
