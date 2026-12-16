package tasks

import (
	"slices"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// ReportPlan is stored in the scheduler payload. The scheduler owns the
// revision, enabled flag and next occurrence returned to the desktop.
type ReportPlan struct {
	ID           string             `json:"id,omitempty"`
	Revision     uint64             `json:"revision,omitempty"`
	Name         string             `json:"name"`
	Bot          string             `json:"bot"`
	Project      protocol.ProjectID `json:"project,omitzero"`
	Instructions string             `json:"instructions"`
	Frequency    string             `json:"frequency"`
	Hour         int                `json:"hour,omitempty"`
	Minute       int                `json:"minute,omitempty"`
	Weekday      int                `json:"weekday,omitempty"`
	Hours        int                `json:"hours,omitempty"`
	Timezone     string             `json:"timezone,omitempty"`
	Paused       bool               `json:"paused,omitempty"`
	Next         int64              `json:"next,omitempty"`
}

type ReportDelivery struct {
	Event   string             `json:"event"`
	PlanID  string             `json:"plan_id"`
	Name    string             `json:"name"`
	Bot     string             `json:"bot"`
	Project protocol.ProjectID `json:"project,omitzero"`
	Session protocol.SessionID `json:"session,omitzero"`
	Turn    protocol.TurnID    `json:"turn,omitzero"`
	At      int64              `json:"at"`
	State   string             `json:"state"`
	Body    string             `json:"body,omitempty"`
}

type ProjectReports struct {
	Plans      []ReportPlan     `json:"plans"`
	Deliveries []ReportDelivery `json:"deliveries"`
}

func (s *Store) ReportDeliveries() ([]ReportDelivery, error) {
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return nil, err
	}
	return slices.Clone(data.ReportDeliveries), nil
}

// RecordReportDelivery keeps a bounded history independent of plan edits
// and deletion. Retrying a wake cannot overwrite a completed turn.
func (s *Store) RecordReportDelivery(d ReportDelivery) error {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	d.Body = TruncateUTF8Bytes(d.Body, 8192)
	for i, prev := range data.ReportDeliveries {
		if prev.Event != d.Event {
			continue
		}
		if prev.Turn != (protocol.TurnID{}) {
			return nil
		}
		data.ReportDeliveries[i] = d
		return s.save(data)
	}
	data.ReportDeliveries = append([]ReportDelivery{d}, data.ReportDeliveries[:min(len(data.ReportDeliveries), 99)]...)
	return s.save(data)
}

func (s *Store) FinishReportDelivery(turn protocol.TurnID, session protocol.SessionID, at int64, body string, success bool) error {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	for i := range data.ReportDeliveries {
		d := &data.ReportDeliveries[i]
		if d.Turn == turn && d.Session == session && d.State == "pending" {
			d.At = at
			d.Body = TruncateUTF8Bytes(body, 8192)
			d.State = "failed"
			if success {
				d.State = "sent"
			}
			return s.save(data)
		}
	}
	return nil
}

// ReportTask pairs current state with the latest occurrence of each milestone
// in the report window. Later edits do not change the date of acceptance.
type ReportTask struct {
	Item
	Delivered, Accepted, Returned, MovedToDone, ProgressAt int64
}

// ReportTasks reads items and milestones from the same authorized snapshot.
func (s *Store) ReportTasks(projects map[protocol.ProjectID]string, node protocol.NodeID, from, through int64) ([]ReportTask, error) {
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return nil, err
	}
	var tasks []ReportTask
	index := make(map[uint64]int)
	for _, it := range data.Items {
		if _, ok := projects[it.Project]; !ok || it.Node != (protocol.NodeID{}) && it.Node != node {
			continue
		}
		index[it.ID] = len(tasks)
		tasks = append(tasks, ReportTask{Item: it})
	}
	for _, r := range data.Records {
		i, ok := index[r.ItemID]
		if !ok || r.At < from || r.At > through {
			continue
		}
		t := &tasks[i]
		switch r.Kind {
		case RecordDelivered:
			t.Delivered = max(t.Delivered, r.At)
		case RecordReturned:
			t.Returned = max(t.Returned, r.At)
		case RecordAccepted:
			t.Accepted = max(t.Accepted, r.At)
		case RecordMoved:
			if r.Status == Done && r.PreviousStatus != Done {
				t.MovedToDone = max(t.MovedToDone, r.At)
			}
		case RecordProgress:
			t.ProgressAt = max(t.ProgressAt, r.At)
		}
	}
	return tasks, nil
}
