package assistant

// Protected by storeMu, which serializes registration, notification and removal
// with profile writes. Separate handles for the same path share an invalidation.
var storeSubscribers = make(map[string]map[*storeSubscription]func())

type storeSubscription byte

// Subscribe runs invalidate after successful writes to this profile, including
// writes through other Store handles. The callback runs synchronously under
// the Store lock and must only mark a projection stale, not call the Store or
// unsubscribe. The returned function is safe to call more than once and waits
// for any in-flight callback to finish before returning.
func (s *Store) Subscribe(invalidate func()) func() {
	if s.path == "" || s.pathErr != nil || invalidate == nil {
		return func() {}
	}
	path, token := s.path, new(storeSubscription)
	storeMu.Lock()
	if storeSubscribers[path] == nil {
		storeSubscribers[path] = make(map[*storeSubscription]func())
	}
	storeSubscribers[path][token] = invalidate
	storeMu.Unlock()
	return func() {
		storeMu.Lock()
		defer storeMu.Unlock()
		delete(storeSubscribers[path], token)
		if len(storeSubscribers[path]) == 0 {
			delete(storeSubscribers, path)
		}
	}
}

func (s *Store) notifySubscribers() {
	for _, invalidate := range storeSubscribers[s.path] {
		invalidate()
	}
}
