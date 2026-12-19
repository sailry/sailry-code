package inbox

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/wire"
)

// All waits run on the synctest clock; no real transport or store is used.
type refreshProbe struct {
	*recentProbe
	calls   [][]string
	command func(context.Context, int) (record, error)
	latest  Overview
}

func (p *refreshProbe) Command(ctx context.Context, cmd record) (record, error) {
	if cmd["kind"] != "read_activity" {
		panic("unexpected command")
	}
	p.calls = append(p.calls, object(cmd, "data")["sessions"].([]string))
	if p.command != nil {
		return p.command(ctx, len(p.calls))
	}
	return record{"data": []record{{"session": "a", "text": "reply"}}}, nil
}

func directoryFrame(ids ...string) record {
	var rows []record
	for _, id := range ids {
		rows = append(rows, record{"id": id, "activity": record{"run": record{"turn": "one", "status": "done"}}})
	}
	return record{"connected": true, "snapshot": record{"sessions": rows}}
}

func startRefresh(t *testing.T, command func(context.Context, int) (record, error)) (*Repository, *refreshProbe) {
	t.Helper()
	r := NewRepository(nil)
	p := &refreshProbe{recentProbe: &recentProbe{frames: make(chan record, 4), reads: make(chan pageRead, 16)}, command: command}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- r.Watch(ctx, p, func(v Overview) { p.latest = v }) }()
	t.Cleanup(func() {
		stop()
		if err := <-done; !errors.Is(err, context.Canceled) && !errors.Is(err, ErrAccessEnded) {
			t.Error(err)
		}
		r.Close()
	})
	return r, p
}

func TestRefreshAfterForegroundExit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, p := startRefresh(t, nil)
		p.frames <- directoryFrame("a", "b")
		synctest.Wait()
		first := <-p.reads
		_, leave := r.subscribe(t.Context(), "a")
		leave()
		synctest.Wait()
		second := <-p.reads
		if first.id != "a" || first.ctx.Err() == nil || second.id != "b" {
			t.Fatal("foreground did not preempt the first page")
		}
		second.response <- recentPage("b", "one")
		synctest.Wait()
		if _, ok := r.Recent("a"); ok || len(p.reads) != 0 {
			t.Fatal("accepted a late page or retried without delay")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if len(p.reads) != 1 {
			t.Fatal("quiet directory did not resume preempted page")
		}
		retry := <-p.reads
		retry.response <- recentPage("a", "one")
		synctest.Wait()
		time.Sleep(time.Minute)
		synctest.Wait()
		if page, ok := r.Recent("a"); retry.id != "a" || !ok || page.Items[0].Text != "body one" || len(p.reads) != 0 {
			t.Fatal("did not cache exactly one replacement page")
		}
	})
}

func TestRefreshReservedByForeground(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, p := startRefresh(t, nil)
		_, leaveA := r.subscribe(t.Context(), "a")
		watch, leaveB := r.subscribe(t.Context(), "b")
		p.frames <- directoryFrame("a", "b")
		synctest.Wait()
		time.Sleep(time.Minute)
		synctest.Wait()
		if len(p.reads) != 0 {
			t.Fatal("read while foreground held reservation")
		}
		r.saveMessages(watch, "b", Timeline{Items: []Message{{Text: "foreground"}}})
		leaveB()
		leaveA()
		synctest.Wait()
		if len(p.reads) != 1 {
			t.Fatal("lost foreground release")
		}
		read := <-p.reads
		read.response <- recentPage("a", "one")
		synctest.Wait()
		if read.id != "a" || len(p.reads) != 0 {
			t.Fatal("re-read a page already saved by the foreground")
		}
	})
}

func TestRefreshRetriesOnlyFailedPreviews(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, p := startRefresh(t, func(ctx context.Context, n int) (record, error) {
			switch n {
			case 1:
				<-ctx.Done()
				return nil, ctx.Err()
			case 2:
				return record{"data": []record{{"session": "a", "text": "first"}}}, nil
			}
			return record{"data": []record{{"session": "b", "text": "second"}}}, nil
		})
		p.frames <- directoryFrame("a", "b")
		synctest.Wait()
		time.Sleep(2500 * time.Millisecond)
		p.frames <- directoryFrame("a", "b")
		synctest.Wait()
		if len(p.calls) != 1 {
			t.Fatal("same stamp bypassed backoff")
		}
		time.Sleep(3 * time.Second)
		synctest.Wait()
		if len(p.calls) != 3 || !slices.Equal(p.calls[2], []string{"b"}) || p.latest.Chats[0].Preview != "first" || p.latest.Chats[1].Preview != "second" {
			t.Fatalf("unexpected retries or previews: %v %+v", p.calls, p.latest.Chats)
		}
	})
}

