package assistant

import (
	"errors"
	"fmt"
	"time"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// SailryChat points at the owner's current Sailry discussion, where channel
// owner messages and Sailry's reports are queued.
type SailryChat struct {
	Session   protocol.SessionID `json:"session,omitzero"`
	UpdatedAt int64              `json:"updated_at,omitempty"`
}

// storedSailryChat is the pointer as profiles store it. Older profiles also
// carry the retired daily report settings: they still decode and are dropped
// on the next write.
type storedSailryChat struct {
	SailryChat
	Revision     uint64 `json:"revision,omitempty"`
	Enabled      bool   `json:"enabled,omitempty"`
	Weekdays     []int  `json:"weekdays,omitempty"`
	Hour         int    `json:"hour,omitempty"`
	Minute       int    `json:"minute,omitempty"`
	Timezone     string `json:"timezone,omitempty"`
	Bot          string `json:"bot,omitempty"`
	LastReportID uint64 `json:"last_report_id,omitempty"`
	LastInboxID  uint64 `json:"last_inbox_id,omitempty"`
	LastDigestAt int64  `json:"last_digest_at,omitempty"`
}

// ReadSailryChat returns the owner's current Sailry discussion pointer.
func (s *Store) ReadSailryChat() (SailryChat, error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return SailryChat{}, err
	}
	if data.SailryChat == nil {
		return SailryChat{}, nil
	}
	return data.SailryChat.SailryChat, nil
}

// BindSailryChat moves the pointer to next while it still names previous.
func (s *Store) BindSailryChat(previous, next protocol.SessionID) (SailryChat, error) {
	if next == (protocol.SessionID{}) {
		return SailryChat{}, errors.New("sailry session ID is required")
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return SailryChat{}, err
	}
	var cur SailryChat
	if data.SailryChat != nil {
		cur = data.SailryChat.SailryChat
	}
	if cur.Session == next {
		return cur, nil
	}
	if cur.Session != previous {
		return SailryChat{}, fmt.Errorf("%w: Sailry is bound to a different session", ErrRevisionConflict)
	}
	cur.Session = next
	cur.UpdatedAt = max(cur.UpdatedAt, time.Now().UnixMilli())
	data.SailryChat = &storedSailryChat{SailryChat: cur}
	if err := s.save(data); err != nil {
		return SailryChat{}, err
	}
	return cur, nil
}
