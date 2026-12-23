package git

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	fdiff "github.com/go-git/go-git/v5/plumbing/format/diff"
	idxfmt "github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func StatusArgs(drivers []string) []string {
	args := []string{"--no-optional-locks", "-c", "core.fsmonitor=false"}
	drivers = append([]string(nil), drivers...)
	sort.Strings(drivers)
	for _, driver := range drivers {
		for _, setting := range []string{"clean=", "process=", "required=false"} {
			args = append(args, "-c", "filter."+driver+"."+setting)
		}
	}
	// Branch sync computes divergence separately. Avoid walking history on
	// every worktree refresh, especially on large tracking branches.
	return append(args, "status", "--porcelain=v2", "-z", "--branch", "--no-ahead-behind", "--untracked-files=all", "--no-renames")
}

// nativeFilterDrivers uses the same read scope as status when go-git cannot
// resolve global settings (for example, a service without HOME). Read only
// keys, never filter commands, and keep config output out of the journal.
func (s *Service) nativeFilterDrivers(ctx context.Context, root string) ([]string, error) {
	limited, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	args := []string{"--git-dir=.git", "config", "--includes", "--null", "--name-only", "--get-regexp", `^filter\..+\.(clean|process|required)$`}
	result, err := s.run(context.WithValue(limited, gitReadKey{}, true), root, args, nil)
	if err != nil {
		return nil, mapError(err)
	}
	if result.ExitCode == 1 && len(result.Stdout) == 0 && len(result.Stderr) == 0 && !result.Truncated {
		return nil, nil // No matching keys.
	}
	raw, terminated := strings.CutSuffix(string(result.Stdout), "\x00")
	if result.ExitCode != 0 || result.Truncated || result.InvalidUTF8 || !terminated {
		return nil, fault(protocol.ErrorCodeUnavailable, "could not read Git filter names")
	}
	var drivers []string
	for key := range strings.SplitSeq(raw, "\x00") {
		rest, ok := strings.CutPrefix(key, "filter.")
		end := strings.LastIndexByte(rest, '.')
		if !ok || end <= 0 {
			return nil, fault(protocol.ErrorCodeUnavailable, "invalid Git filter name")
		}
		drivers = append(drivers, rest[:end])
	}
	sort.Strings(drivers)
	return slices.Compact(drivers), nil
}

func (s *Service) filterDrivers(ctx context.Context, root string, r *gogit.Repository) ([]string, error) {
	config, err := readFilterConfig(r)
	if err != nil {
		return s.nativeFilterDrivers(ctx, root)
	}
	seen := map[string]bool{}
	if config.Raw != nil {
		for _, section := range config.Raw.Sections {
			if section.Name == "filter" {
				for _, sub := range section.Subsections {
					for _, option := range sub.Options {
						if option.Key == "clean" || option.Key == "process" || option.Key == "required" {
							seen[sub.Name] = true
						}
					}
				}
			}
		}
	}
	result := []string{}
	for name := range seen {
		result = append(result, name)
	}
	sort.Strings(result)
	return result, nil
}
func (s *Service) Status(ctx context.Context, root string) (protocol.GitStatus, error) {
	if err := checkContext(ctx); err != nil {
		return protocol.GitStatus{}, statusFailure(err, protocol.GitInspectionDeadlineExceeded)
	}
	s.mu.Lock()
	slot := s.statuses[root]
	if slot == nil || !slot.expires.IsZero() && !s.now().Before(slot.expires) {
		owned, cancel := context.WithCancel(s.ctx)
		slot = &statusSlot{done: make(chan struct{}), cancel: cancel}
		s.statuses[root] = slot
		go func(slot *statusSlot) {
			value, err := s.readStatus(owned, root, false)
			s.mu.Lock()
			slot.value, slot.err = value, err
			const ttl = time.Second
			slot.expires = s.now().Add(ttl)
			if s.statuses[root] == slot {
				if err != nil {
					delete(s.statuses, root)
				} else {
					done := slot.done
					time.AfterFunc(ttl, func() {
						s.mu.Lock()
						defer s.mu.Unlock()
						if current := s.statuses[root]; current != nil && current.done == done {
							delete(s.statuses, root)
						}
					})
				}
			}
			close(slot.done)
			slot.cancel()
			s.mu.Unlock()
		}(slot)
	}
	slot.observers++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		slot.observers--
		if slot.observers == 0 && slot.expires.IsZero() {
			slot.cancel()
			// A later caller starts its own read instead of joining this
			// cancelled one while Git is still stopping.
			if s.statuses[root] == slot {
				delete(s.statuses, root)
			}
		}
		s.mu.Unlock()
	}()
	select {
	case <-ctx.Done():
		return protocol.GitStatus{}, statusFailure(mapError(ctx.Err()), protocol.GitInspectionDeadlineExceeded)
	case <-slot.done:
		if err := checkContext(ctx); err != nil {
			return protocol.GitStatus{}, statusFailure(err, protocol.GitInspectionDeadlineExceeded)
		}
		result := slot.value
		result.Entries = append([]protocol.GitEntry(nil), result.Entries...)
		result.Repositories = append([]string(nil), result.Repositories...)
		return result, slot.err
	}
}

