package wire

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"testing"
	"testing/synctest"

	"github.com/sailry/sailry-code/internal/mobile/local"
)

func TestMediaReuseAcrossConnectionRestart(t *testing.T) {
	root := t.TempDir()
	ctx := t.Context()
	open := func() *local.Store {
		store, err := local.Open(root, "computer/target", bytes.Repeat([]byte{1}, 32))
		if err != nil {
			t.Fatal(err)
		}
		return store
	}
	item := cacheItem("image", "tree", "full body")
	origin := Object{"turn": "t", "index": 0}
	s := new(mediaCacheScript)
	first := &Connection{bridge: s}
	db := open()
	first.UseMediaCache(db)
	for _, thumb := range []bool{true, false} {
		body := "full body"
		if thumb {
			body = "tiny"
		}
		s.offer(item, thumb, body)
		if err := first.Attachment(ctx, "A", item, origin, thumb, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	first.ForgetMedia("")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open()
	defer db.Close()
	// No bridge: any attempt to reach the host after reopening is a failure.
	reopened := new(Connection)
	reopened.UseMediaCache(db)
	public := Object{"id": "image", "spec": Object{"size": 9}, "local_fingerprint": AttachmentFingerprint(item, origin)}
	for _, thumb := range []bool{true, false} {
		want := "full body"
		if thumb {
			want = "tiny"
		}
		var b bytes.Buffer
		if err := reopened.LocalAttachment(ctx, "A", public, nil, thumb, &b); err != nil || b.String() != want {
			t.Fatal("offline", err, b.String())
		}
		b.Reset()
		if err := reopened.Attachment(ctx, "A", item, origin, thumb, &b); err != nil || b.String() != want {
			t.Fatal("online", err, b.String())
		}
	}
	if err := reopened.LocalAttachment(ctx, "B", public, nil, false, io.Discard); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("other session", err)
	}
	reopened.ForgetMedia("A")
	if err := reopened.LocalAttachment(ctx, "A", public, nil, false, io.Discard); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("still cached", err)
	}
}

func TestMediaCancelOnePreviewKeepsSave(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn := new(Connection)
		conn.UseMediaCache(new(testMediaStore))
		preview, cancel := context.WithCancel(t.Context())
		defer cancel()
		gate := make(chan struct{})
		calls := 0
		fetch := func(ctx context.Context) ([]byte, error) {
			calls++
			select {
			case <-gate:
				return []byte("same"), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		get := func(ctx context.Context) error {
			_, err := CachedPublication(ctx, conn, "chat", "t", "artifact", 1, fetch)
			return err
		}
		one, two := make(chan error, 1), make(chan error, 1)
		go func() { one <- get(preview) }()
		synctest.Wait()
		go func() { two <- get(t.Context()) }()
		synctest.Wait()
		cancel()
		if err := <-one; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		close(gate)
		if err := <-two; err != nil {
			t.Fatal(err)
		}
		if err := get(t.Context()); err != nil || calls != 1 {
			t.Fatal(err, calls)
		}
		if _, err := CachedPublication(t.Context(), conn, "chat", "t", "artifact", 2, fetch); err != nil || calls != 2 {
			t.Fatal("wrong revision", err, calls)
		}
	})
}
