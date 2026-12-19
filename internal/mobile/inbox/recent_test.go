package inbox

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

type recentProbe struct {
	frames chan record
	reads  chan pageRead
}

type pageRead struct {
	ctx      context.Context
	id       string
	response chan record
}

func (p *recentProbe) Watch(ctx context.Context, args record, receive func(record)) error {
	if len(args) != 0 {
		return errors.New("unexpected permanent chat watch")
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case frame := <-p.frames:
			receive(frame)
		}
	}
}

func (p *recentProbe) Command(_ context.Context, cmd record) (record, error) {
	if cmd["kind"] != "read_activity" {
		panic("unexpected command during cache refresh")
	}
	return nil, nil
}

func (p *recentProbe) RecentView(ctx context.Context, id string) (record, error) {
	req := pageRead{ctx, id, make(chan record, 1)}
	select {
	case p.reads <- req:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case v := <-req.response:
		return v, nil
	case <-ctx.Done():
		return recentPage(id, "late"), nil
	}
}

func recentPage(id, turn string) record {
	return record{"connected": true, "snapshot": record{"page": record{"session": id, "runs": []record{{"turn": turn, "started_ms": int64(42), "status": "done"}}}}, "timeline": []any{turn}, "segments": record{turn: []record{{"inputs": []record{{"message": record{"text": "body " + turn}}}}}}}
}

func TestDirectoryRefreshesRecentPagesWithoutOpeningChat(t *testing.T) {
	dir := t.TempDir()
	r := openRepo(t, dir)
	p := &recentProbe{make(chan record, 4), make(chan pageRead, 4)}
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- r.Watch(ctx, p, func(Overview) {}) }()
	push := func(turn string, live bool) {
		p.frames <- record{"connected": live, "snapshot": record{"sessions": []record{{"id": "one", "activity": record{"run": record{"turn": turn, "status": "done"}}}}}}
	}
	push("seed", false)
	push("first", true)
	eventually(t, func() bool { return len(p.reads) > 0 })
	first := <-p.reads
	if first.id != "one" {
		t.Fatal(first.id)
	}
	push("second", true)
	eventually(t, func() bool { return first.ctx.Err() != nil && len(p.reads) > 0 })
	second := <-p.reads
	if _, ok := r.Recent("one"); ok {
		t.Fatal("cancelled snapshot reached the cache")
	}
	second.response <- recentPage("one", "second")
	eventually(t, func() bool {
		v, ok := r.Recent("one")
		return ok && !v.Connected && len(v.Items) == 1 && v.Items[0].Text == "body second" && v.Started["second"] == 42
	})
	push("second", true)
	push("third", true)
	eventually(t, func() bool { return len(p.reads) > 0 })
	third := <-p.reads
	p.frames <- record{"connected": true, "snapshot": record{"sessions": []record{}}}
	eventually(t, func() bool { _, ok := r.Recent("one"); return !ok && third.ctx.Err() != nil })
	stop()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if _, ok := openRepo(t, dir).cached(t.Context(), "one"); ok {
		t.Fatal("revoked page restored")
	}
}

func TestRecentSyncBoundedAndForegroundWins(t *testing.T) {
	r := NewRepository(nil)
	defer r.Close()
	p := &recentProbe{reads: make(chan pageRead, 20)}
	s := recentSync{source: p}
	var wg sync.WaitGroup
	o := Overview{Connected: true}
	for i := range 18 {
		o.Chats = append(o.Chats, Chat{ID: fmt.Sprint(i), turn: "a"})
	}
	observer := &reader{released: make(chan struct{}, 1)}
	_, unsubscribe := r.register(t.Context(), observer)
	defer unsubscribe()
	targets := s.refreshTargets(r, observer, o, false)
	s.schedule(t.Context(), &wg, r, o, targets, &retryWake{})
	eventually(t, func() bool { return len(p.reads) > 0 })
	first := <-p.reads
	s.schedule(t.Context(), &wg, r, o, targets, &retryWake{})
	if first.ctx.Err() != nil || len(p.reads) > 0 {
		t.Fatal("duplicate read")
	}
	_, release := r.subscribe(t.Context(), "0")
	defer release()
	r.saveMessages(t.Context(), "0", Timeline{Items: []Message{{Text: "foreground"}}})
	wg.Wait()
	for i := 1; i <= memoryPages; i++ {
		s.finish()
		s.schedule(t.Context(), &wg, r, o, targets, &retryWake{})
		if i == memoryPages {
			if s.active != nil {
				t.Fatal("unbounded reads")
			}
			break
		}
		eventually(t, func() bool { return len(p.reads) > 0 })
		read := <-p.reads
		if read.id != fmt.Sprint(i) {
			t.Fatal(read.id)
		}
		read.response <- recentPage("wrong-session", "a")
		wg.Wait()
		if _, ok := r.Recent(read.id); ok {
			t.Fatal("cross-session result")
		}
	}
	if v, ok := r.Recent("0"); !ok || v.Items[0].Text != "foreground" {
		t.Fatal("late reply replaced the active chat")
	}
}
