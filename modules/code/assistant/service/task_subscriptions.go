package assistant

import "sync"

// Protected by subsMu, which serializes registration and removal independently
// of profile store locks. Separate handles for the same path share an invalidation.
var (
	subsMu           sync.Mutex
	storeSubscribers = make(map[string]map[*storeSubscription]struct{})
)

type storeSubscription struct {
	mu      sync.Mutex
	fn      func()
	removed bool
}

// Subscribe runs invalidate outside store locks after successful writes to this
// profile, including writes through other Store handles. The returned function
// is safe to call more than once and waits for any in-flight callback to finish
// before returning.
func (s *Store) Subscribe(invalidate func()) func() {
	if s.path == "" || s.pathErr != nil || invalidate == nil {
		return func() {}
	}
	path := s.path
	sub := &storeSubscription{fn: invalidate}
	subsMu.Lock()
	if storeSubscribers[path] == nil {
		storeSubscribers[path] = make(map[*storeSubscription]struct{})
	}
	storeSubscribers[path][sub] = struct{}{}
	subsMu.Unlock()
	return func() {
		subsMu.Lock()
		if subs := storeSubscribers[path]; subs != nil {
			delete(subs, sub)
			if len(subs) == 0 {
				delete(storeSubscribers, path)
			}
		}
		subsMu.Unlock()
		sub.mu.Lock()
		sub.removed = true
		sub.mu.Unlock()
	}
}

func (s *Store) notifySubscribers() {
	if s.path == "" {
		return
	}
	subsMu.Lock()
	subs := storeSubscribers[s.path]
	if len(subs) == 0 {
		subsMu.Unlock()
		return
	}
	snapshot := make([]*storeSubscription, 0, len(subs))
	for sub := range subs {
		snapshot = append(snapshot, sub)
	}
	subsMu.Unlock()
	for _, sub := range snapshot {
		sub.mu.Lock()
		if !sub.removed && sub.fn != nil {
			sub.fn()
		}
		sub.mu.Unlock()
	}
}
