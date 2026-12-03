package assistant

import (
	"slices"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// ExecutionStop survives card deletion and reopening until the controller has
// durably accepted the stop for this specific execution.
type ExecutionStop struct {
	Work    protocol.RequestID `json:"work"`
	Session protocol.SessionID `json:"session"`
}

func (s *Store) PendingExecutionStops() ([]ExecutionStop, error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	return slices.Clone(data.PendingExecutionStops), err
}

func (s *Store) AcknowledgeExecutionStop(stop ExecutionStop) error {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	index := slices.Index(data.PendingExecutionStops, stop)
	if index < 0 {
		return nil
	}
	data.PendingExecutionStops = slices.Delete(data.PendingExecutionStops, index, index+1)
	return s.save(data)
}
