package wire

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
)

type publishedScript struct {
	attachmentScript
	mu          sync.Mutex
	stamp, body string
	descriptors int
	downloads   []string
	released    []string
}

func (s *publishedScript) Call(ctx context.Context, id uint64, method string, args, dest any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch method {
	case "prepare":
		*dest.(*string) = String(args.(Object), "command")
	case "execute":
		var cmd Object
		if err := decode(String(args.(Object), "request"), &cmd); err != nil {
			return err
		}
		data := cmd["data"].(Object)
		switch cmd["kind"] {
		case "download_file":
			s.descriptors++
			desc := cacheSpec(s.body)
			desc["stream"], desc["stamp"] = strconv.Itoa(s.descriptors), s.stamp
			desc["worktree"], desc["path"] = data["worktree"], data["path"]
			*dest.(*string) = Encode(Object{"Ok": Object{"kind": "file_download", "data": desc}})
		case "cancel_file_transfer":
			s.released = append(s.released, String(data, "stream"))
			*dest.(*string) = `{"Ok":{"kind":"completed"}}`
		default:
			return fmt.Errorf("unexpected command %v", cmd["kind"])
		}
	case "download_file":
		var desc Object
		if err := decode(String(args.(Object), "download"), &desc); err != nil {
			return err
		}
		s.downloads = append(s.downloads, String(desc, "stream"))
		s.payload = []byte(s.body)
		return s.attachmentScript.Call(ctx, id, "download_attachment", args, dest)
	default:
		return s.attachmentScript.Call(ctx, id, method, args, dest)
	}
	return nil
}

func (s *publishedScript) checkStreams(t *testing.T, count int, downloads, released []string) {
	t.Helper()
	slices.Sort(s.released)
	if s.descriptors != count || !slices.Equal(s.downloads, downloads) || !slices.Equal(s.released, released) {
		t.Fatalf("descriptors=%d downloads=%v releases=%v; want %d, %v, %v", s.descriptors, s.downloads, s.released, count, downloads, released)
	}
}

func TestDownloadPublishedRechecksVersion(t *testing.T) {
	s := &publishedScript{stamp: "v1", body: "first"}
	c := &Connection{bridge: s}
	c.UseMediaCache(new(testMediaStore))
	get := func(stamp, stream string) {
		t.Helper()
		var dst bytes.Buffer
		desc, err := DownloadPublished(t.Context(), c, "chat", "tree", "report.txt", stamp, 1024, &dst)
		if err != nil || dst.String() != s.body || desc["stream"] != stream || desc["stamp"] != s.stamp {
			t.Fatalf("stream %s: descriptor=%v body=%q error=%v", stream, desc, dst.String(), err)
		}
	}
	get("v1", "1")
	get("v1", "2")
	get(String(cacheSpec(s.body), "revision"), "3")
	s.checkStreams(t, 3, []string{"1"}, []string{"2", "3"})

	// Same path and length, but the published bytes have changed.
	s.stamp, s.body = "v2", "other"
	var dst bytes.Buffer
	_, err := DownloadPublished(t.Context(), c, "chat", "tree", "report.txt", "v1", 1024, &dst)
	if !errors.Is(err, ErrFileChanged) || dst.Len() != 0 {
		t.Fatalf("stale publication: body=%q error=%v", dst.String(), err)
	}
	s.checkStreams(t, 4, []string{"1"}, []string{"2", "3", "4"})
	get("v2", "5")
	get("v2", "6")
	s.checkStreams(t, 6, []string{"1", "5"}, []string{"2", "3", "4", "6"})
}

type publishedReadStore struct {
	testMediaStore
	reads int
	gate  chan struct{}
}

func (s *publishedReadStore) ReadMedia(ctx context.Context, session, key string) ([]byte, bool, error) {
	s.mu.Lock()
	s.reads++
	first := s.reads == 1
	s.mu.Unlock()
	if first {
		select {
		case <-s.gate:
		case <-ctx.Done():
			return nil, false, ctx.Err()
		}
	}
	return s.testMediaStore.ReadMedia(ctx, session, key)
}

func TestDownloadPublishedSaveJoinsPreview(t *testing.T) {
	for _, hit := range []bool{false, true} {
		t.Run(fmt.Sprintf("hit=%t", hit), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := &publishedScript{stamp: "v1", body: "first"}
				store := &publishedReadStore{gate: make(chan struct{})}
				c := &Connection{bridge: s}
				c.UseMediaCache(store)
				get := func(ctx context.Context, dst *bytes.Buffer) error {
					_, err := DownloadPublished(ctx, c, "chat", "tree", "report.txt", "v1", 1024, dst)
					return err
				}
				if hit {
					warm := &Connection{bridge: &publishedScript{stamp: s.stamp, body: s.body}}
					warm.UseMediaCache(&store.testMediaStore)
					if _, err := DownloadPublished(t.Context(), warm, "chat", "tree", "report.txt", "v1", 1024, new(bytes.Buffer)); err != nil {
						t.Fatal(err)
					}
				}
				preview, cancel := context.WithCancel(t.Context())
				defer cancel()
				var shown, saved bytes.Buffer
				one, two := make(chan error, 1), make(chan error, 1)
				go func() { one <- get(preview, &shown) }()
				synctest.Wait()
				go func() { two <- get(t.Context(), &saved) }()
				synctest.Wait()
				if store.reads != 1 || s.descriptors != 2 || len(s.downloads) != 0 {
					t.Errorf("pending reads=%d descriptors=%d downloads=%v", store.reads, s.descriptors, s.downloads)
				}
				cancel()
				synctest.Wait()
				if len(one) != 1 || len(two) != 0 {
					t.Error("only preview should finish before the disk read returns")
				}
				close(store.gate)
				if err := <-one; !errors.Is(err, context.Canceled) || shown.Len() != 0 {
					t.Fatalf("preview: body=%q error=%v", shown.String(), err)
				}
				if err := <-two; err != nil || saved.String() != s.body {
					t.Fatalf("save: body=%q error=%v", saved.String(), err)
				}
				if hit {
					s.checkStreams(t, 2, nil, []string{"1", "2"})
				} else {
					s.checkStreams(t, 2, []string{"1"}, []string{"2"})
				}
			})
		})
	}
}

func TestForgetMediaDiscardsLateFetch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := new(testMediaStore)
		c := new(Connection)
		c.UseMediaCache(store)
		started, resume := make(chan struct{}), make(chan struct{})
		fetch := func(context.Context) ([]byte, error) {
			close(started)
			<-resume // The transport succeeds despite cancellation.
			return []byte("late"), nil
		}
		done := make(chan error, 1)
		go func() {
			body, err := CachedPublication(t.Context(), c, "chat", "turn", "artifact", 1, fetch)
			if len(body) != 0 {
				t.Errorf("forgotten publication returned %q", body)
			}
			done <- err
		}()
		<-started
		c.ForgetMedia("chat")
		close(resume)
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("late fetch: %v", err)
		}
		synctest.Wait()
		if len(store.data["chat"]) != 0 {
			t.Fatal("late fetch repopulated the forgotten session")
		}
	})
}