const freshStatusRetries = 3

// FreshStatus samples the checkout at the time of a review or admission.
func (s *Service) FreshStatus(ctx context.Context, root string) (protocol.GitStatus, error) {
	return s.readStatus(ctx, root, true)
}

func (s *Service) readStatus(ctx context.Context, root string, strict bool) (protocol.GitStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	maxRetries := 1
	if strict {
		maxRetries = freshStatusRetries
	}
	var firstErr error
	for attempt := 0; ; attempt++ {
		value, err := s.readStatusSnapshot(ctx, root, strict)
		if attempt > 0 && err == nil && value.Kind == protocol.RepositoryKindDirectory {
			// The repository disappeared between reads; no Git snapshot was verified.
			return protocol.GitStatus{}, firstErr
		}
		var failure *protocol.Fault
		if !errors.As(err, &failure) || failure.Code != protocol.ErrorCodeConflict ||
			(failure.GitInspectionReason != protocol.GitInspectionIndexChanged && failure.GitInspectionReason != protocol.GitInspectionHeadChanged) {
			return value, err
		}
		if attempt == 0 {
			firstErr = err
		}
		if attempt >= maxRetries {
			if !strict && failure.GitInspectionReason == protocol.GitInspectionIndexChanged {
				return value, nil
			}
			return protocol.GitStatus{}, err
		}
		if stopped := s.waitStatusRetry(ctx); stopped != nil {
			return protocol.GitStatus{}, statusFailure(stopped, protocol.GitInspectionDeadlineExceeded)
		}
	}
}

func (s *Service) waitStatusRetry(ctx context.Context) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if s.retryBackoff <= 0 {
		return nil
	}
	timer := time.NewTimer(s.retryBackoff)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return mapError(ctx.Err())
	case <-timer.C:
		return checkContext(ctx)
	}
}

type indexedLineStats struct {
	index    int
	staged   protocol.GitLineStats
	unstaged protocol.GitLineStats
	diff     protocol.GitLineStats
}

