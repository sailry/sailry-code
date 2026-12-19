package wire

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"sync"
	"time"

	"github.com/sailry/sailry-harness/sdk/mobile"
)

// MediaStore belongs to one authenticated route. Keys distinguish sessions,
// revisions, generated image origins and representations, not filenames.
type MediaStore interface {
	ReadMedia(context.Context, string, string) ([]byte, bool, error)
	WriteMedia(context.Context, string, string, []byte) error
	RemoveMedia(context.Context, string) error
}

type mediaKey struct{ session, key string }

type mediaFlight struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	body    []byte
	err     error
}

type mediaCache struct {
	store  MediaStore
	mu     sync.Mutex
	active map[mediaKey]*mediaFlight
	closed bool
	large  chan struct{}
}

// UseMediaCache is called before publishing a new connection to the UI.
func (c *Connection) UseMediaCache(store MediaStore) {
	c.media = &mediaCache{store: store, active: make(map[mediaKey]*mediaFlight), large: make(chan struct{}, 1)}
}

// Invalidate before a route or a session disappears. Even a transport that
// returns success after cancellation must not repopulate a removed page.
func (c *Connection) ForgetMedia(session string) {
	m := c.media
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if session == "" {
		m.closed = true
	}
	for key, f := range m.active {
		if session == "" || key.session == session {
			f.cancel()
			delete(m.active, key)
		}
	}
	if session != "" && m.store != nil {
		_ = m.store.RemoveMedia(context.Background(), session)
	}
}

// The first waiter starts one verified download. Closing an individual
// preview does not cancel a concurrent Save that still needs those bytes.
func (m *mediaCache) get(ctx context.Context, key mediaKey, size int64, release func(), fetch func(context.Context) ([]byte, error)) ([]byte, error) {
	// Only the first caller hands its stream to the worker. Everyone else
	// owns an unused descriptor, even if their context was already canceled.
	defer func() {
		if release != nil {
			release()
		}
	}()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, context.Canceled
	}
	// Local reads participate in revocation but never join a network fetch,
	// nor can an offline miss suppress a simultaneous authenticated request.
	flightKey := key
	if fetch == nil {
		flightKey.key = "local:" + key.key
	}
	f := m.active[flightKey]
	if f == nil {
		work, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
		f = &mediaFlight{done: make(chan struct{}), cancel: cancel}
		m.active[flightKey] = f
		go m.run(work, flightKey, key.key, f, size, release, fetch)
		release = nil
	}
	f.waiters++
	m.mu.Unlock()
	select {
	case <-ctx.Done():
		m.mu.Lock()
		f.waiters--
		if f.waiters == 0 && m.active[flightKey] == f {
			delete(m.active, flightKey)
			f.cancel()
		}
		m.mu.Unlock()
		return nil, ctx.Err()
	case <-f.done:
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return f.body, f.err
	}
}

