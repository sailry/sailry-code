package wire

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"lukechampine.com/blake3"
)

type testMediaStore struct {
	mu   sync.Mutex
	data map[string]map[string][]byte
}

func (s *testMediaStore) ReadMedia(_ context.Context, session, key string) ([]byte, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.data[session][key]
	return bytes.Clone(data), ok, nil
}

func (s *testMediaStore) WriteMedia(_ context.Context, session, key string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data == nil {
		s.data = make(map[string]map[string][]byte)
	}
	if s.data[session] == nil {
		s.data[session] = make(map[string][]byte)
	}
	s.data[session][key] = bytes.Clone(data)
	return nil
}

func (s *testMediaStore) RemoveMedia(_ context.Context, session string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data, session)
	return nil
}

type mediaCacheScript struct {
	attachmentScript
	mu       sync.Mutex
	commands int
	release  chan struct{}
}

func (s *mediaCacheScript) Call(ctx context.Context, id uint64, method string, args, dest any) error {
	if method == "execute" && s.release != nil {
		<-s.release
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if method == "prepare" && strings.Contains(String(args.(Object), "command"), `"kind":"download_attachment"`) {
		s.commands++
	}
	return s.attachmentScript.Call(ctx, id, method, args, dest)
}

func cacheSpec(body string) Object {
	digest := blake3.Sum256([]byte(body))
	return Object{"size": len(body), "revision": hex.EncodeToString(digest[:])}
}

func cacheItem(id, tree, body string) Object {
	spec := cacheSpec(body)
	spec["worktree"] = tree
	return Object{"id": id, "spec": spec}
}

func (s *mediaCacheScript) offer(item Object, thumbnail bool, body string) {
	s.receipt = Object{"stream": "s", "attachment": item}
	if thumbnail {
		s.receipt["thumbnail"] = cacheSpec(body)
	}
	s.payload = []byte(body)
}

func TestAttachmentMediaCacheIdentity(t *testing.T) {
	s := new(mediaCacheScript)
	c := &Connection{bridge: s}
	c.UseMediaCache(new(testMediaStore))
	item := cacheItem("image", "tree", "original")
	updated := cacheItem("image", "tree", "modified")
	for _, tc := range []struct {
		name      string
		session   string
		item      Object
		thumbnail bool
		body      string
		commands  int
	}{
		{"first", "chat", item, false, "original", 1},
		{"repeat", "chat", cacheItem("image", "tree", "original"), false, "original", 1},
		{"thumbnail", "chat", item, true, "small", 2},
		{"repeat thumbnail", "chat", item, true, "small", 2},
		{"original after thumbnail", "chat", item, false, "original", 2},
		{"updated original", "chat", updated, false, "modified", 3},
		{"updated thumbnail", "chat", updated, true, "new", 4},
		{"other session", "other", updated, true, "new", 5},
		{"other attachment", "other", cacheItem("another", "tree", "modified"), true, "new", 6},
		{"other worktree", "other", cacheItem("another", "second", "modified"), true, "new", 7},
	} {
		s.offer(tc.item, tc.thumbnail, tc.body)
		var dst bytes.Buffer
		err := c.Attachment(t.Context(), tc.session, tc.item, nil, tc.thumbnail, &dst)
		if err != nil || dst.String() != tc.body || s.commands != tc.commands {
			t.Fatalf("%s: got %q, %v, %d commands; want %q, nil, %d commands", tc.name, dst.String(), err, s.commands, tc.body, tc.commands)
		}
	}
}

func TestAttachmentMediaCacheSharesInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		item := cacheItem("image", "tree", "original")
		s := &mediaCacheScript{release: make(chan struct{})}
		s.offer(item, true, "small")
		c := &Connection{bridge: s}
		c.UseMediaCache(new(testMediaStore))
		for range 4 {
			go func() {
				var dst bytes.Buffer
				err := c.Attachment(t.Context(), "chat", item, nil, true, &dst)
				if err != nil || dst.String() != "small" {
					t.Errorf("shared thumbnail = %q, %v", dst.String(), err)
				}
			}()
		}
		// Let every caller block before the host can return a receipt.
		synctest.Wait()
		pending := s.commands
		close(s.release)
		synctest.Wait()
		if pending != 1 || s.commands != 1 {
			t.Fatalf("download commands: %d pending, %d total; want one shared request", pending, s.commands)
		}
	})
}

func TestAttachmentMediaCacheRetriesAfterMismatch(t *testing.T) {
	item := cacheItem("image", "tree", "original")
	s := new(mediaCacheScript)
	c := &Connection{bridge: s}
	c.UseMediaCache(new(testMediaStore))
	s.offer(item, false, "tampered")
	var dst bytes.Buffer
	if err := c.Attachment(t.Context(), "chat", item, nil, false, &dst); !errors.Is(err, errMismatch) || s.commands != 1 {
		t.Fatalf("corrupt download: %v, %d commands; want mismatch and one command", err, s.commands)
	}
	for _, step := range []string{"retry", "cached retry"} {
		s.offer(item, false, "original")
		dst.Reset()
		err := c.Attachment(t.Context(), "chat", item, nil, false, &dst)
		if err != nil || dst.String() != "original" || s.commands != 2 {
			t.Fatalf("%s: got %q, %v, %d commands; want original, nil, 2 commands", step, dst.String(), err, s.commands)
		}
	}
}