func (s *Service) readStatusSnapshot(ctx context.Context, root string, strict bool) (protocol.GitStatus, error) {
	r, err := s.openDiffWorktree(ctx, root)
	if err != nil {
		if _, e := os.Lstat(filepath.Join(root, ".git")); isMissingPathError(e) {
			return protocol.GitStatus{Kind: protocol.RepositoryKindDirectory, Entries: []protocol.GitEntry{}, Repositories: childRepositories(ctx, root)}, nil
		}
		return protocol.GitStatus{}, statusFailure(err, protocol.GitInspectionWorktreeOpenFailed)
	}
	beforeHead, err := head(r)
	if err != nil {
		return protocol.GitStatus{}, statusFailure(err, protocol.GitInspectionHeadReadFailed)
	}
	revision, err := indexRevision(root, r)
	if err != nil {
		return protocol.GitStatus{}, statusFailure(err, protocol.GitInspectionIndexReadFailed)
	}
	drivers, err := s.filterDrivers(ctx, root, r)
	if err != nil {
		return protocol.GitStatus{}, statusFailure(err, protocol.GitInspectionFilterConfigReadFailed)
	}
	// An external clean or process filter can hang instead of exiting with
	// an error. Reserve the last quarter of a background read for the same
	// filter-free retry. Review and admission keep the full original deadline.
	deadline, _ := ctx.Deadline() // readStatus bounds the entire snapshot.
	first := ctx
	if len(drivers) > 0 && !strict {
		var cancel context.CancelFunc
		first, cancel = context.WithDeadline(ctx, deadline.Add(-time.Until(deadline)/4))
		defer cancel()
	}
	capture, err := s.command(first, root, StatusArgs(nil), nil, true)
	if err != nil && len(drivers) > 0 && ctx.Err() == nil && time.Until(deadline) > 0 {
		capture, err = s.command(ctx, root, StatusArgs(drivers), nil, true)
	}
	if err != nil {
		// Git's own timer may fire just before the matching context timer.
		if ctx.Err() != context.Canceled && time.Until(deadline) <= 0 {
			return protocol.GitStatus{}, statusFailure(mapError(context.DeadlineExceeded), protocol.GitInspectionDeadlineExceeded)
		}
		return protocol.GitStatus{}, statusCommandFailure(err, capture)
	}
	result, err := ParseStatus(capture.Stdout, capture.Truncated)
	if err != nil {
		return protocol.GitStatus{}, err
	}
	filtered := result.Entries[:0]
	// Line statistics only need regular file sizes. Avoid retaining a
	// FileInfo or a path error for each entry while the worker runs.
	sizes := make([]int64, 0, len(result.Entries))
	for _, entry := range result.Entries {
		if err := checkContext(ctx); err != nil {
			return protocol.GitStatus{}, statusFailure(err, protocol.GitInspectionDeadlineExceeded)
		}
		path, e := safePath(root, entry.Path)
		if e != nil {
			result.OmittedPaths++
			continue
		}
		info, statErr := os.Lstat(path)
		var size int64
		if statErr == nil {
			if info.ModTime().UnixMilli() >= 0 {
				entry.ModifiedMs = ptr(uint64(info.ModTime().UnixMilli()))
			}
			if info.Mode().IsRegular() {
				size = info.Size()
			}
		}
		filtered = append(filtered, entry)
		sizes = append(sizes, size)
	}

	// Line statistics run under their own sub-deadline (capped at half the
	// remaining context deadline) so slow blob/NTFS scans leave uncounted
	// markers instead of failing the status command.
	share := s.stats
	if deadline, ok := ctx.Deadline(); ok {
		if half := time.Until(deadline) / 2; half < share {
			share = max(half, 0)
		}
	}
	recheckRepo := r
	if share > 0 && slices.ContainsFunc(filtered, func(entry protocol.GitEntry) bool { return !entry.Conflicted }) {
		budget := time.Now().Add(share)
		counting, stop := context.WithDeadline(ctx, budget)
		snapshot := append([]protocol.GitEntry(nil), filtered...)
		updates := make(chan indexedLineStats, len(snapshot))
		go func(entries []protocol.GitEntry) {
			defer close(updates)
			if counting.Err() != nil || time.Until(budget) <= 0 {
				return
			}
			tree, treeErr := headTree(r)
			var staged map[string]*idxfmt.Entry
			var indexErr error
			if counting.Err() == nil && time.Until(budget) > 0 {
				var idx *idxfmt.Index
				if idx, indexErr = r.Storer.Index(); indexErr == nil {
					staged = make(map[string]*idxfmt.Entry, len(idx.Entries))
					for _, item := range idx.Entries {
						if staged[item.Name] == nil {
							staged[item.Name] = item
						}
					}
				}
			}
			// The unstaged side of a count is the content Git would store, so a
			// file whose line endings are converted counts its edited lines only.
			// A file behind a filter driver counts no lines and its driver is not run again.
			paths := make([]string, 0, len(entries))
			for _, entry := range entries {
				if entry.Unstaged != nil && !entry.Conflicted {
					paths = append(paths, entry.Path)
				}
			}
			var ids map[string]plumbing.Hash
			var driven map[string]bool
			if len(paths) > 0 && counting.Err() == nil && time.Until(budget) > 0 {
				driven = s.filtered(counting, root, r, paths)
				paths = slices.DeleteFunc(paths, func(path string) bool { return driven[path] })
				if len(paths) > 0 && counting.Err() == nil && time.Until(budget) > 0 {
					ids = s.storedIDs(counting, root, paths, statLimit)
				}
			}
			reader := worktreeReader{root: root}
			defer reader.close()
			// The names arrive in path order. Reserve once for the largest
			// eligible file instead of repeatedly doubling the scratch buffer.
			// These earlier stats are hints only: read rechecks every path.
			var largest int64
			for i, entry := range entries {
				if !entry.Conflicted && !driven[entry.Path] && sizes[i] <= statLimit {
					largest = max(largest, sizes[i])
				}
			}
			if largest > 0 && counting.Err() == nil && time.Until(budget) > 0 {
				reader.buf.Grow(int(largest) + bytes.MinRead)
			}
			for i, entry := range entries {
				if entry.Conflicted || counting.Err() != nil || time.Until(budget) <= 0 {
					continue
				}
				committed, committedErr := content{}, treeErr
				if committedErr == nil {
					committed, committedErr = treeSide(tree, entry.Path)
				}
				indexed, indexedErr := content{}, indexErr
				if item := staged[entry.Path]; indexedErr == nil && item != nil {
					indexed = content{hash: item.Hash, mode: item.Mode, exists: true}
				}
				shared := committedErr == nil && indexedErr == nil && sameContent(committed, indexed)
				if indexedErr == nil && time.Until(budget) > 0 {
					indexed, indexedErr = indexed.loadBlob(r, statLimit)
				}
				if shared {
					committed, committedErr = indexed, indexedErr
				} else if committedErr == nil && time.Until(budget) > 0 {
					committed, committedErr = committed.loadBlob(r, statLimit)
				}
				if counting.Err() != nil || time.Until(budget) <= 0 {
					return
				}
				var working content
				var workingErr error
				if driven[entry.Path] {
					working, workingErr = opaque(root, entry.Path)
				} else if sizes[i] > statLimit {
					// A file over the limit is neither read nor hashed: status
					// already says that it changed.
					working = content{exists: true, binary: true, large: true}
				} else {
					working, workingErr = reader.read(entry.Path, statLimit)
					if workingErr == nil {
						working = stored(working, ids[entry.Path])
					}
				}
				if counting.Err() != nil || time.Until(budget) <= 0 {
					return
				}
				// An entry changed on one side only needs one comparison.
				stagedDiff := lineStats(committed, indexed, committedErr, indexedErr, time.Until(budget))
				unstagedDiff := lineStats(indexed, working, indexedErr, workingErr, time.Until(budget))
				var totalDiff protocol.GitLineStats
				switch {
				case committedErr == nil && indexedErr == nil && sameContent(committed, indexed):
					totalDiff = unstagedDiff
				case indexedErr == nil && workingErr == nil && sameContent(indexed, working):
					totalDiff = stagedDiff
				default:
					totalDiff = lineStats(committed, working, committedErr, workingErr, time.Until(budget))
				}
				updates <- indexedLineStats{index: i, staged: stagedDiff, unstaged: unstagedDiff, diff: totalDiff}
			}
		}(snapshot)

		completed := false
	collect:
		for {
			select {
			case item, ok := <-updates:
				if !ok {
					completed = true
					break collect
				}
				filtered[item.index].StagedDiff = item.staged
				filtered[item.index].UnstagedDiff = item.unstaged
				filtered[item.index].Diff = item.diff
			case <-counting.Done():
				break collect
			}
		}
		stop()
		if !completed {
			for {
				select {
				case item, ok := <-updates:
					if !ok {
						completed = true
						goto doneStats
					}
					filtered[item.index].StagedDiff = item.staged
					filtered[item.index].UnstagedDiff = item.unstaged
					filtered[item.index].Diff = item.diff
				default:
					goto doneStats
				}
			}
		doneStats:
			if !completed {
				if err := checkContext(ctx); err != nil {
					return protocol.GitStatus{}, statusFailure(err, protocol.GitInspectionDeadlineExceeded)
				}
				recheckRepo, err = s.openReadWorktree(ctx, root)
				if err != nil {
					return protocol.GitStatus{}, statusFailure(err, protocol.GitInspectionWorktreeOpenFailed)
				}
			}
		}
	}

	if err := checkContext(ctx); err != nil {
		return protocol.GitStatus{}, statusFailure(err, protocol.GitInspectionDeadlineExceeded)
	}
	next, err := indexRevision(root, recheckRepo)
	if err != nil {
		return protocol.GitStatus{}, statusFailure(err, protocol.GitInspectionIndexRecheckFailed)
	}
	afterHead, err := head(recheckRepo)
	if err != nil {
		return protocol.GitStatus{}, statusFailure(err, protocol.GitInspectionHeadRecheckFailed)
	}
	if !sameString(result.Head, beforeHead.Head) || !sameString(result.Branch, beforeHead.Branch) ||
		!sameString(result.Head, afterHead.Head) || !sameString(result.Branch, afterHead.Branch) {
		return protocol.GitStatus{}, statusFault(protocol.ErrorCodeConflict, "Git metadata changed during status inspection", protocol.GitInspectionHeadChanged)
	}
	result.IndexRevision = ptr(next)
	result.Entries = filtered
	if next != revision {
		return result, statusFault(protocol.ErrorCodeConflict, "Git metadata changed during status inspection", protocol.GitInspectionIndexChanged)
	}
	return result, nil
}

