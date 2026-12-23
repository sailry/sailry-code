package git

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/sailry/sailry-harness/sdk/native/files"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func BenchmarkWorkspaceResourceRefresh(b *testing.B) {
	home := b.TempDir()
	b.Setenv("HOME", home)
	b.Setenv("XDG_CONFIG_HOME", home)
	b.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	b.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	makeRepo := func() string {
		root, err := filepath.EvalSymlinks(b.TempDir())
		if err != nil {
			b.Fatal(err)
		}
		if _, err := gogit.PlainInit(root, false); err != nil {
			b.Fatal(err)
		}
		for i := 0; i < 128; i++ {
			name := fmt.Sprintf("entry-%03d.txt", i)
			data := "abc\n"
			if i == 0 {
				data = strings.Repeat("0123456789abcdef\n", 1024)
			}
			if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
				b.Fatal(err)
			}
		}
		return root
	}
	root := makeRepo()
	ctx := context.Background()
	for _, kind := range []string{"directory", "status", "status-hit", "diff", "different-roots"} {
		b.Run(kind, func(b *testing.B) {
			roots := []string{root}
			if kind == "different-roots" {
				for i := 1; i < min(b.N, 64); i++ {
					roots = append(roots, makeRepo())
				}
			}
			now := time.Now()
			s := New(Options{Now: func() time.Time { return now }})
			f, err := files.OpenFiles(root, files.ManualFiles)
			if err != nil {
				b.Fatal(err)
			}
			defer f.Close()
			if kind == "status-hit" {
				if _, err := s.Status(ctx, root); err != nil {
					b.Fatal(err)
				}
			}
			runtime.GC()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				switch kind {
				case "directory":
					v, err := f.ListDirectory(ctx, "", nil)
					if err != nil || len(v.Entries) == 0 {
						b.Fatalf("directory: %d, %v", len(v.Entries), err)
					}
				case "diff":
					v, err := s.Diff(ctx, root, "entry-000.txt", protocol.GitDiffScopeUnstaged)
					if err != nil || len(v.Text) == 0 {
						b.Fatalf("diff: %d, %v", len(v.Text), err)
					}
				default:
					if kind != "status-hit" {
						now = now.Add(2 * time.Second)
					}
					v, err := s.Status(ctx, roots[i%len(roots)])
					if err != nil || len(v.Entries) != 128 {
						b.Fatalf("status: %d, %v", len(v.Entries), err)
					}
				}
			}
			b.StopTimer()
			if kind == "different-roots" {
				time.Sleep(1200 * time.Millisecond)
			}
			runtime.GC()
			runtime.ReadMemStats(&after)
			b.ReportMetric(float64(int64(after.HeapAlloc)-int64(before.HeapAlloc)), "live-delta-B")
			s.mu.Lock()
			b.ReportMetric(float64(len(s.statuses)), "cached-roots")
			s.mu.Unlock()
			runtime.KeepAlive(s)
			runtime.KeepAlive(f)
			runtime.KeepAlive(roots)
		})
	}
}

// Force a fresh snapshot each time. Most lines of a changed source file
// are unchanged across a typical edit, including both ends of each file.
func BenchmarkGitStatusLineCounts(b *testing.B) {
	home := b.TempDir()
	b.Setenv("HOME", home)
	b.Setenv("XDG_CONFIG_HOME", home)
	b.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	b.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root, err := filepath.EvalSymlinks(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	repo, err := gogit.PlainInit(root, false)
	if err != nil {
		b.Fatal(err)
	}
	work, err := repo.Worktree()
	if err != nil {
		b.Fatal(err)
	}
	const tracked = 24
	var common strings.Builder
	for i := range 1024 {
		fmt.Fprintf(&common, "var item%04d = %d\n", i, i)
	}
	write := func(i int, version string) string {
		name := fmt.Sprintf("entry-%02d.txt", i)
		text := common.String() + fmt.Sprintf("%d %s\n", i, version) + common.String()
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
			b.Fatal(err)
		}
		return name
	}
	for i := range tracked {
		if _, err := work.Add(write(i, "initial")); err != nil {
			b.Fatal(err)
		}
	}
	if _, err := work.Commit("Initial", &gogit.CommitOptions{Author: &object.Signature{Name: "Fixture", Email: "fixture@example.test", When: time.Unix(100, 0)}}); err != nil {
		b.Fatal(err)
	}
	for i := range tracked + 8 {
		write(i, "edited")
	}
	service := New(Options{})
	b.ReportAllocs()
	for b.Loop() {
		status, err := service.FreshStatus(b.Context(), root)
		if err != nil || len(status.Entries) != tracked+8 {
			b.Fatal(len(status.Entries), err)
		}
		for _, entry := range status.Entries {
			want := protocol.GitLineStats{Additions: 1, Deletions: 1}
			if entry.Untracked {
				want = protocol.GitLineStats{Additions: 2049}
			}
			if entry.Diff != want {
				b.Fatal(entry.Path, entry.Diff)
			}
		}
	}
}

func BenchmarkParseTruncatedStatus(b *testing.B) {
	const record = "? assets/generated/scene/frames/image-0001.png\x00"
	raw := []byte("# branch.oid (initial)\x00# branch.head main\x00" + strings.Repeat(record, (64*1024-64)/len(record)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got, err := ParseStatus(raw, true)
		if err != nil || len(got.Entries) != maxEntries || !got.Truncated || int(got.OmittedPaths) != 1+(64*1024-64)/len(record)-maxEntries {
			b.Fatalf("unexpected parse: %d, %d, %v", len(got.Entries), got.OmittedPaths, err)
		}
	}
}

// Asset exports often place small manifests ahead of medium-sized images.
// Use a deterministic status response so this measures content reads.
func BenchmarkGitStatusMixedSizes(b *testing.B) {
	home := b.TempDir()
	b.Setenv("HOME", home)
	b.Setenv("XDG_CONFIG_HOME", home)
	b.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	b.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root, err := filepath.EvalSymlinks(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	if _, err := gogit.PlainInit(root, false); err != nil {
		b.Fatal(err)
	}
	var status strings.Builder
	status.WriteString("# branch.oid (initial)\x00# branch.head master\x00")
	for i := range 10 {
		name := fmt.Sprintf("asset-%02d.bin", i)
		if err := os.WriteFile(filepath.Join(root, name), make([]byte, 1024<<i), 0600); err != nil {
			b.Fatal(err)
		}
		status.WriteString("? " + name + "\x00")
	}
	body := []byte(status.String())
	service := New(Options{Run: func(_ context.Context, _ string, args []string, _ []byte) (CommandResult, error) {
		if args[0] == "hash-object" {
			return CommandResult{ExitCode: 1}, nil
		}
		return CommandResult{Stdout: body}, nil
	}})
	b.ReportAllocs()
	for b.Loop() {
		got, err := service.FreshStatus(b.Context(), root)
		if err != nil || len(got.Entries) != 10 {
			b.Fatal(len(got.Entries), err)
		}
		for _, entry := range got.Entries {
			if entry.Diff != (protocol.GitLineStats{}) {
				b.Fatal(entry.Path, entry.Diff)
			}
		}
	}
}
