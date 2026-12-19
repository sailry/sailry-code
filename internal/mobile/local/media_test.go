package local

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func openMediaStore(t *testing.T, root, route string) *Store {
	t.Helper()
	s, err := Open(root, route, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func checkMedia(t *testing.T, s *Store, session, key string, want []byte) {
	t.Helper()
	got, found, err := s.ReadMedia(t.Context(), session, key)
	if err != nil || found != (want != nil) || !bytes.Equal(got, want) {
		t.Fatalf("read %s/%s: found=%v bytes=%d want=%d err=%v", session, key, found, len(got), len(want), err)
	}
}

func TestMediaPersistenceAndRemoval(t *testing.T) {
	const route, session, key = "host/dev", "private-chat", "../../opaque\x00key"
	root, ctx := t.TempDir(), t.Context()
	s := openMediaStore(t, root, route)
	data := bytes.Repeat([]byte("attachment payload"), 70000)
	if err := s.WriteMedia(ctx, session, key, data); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteMedia(ctx, session, "empty", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteMedia(ctx, "second", key, []byte("second")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.mediaDir, mediaName(session, key))
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteMedia(ctx, session, key, nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("closed store write: %v", err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(body) != len(mediaMagic)+len(data)+mediaSumSize || !bytes.Equal(body[len(mediaMagic):len(body)-mediaSumSize], data) {
		t.Fatal("expected the complete plaintext payload on disk")
	}
	for _, text := range []string{session, "opaque"} {
		if bytes.Contains(body, []byte(text)) || bytes.Contains([]byte(filepath.Base(path)), []byte(text)) {
			t.Fatal("raw media identifier leaked")
		}
	}
	for _, name := range []string{filepath.Dir(path), path} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0077 != 0 {
			t.Fatalf("non-private media permissions: %v", info.Mode())
		}
	}
	s = openMediaStore(t, root, route)
	checkMedia(t, s, session, key, data)
	checkMedia(t, s, session, "empty", []byte{})
	checkMedia(t, s, "other", key, nil)
	other := openMediaStore(t, root, "host/other")
	checkMedia(t, other, session, key, nil)
	if err := other.WriteMedia(ctx, session, key, data); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveMedia(ctx, session); err != nil {
		t.Fatal(err)
	}
	checkMedia(t, s, session, key, nil)
	checkMedia(t, s, session, "empty", nil)
	checkMedia(t, s, "second", key, []byte("second"))
	if err := s.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	checkMedia(t, s, "second", key, nil)
	checkMedia(t, other, session, key, data)
	s.Close()
	other.Close()
	if err := Forget(root, "host"); err != nil {
		t.Fatal(err)
	}
	checkMedia(t, openMediaStore(t, root, "host/other"), session, key, nil)
}

func TestMediaIntegrity(t *testing.T) {
	root, ctx := t.TempDir(), t.Context()
	s := openMediaStore(t, root, "host/dev")
	other := openMediaStore(t, root, "host/other")
	data := make([]byte, 5*mediaChunk+1) // Manual downloads can exceed 5 MiB.
	write := func(store *Store) []byte {
		t.Helper()
		if err := store.WriteMedia(ctx, "a", "k", data); err != nil {
			t.Fatal(err)
		}
		body, err := os.ReadFile(filepath.Join(store.mediaDir, mediaName("a", "k")))
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	invalid := func(session, key string, body []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(s.mediaDir, mediaName(session, key)), body, 0600); err != nil {
			t.Fatal(err)
		}
		if got, ok, err := s.ReadMedia(ctx, session, key); got != nil || ok || !errors.Is(err, errInvalid) {
			t.Fatalf("invalid media: found=%v bytes=%d err=%v", ok, len(got), err)
		}
	}
	first := write(s)
	invalid("b", "k", first)
	invalid("a", "other", first)
	invalid("a", "k", write(other)) // route, same pairing key
	invalid("a", "k", first[:4])
	invalid("a", "k", first[:len(first)-1])
	invalid("a", "k", first[:len(mediaMagic)])
	first[len(mediaMagic)+mediaChunk] ^= 1
	invalid("a", "k", first)
	first[len(mediaMagic)+mediaChunk] ^= 1
	first[len(first)-1] ^= 1
	invalid("a", "k", first)

	// The previous format started with a random write ID, not mediaMagic.
	path := filepath.Join(s.mediaDir, mediaName("a", "k"))
	if err := os.WriteFile(path, make([]byte, 52), 0600); err != nil {
		t.Fatal(err)
	}
	checkMedia(t, s, "a", "k", nil)
	write(s)
	checkMedia(t, s, "a", "k", data)
}

func TestMediaEviction(t *testing.T) {
	for _, test := range []struct {
		name   string
		budget int64
		limit  int
	}{
		{"bytes", 256, 10},
		{"count", 1024, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := openMediaStore(t, t.TempDir(), "host/dev")
			data := make([]byte, 64)
			put := func(session string) {
				t.Helper()
				if err := s.writeMedia(t.Context(), session, "file", data, test.budget, test.limit); err != nil {
					t.Fatal(err)
				}
			}
			for i, session := range []string{"old", "new"} {
				put(session)
				stamp := time.Unix(int64(i+1), 0)
				if err := os.Chtimes(filepath.Join(s.mediaDir, mediaName(session, "file")), stamp, stamp); err != nil {
					t.Fatal(err)
				}
			}
			checkMedia(t, s, "old", "file", data)
			put("latest")
			checkMedia(t, s, "old", "file", data)
			checkMedia(t, s, "new", "file", nil)
			checkMedia(t, s, "latest", "file", data)
		})
	}
}

func TestMediaUnavailable(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for s, want := range map[*Store]error{nil: ErrUnavailable, openMediaStore(t, t.TempDir(), "host/dev"): context.Canceled} {
		if data, ok, err := s.ReadMedia(ctx, "s", "k"); data != nil || ok || !errors.Is(err, want) {
			t.Fatalf("read: %v", err)
		}
		if err := s.WriteMedia(ctx, "s", "k", nil); !errors.Is(err, want) {
			t.Fatalf("write: %v", err)
		}
		if err := s.RemoveMedia(ctx, "s"); !errors.Is(err, want) {
			t.Fatalf("remove: %v", err)
		}
	}
}