// Serialize large original buffers without stalling thumbnail requests.
func (m *mediaCache) acquire(ctx context.Context, size int64) error {
	if size > 2<<20 {
		select {
		case m.large <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (m *mediaCache) free(size int64) {
	if size > 2<<20 {
		<-m.large
	}
}

func (m *mediaCache) run(ctx context.Context, key mediaKey, storeKey string, f *mediaFlight, size int64, release func(), fetch func(context.Context) ([]byte, error)) {
	defer f.cancel()
	var hit bool
	if m.acquire(ctx, size) == nil {
		defer m.free(size)
		if m.store != nil {
			f.body, hit, _ = m.store.ReadMedia(ctx, key.session, storeKey)
		}
	}
	if !hit && fetch == nil {
		f.err = fs.ErrNotExist
	} else if !hit && ctx.Err() == nil {
		f.body, f.err = fetch(ctx)
		if ctx.Err() == nil && f.err == nil && m.store != nil {
			// Persist only after Download has checked both size and BLAKE3.
			// A full disk must not invalidate a successful transfer.
			_ = m.store.WriteMedia(ctx, key.session, storeKey, f.body)
		}
	} else if release != nil {
		release()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active[key] == f {
		delete(m.active, key)
	}
	if err := ctx.Err(); err != nil {
		f.body, f.err = nil, err
	}
	close(f.done)
}

func sendBytes(ctx context.Context, dst io.Writer, data []byte) error {
	for len(data) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := min(len(data), chunkBytes)
		if written, err := dst.Write(data[:n]); err != nil {
			return err
		} else if written != n {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return ctx.Err()
}

// AttachmentFingerprint lets a sanitized history page find private bytes
// without keeping a transferable descriptor, source path or image locator.
func AttachmentFingerprint(item, image Object) string {
	spec := mobile.ObjectAt(item, "spec")
	if String(item, "id") == "" || AttachmentSize(item) < 0 {
		return ""
	}
	if len(String(spec, "revision")) != 64 {
		if id := String(item, "local_fingerprint"); len(id) == 64 && spec["revision"] == nil {
			return id
		}
		return ""
	}
	encoded := Encode([]any{"attachment/1", item["id"], spec["worktree"], spec["revision"], AttachmentSize(item), image})
	if encoded == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(encoded))
	return hex.EncodeToString(sum[:])
}

func attachmentKey(session string, item, image Object, thumb bool) mediaKey {
	id := AttachmentFingerprint(item, image)
	if session == "" || id == "" {
		return mediaKey{}
	}
	return mediaKey{session, Encode([]any{"attachment/1", item["id"], id, AttachmentSize(item), thumb})}
}

// LocalAttachment never invokes the bridge, including on a miss.
func (c *Connection) LocalAttachment(ctx context.Context, session string, item, image Object, thumb bool, dst io.Writer) error {
	key := attachmentKey(session, item, image, thumb)
	m := c.media
	if m == nil || m.store == nil || key.key == "" {
		return fs.ErrNotExist
	}
	data, err := m.get(ctx, key, mediaSize(item, thumb), nil, nil)
	if err != nil {
		return err
	}
	if thumb && (len(data) == 0 || len(data) > 2<<20) || !thumb && int64(len(data)) != AttachmentSize(item) {
		return errMismatch
	}
	return sendBytes(ctx, dst, data)
}

func mediaSize(item Object, thumb bool) int64 {
	if thumb {
		return 2 << 20
	}
	return AttachmentSize(item)
}

func (c *Connection) cachedAttachment(ctx context.Context, session string, item, image Object, thumb bool, dst io.Writer) error {
	key := attachmentKey(session, item, image, thumb)
	if len(String(mobile.ObjectAt(item, "spec"), "revision")) != 64 || c.media == nil || key.key == "" {
		return c.attachment(ctx, session, item, image, thumb, dst)
	}
	data, err := c.media.get(ctx, key, mediaSize(item, thumb), nil, func(ctx context.Context) ([]byte, error) {
		var buf bytes.Buffer
		if !thumb {
			buf.Grow(int(AttachmentSize(item)))
		}
		if err := c.attachment(ctx, session, item, image, thumb, &buf); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	})
	if err != nil {
		return err
	}
	if thumb && (len(data) == 0 || len(data) > 2<<20) || !thumb && int64(len(data)) != AttachmentSize(item) {
		return errMismatch
	}
	return sendBytes(ctx, dst, data)
}

// DownloadPublished checks the current host stamp even on a hit. Unlike an
// immutable attachment, a worktree path can be edited, moved or revoked.
func DownloadPublished(ctx context.Context, c Client, session, tree, name, revision string, limit int64, dst io.Writer) (Object, error) {
	conn, ok := c.(*Connection)
	if !ok || conn.media == nil || session == "" {
		return DownloadFile(ctx, c, tree, name, revision, limit, dst)
	}
	desc, err := FileDescriptor(ctx, c, tree, name, limit)
	if err != nil {
		return nil, err
	}
	if revision != "" && desc["revision"] != revision && desc["stamp"] != revision {
		CancelTransfer(ctx, c, desc)
		return nil, ErrFileChanged
	}
	key := mediaKey{session, Encode([]any{"publication/1", tree, name, desc["revision"], sizeOf(desc)})}
	release := func() { CancelTransfer(ctx, c, desc) }
	data, err := conn.media.get(ctx, key, sizeOf(desc), release, func(work context.Context) ([]byte, error) {
		var buf bytes.Buffer
		buf.Grow(int(sizeOf(desc)))
		if err := conn.Download(work, desc, &buf); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	})
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != sizeOf(desc) {
		return nil, errMismatch
	}
	return desc, sendBytes(ctx, dst, data)
}

// CachedPublication stores only validated immutable HTML revisions. No
// handles, requests, credentials or live queue state are persisted.
func CachedPublication(ctx context.Context, c Client, session, turn, id string, revision uint32, fetch func(context.Context) ([]byte, error)) ([]byte, error) {
	conn, ok := c.(*Connection)
	if !ok || conn.media == nil || session == "" || turn == "" || id == "" || revision <= 0 {
		return fetch(ctx)
	}
	key := mediaKey{session, Encode([]any{"html/1", turn, id, revision})}
	return conn.media.get(ctx, key, 0, nil, fetch)
}
