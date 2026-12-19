package git

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestPerfGitWorktree(t *testing.T) {
	files, tree, repeats := 10, 1000, 3
	switch os.Getenv("SAILRY_PERF") {
	case "quick":
	case "full", "soak":
		files, tree, repeats = 200, 20000, 5
	default:
		t.Skip("set SAILRY_PERF to quick, full or soak")
	}
	setting := func(key string, fallback, limit int) int {
		t.Helper()
		raw := os.Getenv(key)
		if raw == "" {
			return fallback
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > limit {
			t.Fatalf("%s must be between 1 and %d", key, limit)
		}
		return n
	}
	tree = setting("SAILRY_PERF_TREE", tree, 20000)
	files = setting("SAILRY_PERF_FILES", min(files, tree), min(tree, maxEntries))
	repeats = setting("SAILRY_PERF_REPEATS", repeats, 20)

	root, repo, _ := fixture(t)
	s := New(Options{})
	ctx := t.Context()
	// Replace the fixture's seed so the tracked tree has exactly the requested size.
	if err := os.Remove(filepath.Join(root, "file.txt")); err != nil {
		t.Fatal(err)
	}
	name := func(i int) string {
		return fmt.Sprintf("modules/m%02d/src/group%02d/item%05d.txt", i%20, i/20%10, i)
	}
	write := func(path, version string) {
		t.Helper()
		file := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		body := "item: " + path + "\nversion: " + version + "\nend\n"
		if err := os.WriteFile(file, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for i := range tree {
		write(name(i), "base")
	}
	// Stage in one native invocation, using the service's filtered Git environment.
	if _, err := s.command(ctx, root, []string{"add", "-A"}, nil, false); err != nil {
		t.Fatal(err)
	}
	work, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := work.Commit("Worktree baseline", &gogit.CommitOptions{Author: &object.Signature{Name: "Fixture", Email: "fixture@example.test", When: time.Unix(200, 0)}}); err != nil {
		t.Fatal(err)
	}
	for i := range files {
		write(name(i), "edited")
	}

	logSample := func(metric string, elapsed time.Duration) {
		value := float64(elapsed) / float64(time.Millisecond)
		t.Logf("PERF %s %.6f", metric, value)
	}
	for sample := range repeats {
		// Bypass the one-second status cache even for back-to-back samples.
		start := time.Now()
		status, err := s.FreshStatus(ctx, root)
		statusTime := time.Since(start)
		if err != nil {
			t.Fatal(err)
		}
		if status.Kind != protocol.RepositoryKindReady || status.Truncated || status.OmittedPaths != 0 || len(status.Entries) != files {
			t.Fatalf("status: kind=%s, truncated=%t, omitted=%d, entries=%d, want %d", status.Kind, status.Truncated, status.OmittedPaths, len(status.Entries), files)
		}
		want := make(map[string]bool, files)
		for i := range files {
			want[name(i)] = true
		}
		for _, entry := range status.Entries {
			if !want[entry.Path] || entry.Staged != nil || entry.Unstaged == nil || *entry.Unstaged != protocol.GitChangeKindModified || entry.Untracked || entry.Conflicted {
				t.Fatalf("unexpected status entry: %+v", entry)
			}
			delete(want, entry.Path)
		}

		path := name(sample % files)
		start = time.Now()
		diff, err := s.Diff(ctx, root, path, protocol.GitDiffScopeUnstaged)
		diffTime := time.Since(start)
		if err != nil {
			t.Fatal(err)
		}
		if diff.Path != path || diff.Scope != protocol.GitDiffScopeUnstaged || diff.Binary || diff.Truncated || diff.Additions != 1 || diff.Deletions != 1 ||
			!strings.Contains(diff.Text, " item: "+path+"\n-version: base\n+version: edited\n end\n") {
			t.Fatalf("unexpected diff: %+v", diff)
		}
		logSample("git_status_ms", statusTime)
		logSample("git_diff_ms", diffTime)
	}
}
