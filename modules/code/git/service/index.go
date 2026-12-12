package git

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/sailry/sailry-harness/sdk/native/files"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"lukechampine.com/blake3"
)

func (s *Service) UpdateIndex(ctx context.Context, root string, input protocol.CommandUpdateGitIndexPayload) (protocol.GitIndex, error) {
	if len(input.Paths) == 0 || len(input.Paths) > maxEntries {
		return protocol.GitIndex{}, invalid("invalid Git index update")
	}
	for _, path := range input.Paths {
		if err := validPath(path); err != nil {
			return protocol.GitIndex{}, err
		}
	}
	switch input.Operation {
	case protocol.GitIndexChangeStage:
		return s.stage(ctx, root, input)
	case protocol.GitIndexChangeUnstage:
	default:
		return protocol.GitIndex{}, invalid("invalid Git index operation")
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	return s.publishIndex(ctx, root, input.ExpectedIndex, input.ExpectedHead, func(_ *gogit.Repository, updates *bytes.Buffer, tree *object.Tree) error {
		for _, path := range input.Paths {
			if err := checkContext(ctx); err != nil {
				return err
			}
			entry, err := headEntry(tree, path)
			if err != nil {
				return err
			}
			// A directory in HEAD is unstaged by its individual files.
			if entry == nil || entry.Mode == filemode.Dir {
				writeIndexEntry(updates, path, 0, plumbing.ZeroHash)
			} else {
				writeIndexEntry(updates, path, entry.Mode, entry.Hash)
			}
		}
		return nil
	}, nil)
}

// writeIndexEntry emits one literal --index-info record. Mode zero removes only
// that path. Git's --replace handles file/directory conflicts for additions.
func writeIndexEntry(updates *bytes.Buffer, path string, mode filemode.FileMode, hash plumbing.Hash) {
	fmt.Fprintf(updates, "%o %s\t%s\x00", uint32(mode), hash.String(), path)
}

// Detached index writes must use Git's own codec. go-git drops flags such
// as assume-unchanged on unrelated entries when re-encoding the whole index.
type gitIndexFileKey struct{}

func (s *Service) indexCandidate(ctx context.Context, root string, anchor *os.Root, original, updates []byte) ([]byte, error) {
	name := "sailry-index-" + rand.Text()
	if original != nil {
		file, err := anchor.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return nil, mapError(err)
		}
		_, err = file.Write(original)
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			_ = anchor.Remove(name)
			return nil, mapError(err)
		}
	}
	defer anchor.Remove(name)
	defer anchor.Remove(name + ".lock")
	ctx = context.WithValue(ctx, gitIndexFileKey{}, filepath.Join(anchor.Name(), name))
	// A detached write is preparation, so it must not notify worktree hooks.
	// Even an empty update needs a candidate when the index was absent.
	args := []string{"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false",
		"update-index", "--force-write-index", "--add", "--replace", "-z", "--index-info"}
	if _, err := s.command(ctx, root, args, updates, false); err != nil {
		return nil, err
	}
	info, err := anchor.Lstat(name)
	if err != nil {
		return nil, mapError(err)
	}
	if !info.Mode().IsRegular() || info.Size() > maxIndexBytes {
		return nil, invalid("expected a bounded regular Git index")
	}
	data, err := anchor.ReadFile(name)
	return data, mapError(err)
}

