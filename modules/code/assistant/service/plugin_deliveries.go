package assistant

// PluginDeliveryWake identifies the first claimable effect for an enabled
// binding. Its plugin can drain all queued effects through the claim/ack API.
type PluginDeliveryWake struct {
	PackageID, SourceID, Event, ExternalID string
}

func (s *Store) PendingPluginDeliveryWakes() ([]PluginDeliveryWake, error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, err
	}
	pending := make(map[string]SourceEffect)
	for _, e := range data.SourceEffects {
		if e.State != "pending" || e.Binding == "" {
			continue
		}
		first, ok := pending[e.Binding]
		if !ok || e.Sequence < first.Sequence || e.Sequence == first.Sequence && e.ID < first.ID {
			pending[e.Binding] = e
		}
	}
	var wakes []PluginDeliveryWake
	for _, src := range data.Sources {
		if src.Kind != SourceKindPlugin || !src.Enabled {
			continue
		}
		if e, ok := pending[src.Binding]; ok {
			wakes = append(wakes, PluginDeliveryWake{src.PackageID, src.ID, e.Event, e.ExternalID})
		}
	}
	return wakes, nil
}
