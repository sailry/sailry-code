package desktop

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/codecmd"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestFailedInspectionWatch(t *testing.T) {
	for _, tc := range []struct {
		code   protocol.ErrorCode
		reason protocol.GitInspectionReason
		label  string
	}{
		{protocol.ErrorCodeUnavailable, protocol.GitInspectionWorktreeOpenFailed, "git_inspection_failed"},
		{protocol.ErrorCodePermissionDenied, protocol.GitInspectionIndexReadFailed, "git_index_denied"},
	} {
		t.Run(string(tc.reason), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := repositoryFor(t, &native.WorkspaceData{})
				defer p.release()
				var change func()
				p.host.Observe = func(_ context.Context, notify func()) (func(), error) {
					change = notify
					return func() {}, nil
				}
				posts := make(chan func(*ui.Context), 4)
				p.host.Post = func(run func(*ui.Context)) { posts <- run }
				advance := func(d time.Duration) {
					time.Sleep(d)
					synctest.Wait()
					for len(posts) > 0 {
						(<-posts)(nil)
					}
				}
				p.host.PublishStatus = func(protocol.GitStatus, bool) {}
				p.host.LocationNotice = func() string { return tc.label }
				p.host.Fault = func(err error) (protocol.ErrorCode, string) { return err.(*protocol.Fault).Code, err.Error() }
				var finish func(*ui.Context, protocol.Output, error)
				reads := 0
				p.host.Read = func(_ context.Context, cmd protocol.Command, done func(*ui.Context, protocol.Output, error)) {
					if _, action, _ := codecmd.ActionOf(cmd); action != "inspect_git" {
						t.Fatalf("unexpected read: %s", action)
					}
					reads++
					finish = done
				}
				fail := func() {
					finish(nil, protocol.Output{}, &protocol.Fault{Code: tc.code, GitInspectionReason: tc.reason})
					if p.readReported["git-status"] != tc.label || p.gitWritable() {
						t.Fatal("inspection failure lost or repo writable")
					}
				}
				p.frame(false)
				fail()
				change()
				advance(750 * time.Millisecond)
				if reads != 2 {
					t.Fatal("the first change did not promptly recheck the repository")
				}
				fail()
				for range 10 {
					change()
					advance(3 * time.Second)
					if p.loading["git-status"] {
						fail()
					}
				}
				if reads != 4 {
					t.Errorf("ten watch pulses over 30 seconds produced %d inspections after repeated failure, want 2", reads-2)
				}
				change()
				before := reads
				p.refreshExplicit()
				if reads != before+1 {
					t.Fatal("manual refresh was delayed")
				}
				finish(nil, reviewResult(t, protocol.GitStatus{Kind: protocol.RepositoryKindDirectory}), nil)
				advance(time.Minute)
				if reads != before+1 || p.readReported["git-status"] != "" {
					t.Fatal("stale watch replayed after a successful explicit refresh")
				}
				change()
				if reads != before+2 {
					t.Fatal("successful refresh left the observer paused")
				}
				fail()
				change()
				advance(time.Second)
				if reads != before+3 {
					t.Fatal("failure backoff survived recovery")
				}
				fail()
				change()
				p.frame(true)
				advance(time.Second)
				if reads != before+4 {
					t.Fatal("a workspace mutation was held by a watch timer")
				}
				fail()
				advance(time.Minute)
				if reads != before+4 {
					t.Fatal("the idle repository kept retrying")
				}
			})
		})
	}
}

func TestSlowTruncatedInspectionWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := repositoryFor(t, &native.WorkspaceData{})
		defer p.release()
		var change func()
		p.host.Observe = func(_ context.Context, notify func()) (func(), error) {
			change = notify
			return func() {}, nil
		}
		posts := make(chan func(*ui.Context), 4)
		p.host.Post = func(run func(*ui.Context)) { posts <- run }
		advance := func(d time.Duration) {
			time.Sleep(d)
			synctest.Wait()
			for len(posts) > 0 {
				(<-posts)(nil)
			}
		}
		p.host.PublishStatus = func(protocol.GitStatus, bool) {}
		var finish func(*ui.Context, protocol.Output, error)
		reads := 0
		var started time.Time
		p.host.Read = func(_ context.Context, cmd protocol.Command, done func(*ui.Context, protocol.Output, error)) {
			switch _, action, _ := codecmd.ActionOf(cmd); action {
			case "list_git_branches":
				done(nil, protocol.Output{}, nil)
			case "inspect_git":
				started = time.Now()
				reads++
				finish = done
			default:
				t.Fatalf("unexpected read: %s", action)
			}
		}
		complete := func(truncated bool, path string) {
			finish(nil, reviewResult(t, protocol.GitStatus{Kind: protocol.RepositoryKindUnborn, Truncated: truncated,
				Entries: []protocol.GitEntry{{Untracked: true, Path: path}}}), nil)
		}

		p.frame(false)
		for range 60 {
			if p.loading["git-status"] && time.Since(started) >= time.Second {
				complete(true, "first.txt")
			}
			change()
			advance(200 * time.Millisecond)
		}
		t.Logf("inspections during 60 pulses in 12 seconds: %d", reads)
		if reads != 5 || !p.loading["git-status"] {
			t.Fatalf("expected four scans and one trailing read, got %d", reads)
		}
		complete(true, "latest.txt")
		advance(time.Minute)
		if reads != 5 || len(p.Data.Changes) != 1 || p.Data.Changes[0].Path != "latest.txt" {
			t.Fatal("late changes lost or quiet repository rescanned")
		}
		change()
		advance(time.Second)
		p.frame(true)
		complete(true, "mutating.txt")
		if reads != 7 {
			t.Fatal("workspace mutation delayed during an inspection")
		}
		advance(time.Second)
		complete(true, "mutated.txt")
		change()
		p.refreshExplicit()
		if reads != 8 {
			t.Fatal("explicit refresh delayed")
		}
		advance(time.Second)
		complete(false, "small.txt")
		change()
		if reads != 9 {
			t.Fatal("a complete inspection retained the delay")
		}
	})
}