func (s *Service) publishIndex(ctx context.Context, root, expected string, expectedHead *string, mutate func(*gogit.Repository, *bytes.Buffer, *object.Tree) error, verify func() error) (protocol.GitIndex, error) {
	limited, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	r, err := s.openReadWorktree(limited, root)
	if err != nil {
		return protocol.GitIndex{}, err
	}
	dir, err := gitDir(root, r)
	if err != nil {
		return protocol.GitIndex{}, err
	}
	anchor, err := os.OpenRoot(dir)
	if err != nil {
		return protocol.GitIndex{}, mapError(err)
	}
	defer anchor.Close()
	lock, err := anchor.OpenFile("index.lock", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return protocol.GitIndex{}, fault(protocol.ErrorCodeBusy, "Git index is locked")
	}
	if err != nil {
		return protocol.GitIndex{}, mapError(err)
	}
	owned := true
	defer func() {
		lock.Close()
		if owned {
			_ = anchor.Remove("index.lock")
		}
	}()
	original, revision, err := readIndex(filepath.Join(dir, "index"))
	if err != nil {
		return protocol.GitIndex{}, err
	}
	h, err := head(r)
	if err != nil {
		return protocol.GitIndex{}, err
	}
	if revision != expected || !sameString(h.Head, expectedHead) {
		return protocol.GitIndex{}, conflict()
	}
	idx, err := r.Storer.Index()
	if err != nil {
		return protocol.GitIndex{}, mapError(err)
	}
	for _, entry := range idx.Entries {
		if entry.Stage != 0 {
			return protocol.GitIndex{}, fault(protocol.ErrorCodeConflict, "resolve index conflicts before updating staged paths")
		}
	}
	tree, err := headTree(r)
	if err != nil {
		return protocol.GitIndex{}, err
	}
	var updates bytes.Buffer
	if err := mutate(r, &updates, tree); err != nil {
		return protocol.GitIndex{}, err
	}
	if err := checkContext(limited); err != nil {
		return protocol.GitIndex{}, err
	}
	candidate, err := s.indexCandidate(limited, root, anchor, original, updates.Bytes())
	if err != nil {
		return protocol.GitIndex{}, err
	}
	if err := checkContext(limited); err != nil {
		return protocol.GitIndex{}, err
	}
	if _, err = lock.Write(candidate); err != nil {
		return protocol.GitIndex{}, mapError(err)
	}
	if err = lock.Sync(); err != nil {
		return protocol.GitIndex{}, mapError(err)
	}
	info, err := lock.Stat()
	if err != nil {
		return protocol.GitIndex{}, mapError(err)
	}
	current, e := anchor.Lstat("index.lock")
	if e != nil || !os.SameFile(info, current) {
		owned = false
		return protocol.GitIndex{}, conflict()
	}
	next, err := indexRevision(root, r)
	if err != nil {
		return protocol.GitIndex{}, err
	}
	now, err := head(r)
	if err != nil {
		return protocol.GitIndex{}, err
	}
	if next != expected || !sameString(now.Head, expectedHead) || !sameString(now.Branch, h.Branch) {
		return protocol.GitIndex{}, conflict()
	}
	if verify != nil {
		if err := verify(); err != nil {
			return protocol.GitIndex{}, err
		}
	}
	if err = lock.Close(); err != nil {
		return protocol.GitIndex{}, mapError(err)
	}
	if err = anchor.Rename("index.lock", "index"); err != nil {
		return protocol.GitIndex{}, fault(protocol.ErrorCodeOutcomeUnknown, "Git index publication could not be confirmed")
	}
	owned = false
	if err := syncDirectory(dir); err != nil {
		return protocol.GitIndex{}, fault(protocol.ErrorCodeOutcomeUnknown, "Git index publication could not be confirmed")
	}
	s.Invalidate(root)
	sum := blake3.Sum256(candidate)
	return protocol.GitIndex{Revision: hex.EncodeToString(sum[:])}, nil
}
func sameString(a, b *string) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

// EditIndex transforms the current staged text and compares the observed working
// file revision again immediately before publishing the detached index candidate.
func (s *Service) EditIndex(ctx context.Context, root, path, expectedIndex string, expectedHead *string, expectedSource string, transform func(string) (string, error)) (protocol.GitIndex, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	if err := validPath(path); err != nil {
		return protocol.GitIndex{}, err
	}
	files, err := files.OpenFiles(root, files.RestrictedFiles)
	if err != nil {
		return protocol.GitIndex{}, err
	}
	defer files.Close()
	verify := func() error { _, err := files.CaptureText(ctx, path, expectedSource); return err }
	if err := verify(); err != nil {
		return protocol.GitIndex{}, err
	}
	if err := s.requireUnfiltered(ctx, root, path); err != nil {
		return protocol.GitIndex{}, err
	}
	return s.publishIndex(ctx, root, expectedIndex, expectedHead, func(r *gogit.Repository, updates *bytes.Buffer, _ *object.Tree) error {
		source, err := indexContent(r, path, protocol.MAX_EDIT_BYTES)
		if err != nil {
			return err
		}
		if source.exists && (source.mode != filemode.Regular && source.mode != filemode.Executable || bytes.IndexByte(source.data, 0) >= 0 || !utf8.Valid(source.data)) {
			return invalid("only regular text files support hunk staging")
		}
		if !source.exists {
			filter, _, err := s.NewWatchFilter(ctx, root)
			if err != nil {
				return err
			}
			if filter.matcher != nil && filter.matcher.Match(strings.Split(path, "/"), false) {
				return invalid("ignored files cannot be staged by this operation")
			}
			working, err := workingContent(root, path, protocol.MAX_EDIT_BYTES)
			if err != nil {
				return err
			}
			source.mode = working.mode
		}
		result, err := transform(string(source.data))
		if err != nil {
			return err
		}
		if source.mode == 0 {
			source.mode = filemode.Regular
		}
		hash, err := s.cleanBlob(ctx, root, path, []byte(result))
		if err != nil {
			return err
		}
		writeIndexEntry(updates, path, source.mode, hash)
		return nil
	}, verify)
}