// lineStats counts the changed lines between two sides that were already
// read. A side that could not be read, a side over the inspection limit and a
// comparison that ran out of time leave the scope marked as uncounted. Binary
// content counts no lines.
func lineStats(before, after content, beforeErr, afterErr error, limit time.Duration) protocol.GitLineStats {
	if beforeErr != nil || afterErr != nil {
		return protocol.GitLineStats{Truncated: true}
	}
	if sameContent(before, after) {
		return protocol.GitLineStats{}
	}
	if before.large || after.large || limit <= 0 {
		return protocol.GitLineStats{Truncated: true}
	}
	if before.binary || after.binary || bytes.IndexByte(before.data, 0) >= 0 || bytes.IndexByte(after.data, 0) >= 0 || !utf8.Valid(before.data) || !utf8.Valid(after.data) {
		return protocol.GitLineStats{}
	}
	started := time.Now()
	// The line diff strips equal edges after interning both files. Strip
	// those same complete lines before building its strings and line table.
	a, b := changedLines(before.data, after.data)
	var stats protocol.GitLineStats
	if len(a) == 0 || len(b) == 0 {
		stats.Additions, stats.Deletions = countLines(b), countLines(a)
		stats.Truncated = time.Since(started) >= limit
		return stats
	}
	for _, chunk := range chunksWithin(a, b, limit) {
		lines := uint64(strings.Count(chunk.Content(), "\n"))
		if chunk.Content() != "" && !strings.HasSuffix(chunk.Content(), "\n") {
			lines++
		}
		switch chunk.Type() {
		case fdiff.Add:
			stats.Additions += lines
		case fdiff.Delete:
			stats.Deletions += lines
		}
	}
	stats.Truncated = time.Since(started) >= limit
	return stats
}

