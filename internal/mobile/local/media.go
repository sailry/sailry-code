package local

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"lukechampine.com/blake3"
)

const (
	maxMedia     = 64 << 20
	mediaBudget  = 128 << 20
	mediaEntries = 512
	mediaChunk   = 1 << 20
	mediaMagic   = "SailryMedia2"
	mediaSumSize = 32
)

func mediaName(session, key string) string {
	return digest(session) + "-" + digest(key)
}

// Called under mediaMu. Never recreate the pairing directory after Forget.
func (s *Store) checkMedia(ctx context.Context, session string, create bool) error {
	if s.mediaDir == "" {
		return ErrUnavailable
	}
	if session == "" {
		return errInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Lstat(s.mediaDir)
	if create && errors.Is(err, os.ErrNotExist) {
		return os.Mkdir(s.mediaDir, 0700)
	}
	if err == nil && !info.IsDir() {
		return errInvalid
	}
	return err
}

// File layout: magic, plaintext payload, BLAKE3 checksum. The route scope
// and session/key digests detect misplaced files, not malicious rewrites.
func (s *Store) mediaHash(name string) *blake3.Hasher {
	h := blake3.New(mediaSumSize, nil)
	h.Write([]byte(mediaMagic + s.scope + name))
	return h
}

// ReadMedia returns a miss for absent files and never returns partial data.
func (s *Store) ReadMedia(ctx context.Context, session, key string) ([]byte, bool, error) {
	if s == nil {
		return nil, false, ErrUnavailable
	}
	s.mediaMu.Lock()
	defer s.mediaMu.Unlock()
	if key == "" {
		return nil, false, errInvalid
	}
	if err := s.checkMedia(ctx, session, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	name := mediaName(session, key)
	path := filepath.Join(s.mediaDir, name)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, false, errInvalid
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	var magic [len(mediaMagic)]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return nil, false, errInvalid
	}
	if string(magic[:]) != mediaMagic {
		return nil, false, nil // Older encrypted cache entries have no magic.
	}
	size := info.Size() - int64(len(magic)) - mediaSumSize
	if size < 0 || size > maxMedia {
		return nil, false, errInvalid
	}
	h := s.mediaHash(name)
	data := make([]byte, size)
	for offset := 0; offset < len(data); offset += mediaChunk {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		chunk := data[offset:min(len(data), offset+mediaChunk)]
		if _, err := io.ReadFull(f, chunk); err != nil {
			return nil, false, errInvalid
		}
		h.Write(chunk)
	}
	var sum [mediaSumSize]byte
	if _, err := io.ReadFull(f, sum[:]); err != nil || !bytes.Equal(sum[:], h.Sum(nil)) {
		return nil, false, errInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	now := time.Now()
	_ = os.Chtimes(path, now, now)
	return data, true, nil
}

// WriteMedia atomically replaces one attachment without copying the entire
// payload into a second buffer or holding the message store's connection.
func (s *Store) WriteMedia(ctx context.Context, session, key string, data []byte) error {
	return s.writeMedia(ctx, session, key, data, mediaBudget, mediaEntries)
}

func (s *Store) writeMedia(ctx context.Context, session, key string, data []byte, budget int64, limit int) error {
	if s == nil {
		return ErrUnavailable
	}
	s.mediaMu.Lock()
	defer s.mediaMu.Unlock()
	if key == "" || len(data) > maxMedia {
		return errInvalid
	}
	if err := s.checkMedia(ctx, session, true); err != nil {
		return err
	}
	name := mediaName(session, key)
	f, err := os.CreateTemp(s.mediaDir, name+".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err := f.WriteString(mediaMagic); err != nil {
		return err
	}
	h := s.mediaHash(name)
	for offset := 0; offset < len(data); offset += mediaChunk {
		if err := ctx.Err(); err != nil {
			return err
		}
		chunk := data[offset:min(len(data), offset+mediaChunk)]
		h.Write(chunk)
		if _, err := f.Write(chunk); err != nil {
			return err
		}
	}
	if _, err := f.Write(h.Sum(nil)); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), filepath.Join(s.mediaDir, name)); err != nil {
		return err
	}
	return s.trimMedia(name, budget, limit)
}

// The small route-wide directory doubles as the index. Count on-disk
// bytes and use modification times as persistent last-use timestamps.
func (s *Store) trimMedia(newest string, budget int64, limit int) error {
	entries, err := os.ReadDir(s.mediaDir)
	if err != nil {
		return err
	}
	var files []os.FileInfo
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".pending-") {
			if err := os.Remove(filepath.Join(s.mediaDir, entry.Name())); err != nil {
				return err
			}
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		budget -= info.Size()
		limit--
		if info.Name() != newest {
			files = append(files, info)
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].ModTime().Before(files[j].ModTime()) })
	for _, file := range files {
		if budget >= 0 && limit >= 0 {
			break
		}
		if err := os.Remove(filepath.Join(s.mediaDir, file.Name())); err != nil {
			return err
		}
		budget += file.Size()
		limit++
	}
	return nil
}

// RemoveMedia removes all attachments for one session of this route.
func (s *Store) RemoveMedia(ctx context.Context, session string) error {
	if s == nil {
		return ErrUnavailable
	}
	s.mediaMu.Lock()
	defer s.mediaMu.Unlock()
	if err := s.checkMedia(ctx, session, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	entries, err := os.ReadDir(s.mediaDir)
	if err != nil {
		return err
	}
	prefix := digest(session) + "-"
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), prefix) {
			if err := os.Remove(filepath.Join(s.mediaDir, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}