func TestRefreshBudgetAndRemoval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, p := startRefresh(t, func(context.Context, int) (record, error) { return nil, errors.New("temporary") })
		p.frames <- directoryFrame("a")
		synctest.Wait()
		time.Sleep(time.Minute)
		p.frames <- directoryFrame("a")
		synctest.Wait()
		if len(p.reads) != 3 || len(p.calls) != 3 {
			t.Fatal("unexpected retry budget", len(p.reads), p.calls)
		}
		p.frames <- directoryFrame("b")
		synctest.Wait()
		r.remove("b")
		time.Sleep(time.Minute)
		synctest.Wait()
		if len(p.reads) != 4 || len(p.calls) != 4 {
			t.Fatal("retried a removed session")
		}
	})
}

func TestRefreshStopsOnDenial(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, p := startRefresh(t, func(context.Context, int) (record, error) {
			err := &wire.CommandError{}
			err.Fault.Code = "permission_denied"
			return nil, err
		})
		p.frames <- directoryFrame("a", "b")
		synctest.Wait()
		(<-p.reads).response <- record{"error": record{"code": "permission_denied"}}
		synctest.Wait()
		(<-p.reads).response <- recentPage("b", "one")
		synctest.Wait()
		time.Sleep(time.Minute)
		synctest.Wait()
		if _, ok := r.Recent("a"); ok || len(p.calls) != 1 || len(p.reads) != 0 {
			t.Fatal("retried denied work")
		}
	})
}

func TestRefreshDropsSupersededRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reply := make(chan struct{})
		_, p := startRefresh(t, func(ctx context.Context, n int) (record, error) {
			switch n {
			case 1:
				return nil, errors.New("temporary")
			case 2:
				select {
				case <-reply:
				case <-ctx.Done():
				}
				return record{"data": []record{{"session": "a", "text": "stale"}}}, nil
			}
			return record{"data": []record{{"session": "a", "text": "new"}}}, nil
		})
		p.frames <- directoryFrame("a")
		synctest.Wait()
		time.Sleep(time.Second)
		synctest.Wait()
		p.frames <- record{"connected": true, "snapshot": record{"sessions": []record{{"id": "a", "activity": record{"run": record{"turn": "two"}}}}}}
		synctest.Wait()
		if len(p.calls) != 2 || p.latest.Chats[0].Preview != "" {
			t.Fatal("overlapping preview batches or stale preview")
		}
		close(reply)
		synctest.Wait()
		if len(p.calls) != 3 || p.latest.Chats[0].Preview != "new" {
			t.Fatal("old batch suppressed current turn")
		}
	})
}

func TestRefreshCancelDuringBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, p := startRefresh(t, func(context.Context, int) (record, error) { return nil, errors.New("temporary") })
		p.frames <- directoryFrame("a")
		synctest.Wait()
		(<-p.reads).response <- record{"connected": false}
		synctest.Wait()
		r.Close()
		time.Sleep(time.Minute)
		synctest.Wait()
		if len(p.reads) != 0 || len(p.calls) != 1 {
			t.Fatal("queued work survived cancellation")
		}
	})
}

func TestRefreshDisconnectCancelsRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var read context.Context
		r, p := startRefresh(t, func(ctx context.Context, n int) (record, error) {
			if n == 1 {
				return nil, errors.New("temporary")
			}
			read = ctx
			<-ctx.Done()
			return record{"data": []record{{"session": "a", "text": "late"}}}, nil
		})
		p.frames <- directoryFrame("a")
		synctest.Wait()
		(<-p.reads).response <- record{"connected": false}
		synctest.Wait()
		time.Sleep(time.Second)
		synctest.Wait()
		page := <-p.reads
		p.frames <- record{"connected": false}
		synctest.Wait()
		if read == nil || read.Err() == nil || page.ctx.Err() == nil {
			t.Fatal("retry survived disconnect")
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if _, ok := r.Recent("a"); ok || len(p.reads) != 0 || len(p.calls) != 2 || p.latest.Chats[0].Preview != "" {
			t.Fatal("offline work or late retry published")
		}
		p.frames <- record{"connected": true, "snapshot_unchanged": true}
		synctest.Wait()
		if len(p.reads) != 1 || len(p.calls) != 3 {
			t.Fatal("confirmed reconnect did not refresh")
		}
	})
}