func changedLines(a, b []byte) ([]byte, []byte) {
	for {
		n := bytes.IndexByte(a, '\n') + 1
		if n == 0 || !bytes.HasPrefix(b, a[:n]) {
			break
		}
		a, b = a[n:], b[n:]
	}
	for len(a) > 0 && len(b) > 0 {
		i := bytes.LastIndexByte(a[:len(a)-1], '\n') + 1
		j := bytes.LastIndexByte(b[:len(b)-1], '\n') + 1
		if !bytes.Equal(a[i:], b[j:]) {
			break
		}
		a, b = a[:i], b[:j]
	}
	return a, b
}

func countLines(data []byte) uint64 {
	n := bytes.Count(data, []byte{'\n'})
	if len(data) > 0 && data[len(data)-1] != '\n' {
		n++
	}
	return uint64(n)
}

// ParseStatus reads source-native porcelain v2, including its NUL-framed paths.
func ParseStatus(data []byte, truncated bool) (protocol.GitStatus, error) {
	result := protocol.GitStatus{Kind: protocol.RepositoryKindUnborn, Entries: []protocol.GitEntry{}, Truncated: truncated, Repositories: []string{}}
	if truncated {
		result.OmittedPaths++
		if end := bytes.LastIndexByte(data, 0); end >= 0 {
			data = data[:end+1]
		} else {
			data = nil
		}
	} else if len(data) == 0 || data[len(data)-1] != 0 {
		return result, statusFault(protocol.ErrorCodeUnavailable, "incomplete Git status output", protocol.GitInspectionIncompleteOutput)
	}
	if !utf8.Valid(data) {
		return result, statusFault(protocol.ErrorCodeUnavailable, "Git status contains unsupported path encoding", protocol.GitInspectionUnsupportedEncoding)
	}
	// Two records are required branch headers. Reserve only the bounded
	// number of entries and keep long-lived refs independent of the capture.
	records := bytes.Count(data, []byte{0})
	result.Entries = make([]protocol.GitEntry, 0, min(maxEntries, max(records-2, 0)))
	oidHeaders, branchHeaders := 0, 0
	for record := range strings.SplitSeq(strings.TrimSuffix(string(data), "\x00"), "\x00") {
		if h, ok := strings.CutPrefix(record, "# branch.oid "); ok {
			oidHeaders++
			if h != "(initial)" {
				result.Head = ptr(strings.Clone(h))
				result.Kind = protocol.RepositoryKindReady
			}
			continue
		}
		if b, ok := strings.CutPrefix(record, "# branch.head "); ok {
			branchHeaders++
			if b != "(detached)" {
				result.Branch = ptr(strings.Clone(b))
			}
			continue
		}
		if strings.HasPrefix(record, "# ") {
			continue
		}
		entry := protocol.GitEntry{Diff: protocol.GitLineStats{Truncated: true}}
		if path, ok := strings.CutPrefix(record, "? "); ok {
			entry.Path = path
			entry.Untracked = true
			entry.UnstagedDiff.Truncated = true
		} else {
			count := 9
			if strings.HasPrefix(record, "u ") {
				count = 11
				entry.Conflicted = true
			} else if !strings.HasPrefix(record, "1 ") {
				return result, statusFault(protocol.ErrorCodeUnavailable, "invalid Git status output", protocol.GitInspectionInvalidRecord)
			}
			fields := strings.SplitN(record, " ", count)
			if len(fields) != count || len(fields[1]) != 2 {
				return result, statusFault(protocol.ErrorCodeUnavailable, "incomplete Git status record", protocol.GitInspectionInvalidRecord)
			}
			entry.Path = fields[count-1]
			if !entry.Conflicted {
				var e error
				entry.Staged, e = statusKind(fields[1][0])
				if e != nil {
					return result, e
				}
				entry.Unstaged, e = statusKind(fields[1][1])
				if fields[1][1] == 'A' {
					entry.Staged = ptr(protocol.GitChangeKindAdded)
					entry.Unstaged = ptr(protocol.GitChangeKindModified)
				}
				if e != nil {
					return result, e
				}
			}
			entry.StagedDiff.Truncated = entry.Staged != nil || entry.Conflicted
			entry.UnstagedDiff.Truncated = entry.Unstaged != nil || entry.Conflicted
		}
		if len(result.Entries) == maxEntries {
			// Only a usable path can cause the first overflow. After that
			// each omitted record counts once regardless of its path.
			result.Truncated = result.Truncated || validPath(entry.Path) == nil
			result.OmittedPaths++
			continue
		}
		if validPath(entry.Path) != nil {
			result.OmittedPaths++
			continue
		}
		result.Entries = append(result.Entries, entry)
	}
	if oidHeaders != 1 || branchHeaders != 1 {
		return result, statusFault(protocol.ErrorCodeUnavailable, "incomplete Git status headers", protocol.GitInspectionIncompleteHeaders)
	}
	sort.Slice(result.Entries, func(i, j int) bool { return result.Entries[i].Path < result.Entries[j].Path })
	return result, nil
}
func statusKind(code byte) (*protocol.GitChangeKind, error) {
	switch code {
	case '.':
		return nil, nil
	case 'M':
		return ptr(protocol.GitChangeKindModified), nil
	case 'T':
		return ptr(protocol.GitChangeKindTypeChanged), nil
	case 'D':
		return ptr(protocol.GitChangeKindDeleted), nil
	case 'A':
		return ptr(protocol.GitChangeKindAdded), nil
	}
	return nil, statusFault(protocol.ErrorCodeUnavailable, "unsupported Git status classification", protocol.GitInspectionUnsupportedStatus)
}

func childRepositories(ctx context.Context, root string) []string {
	found := []string{}
	anchor, err := os.OpenRoot(root)
	if err != nil {
		return found
	}
	defer anchor.Close()
	directory, err := anchor.Open(".")
	if err != nil {
		return found
	}
	defer directory.Close()
	children, _ := directory.ReadDir(2000)
	for _, entry := range children {
		if checkContext(ctx) != nil {
			break
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !entry.IsDir() || validPath(name) != nil {
			continue
		}
		child, err := anchor.OpenRoot(name)
		if err != nil {
			continue
		}
		metadata, err := child.Lstat(".git")
		child.Close()
		if err == nil && (metadata.IsDir() || metadata.Mode().IsRegular()) {
			found = append(found, name)
		}
	}
	sort.Strings(found)
	return found[:min(len(found), 50)]
}
