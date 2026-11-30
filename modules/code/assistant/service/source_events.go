package assistant

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

var appID = regexp.MustCompile(`^cli_[a-z0-9]{1,96}$`)
var openID = regexp.MustCompile(`^ou_[a-zA-Z0-9_-]{1,100}$`)
var chatID = regexp.MustCompile(`^oc_[a-zA-Z0-9_-]{1,100}$`)

func validSourceValue(v string, n int) bool {
	return v != "" && len(v) <= n && strings.TrimSpace(v) == v && !strings.ContainsFunc(v, unicode.IsControl)
}

func validatePushBinding(s ProjectSource) error {
	switch s.Kind {
	case SourceKindPlugin:
		if !validSourceValue(s.PackageID, 128) || !validSourceValue(s.Target, 128) {
			return errors.New("select a plugin and an external source target")
		}
	case SourceKindFeishu:
		if !appID.MatchString(s.FeishuAppID) || !openID.MatchString(s.FeishuOwner) || !chatID.MatchString(s.Target) {
			return errors.New("Feishu requires an application ID, group chat ID and owner open ID")
		}
	}
	return nil
}

func sourceHash(parts ...string) string {
	b, _ := json.Marshal(parts)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

type SourceReport struct {
	SourceID   string `json:"source_id"`
	EventID    string `json:"event_id"`
	ExternalID string `json:"external_id"`
	Title      string `json:"title"`
	Body       string `json:"body,omitempty"`
	URL        string `json:"url,omitempty"`
	Revision   string `json:"revision,omitempty"`
}

type SourceReceipt struct {
	FirstSeenAt  int64           `json:"first_seen_at"`
	Fingerprint  string          `json:"fingerprint"`
	Binding      string          `json:"binding,omitempty"`
	ExternalID   string          `json:"external_id,omitempty"`
	Triage       uint64          `json:"triage_id,omitempty"`
	Inbox        uint64          `json:"inbox_id,omitempty"`
	Turn         protocol.TurnID `json:"turn,omitzero"`
	OwnerMessage bool            `json:"owner_message,omitempty"`
}

type SourceEffect struct {
	ID         string `json:"id"`
	Sequence   int    `json:"sequence,omitempty"`
	Binding    string `json:"binding,omitempty"`
	ExternalID string `json:"external_id,omitempty"`
	Event      string `json:"event,omitempty"`
	Title      string `json:"title,omitempty"`
	Summary    string `json:"summary,omitempty"`
	Detail     string `json:"detail,omitempty"`
	Claim      string `json:"claim,omitempty"`
	State      string `json:"state"`
	Receipt    string `json:"receipt,omitempty"`
}

func (data *storeData) checkPushBinding(expected ProjectSource) error {
	idx := data.sourceIndex(expected.Project, expected.ID)
	if idx < 0 {
		return ErrSourceNotFound
	}
	cur := data.Sources[idx]
	if !cur.Enabled || cur.Binding == "" || cur.Binding != expected.Binding || cur.Revision != expected.Revision || cur.Kind != expected.Kind || cur.PackageID != expected.PackageID {
		return ErrRevisionConflict
	}
	return nil
}

// IngestSourceReport commits the original event receipt and resulting inbox and
// triage rows together. Only an authenticated native channel may set ownerMessage.
func (s *Store) IngestSourceReport(node protocol.NodeID, source ProjectSource, report SourceReport, ownerMessage bool, now int64) (SourceReceipt, error) {
	ownerAllowed := source.Kind == SourceKindFeishu || (source.Kind == SourceKindPlugin && source.AllowOwnerCommands)
	if !validSourceValue(report.EventID, 128) || !validSourceValue(report.ExternalID, 128) || strings.TrimSpace(report.Title) == "" || len(report.Title) > maxTriageTitleBytes || (!ownerMessage && len(report.Body) > maxTriageSummaryBytes || len(report.Body) > 65536) || ownerMessage && !ownerAllowed {
		return SourceReceipt{}, errors.New("invalid source event")
	}
	if !ownerMessage && source.Project == (protocol.ProjectID{}) {
		return SourceReceipt{}, errors.New("project is required for triage reports")
	}
	var in TriageItem
	if !ownerMessage {
		ref := protocol.ExternalRef{Provider: string(source.Kind), Kind: "request", ID: source.Binding + ":" + report.ExternalID, Key: report.ExternalID, URL: report.URL, Revision: report.Revision}
		var err error
		in, err = normalizeTriageDraft(source.Project, source.ID, TriageItem{Ref: ref, Title: report.Title, Summary: report.Body}, now)
		if err != nil {
			return SourceReceipt{}, err
		}
	}
	key := sourceHash(source.Binding, report.EventID)
	raw, _ := json.Marshal(report)
	fingerprint := sourceHash(string(raw))
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return SourceReceipt{}, err
	}
	if err := data.checkPushBinding(source); err != nil {
		return SourceReceipt{}, err
	}
	if prev, ok := data.SourceEvents[key]; ok {
		if prev.Fingerprint != fingerprint {
			return SourceReceipt{}, ErrRevisionConflict
		}
		return prev, nil
	}
	receipt := SourceReceipt{FirstSeenAt: now, Fingerprint: fingerprint, Binding: source.Binding, ExternalID: report.ExternalID, OwnerMessage: ownerMessage}
	if !ownerMessage {
		if _, _, err = data.upsertTriage(node, source.Project, []TriageItem{in}, now); err != nil {
			return SourceReceipt{}, err
		}
		for _, item := range data.TriageItems {
			if item.Project == source.Project && item.Key == in.Key {
				receipt.Triage = item.ID
				break
			}
		}
		if receipt.Triage != 0 {
			draft, err := normalizeInboxDraft(InboxItem{Project: source.Project, Kind: InboxDecision, Key: "source:" + sourceHash(source.Binding, report.ExternalID), Title: truncateUTF8Bytes(in.Title, maxInboxTitleBytes), Body: in.Summary, CreatedAt: now})
			if err != nil {
				return SourceReceipt{}, err
			}
			inbox, _, _, err := data.upsertInboxItem(draft, now, false)
			if err != nil {
				return SourceReceipt{}, err
			}
			receipt.Inbox = inbox.ID
		}
	}
	if data.SourceEvents == nil {
		data.SourceEvents = make(map[string]SourceReceipt)
	}
	data.SourceEvents[key] = receipt
	return receipt, s.save(data)
}

func (s *Store) RecordSourceTurn(source ProjectSource, event string, turn protocol.TurnID) error {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	key := sourceHash(source.Binding, event)
	r, ok := data.SourceEvents[key]
	if !ok || !r.OwnerMessage || turn == (protocol.TurnID{}) || r.Turn != (protocol.TurnID{}) && r.Turn != turn {
		return ErrRevisionConflict
	}
	if r.Turn == turn {
		return nil
	}
	r.Turn = turn
	data.SourceEvents[key] = r
	return s.save(data)
}

// FindSourceReceiptByTurn locates the enabled plugin source and receipt that
// originated turn (so a completed Bot/Group reply can be written back to the channel).
func (s *Store) FindSourceReceiptByTurn(turn protocol.TurnID) (ProjectSource, SourceReceipt, bool, error) {
	if turn == (protocol.TurnID{}) {
		return ProjectSource{}, SourceReceipt{}, false, nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return ProjectSource{}, SourceReceipt{}, false, err
	}
	var matchedReceipt SourceReceipt
	foundReceipt := false
	for _, r := range data.SourceEvents {
		if r.OwnerMessage && r.Turn == turn && r.Binding != "" {
			matchedReceipt = r
			foundReceipt = true
			break
		}
	}
	if !foundReceipt {
		return ProjectSource{}, SourceReceipt{}, false, nil
	}
	for _, src := range data.Sources {
		if src.Enabled && src.Kind == SourceKindPlugin && src.Binding == matchedReceipt.Binding {
			return cloneProjectSource(src), matchedReceipt, true, nil
		}
	}
	return ProjectSource{}, SourceReceipt{}, false, nil
}

// QueueTurnReplyEffect records an idempotent outbound "turn_reply" SourceEffect
// for a completed turn that was originated by an external channel owner message.
func (s *Store) QueueTurnReplyEffect(source ProjectSource, externalID string, turn protocol.TurnID, replyText string) (SourceEffect, bool, error) {
	replyText = strings.TrimSpace(replyText)
	if source.Kind != SourceKindPlugin || source.Binding == "" || turn == (protocol.TurnID{}) || replyText == "" {
		return SourceEffect{}, false, nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return SourceEffect{}, false, err
	}
	if err := data.checkPushBinding(source); err != nil {
		return SourceEffect{}, false, err
	}
	key := sourceHash(source.Binding, "turn_reply", turn.String())
	if existing, ok := data.SourceEffects[key]; ok {
		return existing, false, nil
	}
	if data.SourceEffects == nil {
		data.SourceEffects = make(map[string]SourceEffect)
	}
	eff := SourceEffect{
		ID:         key,
		Sequence:   len(data.Records) + len(data.SourceEffects) + 1,
		Binding:    source.Binding,
		ExternalID: externalID,
		Event:      "turn_reply",
		Title:      "Reply",
		Summary:    truncateUTF8Bytes(replyText, 4096),
		State:      "pending",
	}
	data.SourceEffects[key] = eff
	return eff, true, s.save(data)
}

// SourceWake is the original task result and the source configuration that
// authorized its delivery. It is committed and removed independently of wakes.
type SourceWake struct {
	ID       string                     `json:"id"`
	SourceID string                     `json:"source_id"`
	Revision uint64                     `json:"revision"`
	Provider string                     `json:"provider"`
	Event    protocol.TaskFeedbackEvent `json:"event"`
}

func (s *Store) PendingSourceWakes() ([]SourceWake, error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, err
	}
	values := make([]SourceWake, 0, len(data.SourceWakes))
	for _, w := range data.SourceWakes {
		values = append(values, w)
	}
	return values, nil
}
func (s *Store) FinishSourceWake(id string) error {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	if _, ok := data.SourceWakes[id]; !ok {
		return nil
	}
	delete(data.SourceWakes, id)
	return s.save(data)
}

// The external intent shares the board transition's durable write. Rebuilding
// the wake after a restart uses the originally captured issue reference.
func (data *storeData) recordSourceFeedback(item Item, kind protocol.TaskFeedbackKind, detail string) {
	if item.ExternalRefs.Len() == 0 {
		return
	}
	event := string(kind)
	for _, source := range data.Sources {
		if source.Enabled && source.Project == item.Project && source.Kind.Polled() {
			provider := "github"
			if source.Kind == SourceKindSentryProject {
				provider = "sentry"
			}
			if slices.ContainsFunc(item.ExternalRefs.Slice(), func(r protocol.ExternalRef) bool { return r.Provider == provider }) {
				captured := BuildFeedbackEvent(item, kind, item.Title, detail, item.UpdatedAt)
				id := sourceHash(source.ID, fmt.Sprint(source.Revision), captured.Key)
				if data.SourceWakes == nil {
					data.SourceWakes = map[string]SourceWake{}
				}
				data.SourceWakes[id] = SourceWake{ID: id, SourceID: source.ID, Revision: source.Revision, Provider: provider, Event: captured}
			}
			continue
		}
		if !source.Enabled || source.Kind != SourceKindPlugin || source.Project != item.Project ||
			event == "accepted" && !source.TwoWay.CommentOnDone || event == "delivered" && !source.TwoWay.CommentOnDelivered {
			continue
		}
		for i := 0; i < item.ExternalRefs.Len(); i++ {
			ref := item.ExternalRefs.At(i)
			ext, ok := strings.CutPrefix(ref.ID, source.Binding+":")
			if !ok || ref.Provider != "plugin" || ref.Kind != "request" {
				continue
			}
			key := sourceHash(source.Binding, ext, fmt.Sprint(item.ID), fmt.Sprint(item.Revision), event)
			if data.SourceEffects == nil {
				data.SourceEffects = make(map[string]SourceEffect)
			}
			data.SourceEffects[key] = SourceEffect{ID: key, Sequence: len(data.Records), Binding: source.Binding, ExternalID: ext, Event: event, Title: item.Title, Summary: truncateUTF8Bytes(detail, 512), Detail: truncateUTF8Bytes(item.Delivery, 2048), State: "pending"}
		}
	}
}

func (s *Store) ClaimSourceEffect(src ProjectSource, claim string) (*SourceEffect, bool, error) {
	if !validSourceValue(claim, 128) {
		return nil, false, errors.New("invalid claim ID")
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, false, err
	}
	if err := data.checkPushBinding(src); err != nil {
		return nil, false, err
	}
	var oldest *SourceEffect
	for id, e := range data.SourceEffects {
		if e.Binding != src.Binding {
			continue
		}
		if e.Claim == claim {
			return &e, false, nil
		}
		if e.State == "pending" && (oldest == nil || e.Sequence < oldest.Sequence || e.Sequence == oldest.Sequence && id < oldest.ID) {
			oldest = &e
		}
	}
	if oldest == nil {
		return nil, false, nil
	}
	e := *oldest
	e.State, e.Claim = "claimed", claim
	data.SourceEffects[e.ID] = e
	return &e, true, s.save(data)
}

func (s *Store) AckSourceEffect(src ProjectSource, claim, id, state, receipt string) (SourceEffect, error) {
	if !validSourceValue(claim, 128) || !(state == "succeeded" || state == "unknown" || state == "failed") || len(receipt) > 512 || strings.ContainsFunc(receipt, unicode.IsControl) {
		return SourceEffect{}, errors.New("invalid source receipt")
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return SourceEffect{}, err
	}
	if err := data.checkPushBinding(src); err != nil {
		return SourceEffect{}, err
	}
	e, ok := data.SourceEffects[id]
	if !ok || e.Claim != claim || e.Binding != src.Binding {
		return SourceEffect{}, ErrSourceNotFound
	}
	if e.State == state && e.Receipt == receipt {
		return e, nil
	}
	if e.State != "claimed" && e.State != "unknown" {
		return SourceEffect{}, ErrRevisionConflict
	}
	e.State, e.Receipt = state, receipt
	data.SourceEffects[id] = e
	return e, s.save(data)
}

// ReserveSync persists an intent before any remote mutation. A crash or
// ambiguous response leaves it reserved for inspection, even across restarts.
func (s *Store) ReserveSync(key string) (string, error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return "", err
	}
	key = "native:" + key
	if e, ok := data.SourceEffects[key]; ok {
		return e.State, nil
	}
	if data.SourceEffects == nil {
		data.SourceEffects = map[string]SourceEffect{}
	}
	data.SourceEffects[key] = SourceEffect{ID: key, State: "reserved"}
	return "new", s.save(data)
}
func (s *Store) FinishSync(src ProjectSource, key, state, target string) error {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	key = "native:" + key
	e, ok := data.SourceEffects[key]
	if !ok {
		return ErrRevisionConflict
	}
	if e.State == "succeeded" {
		return nil
	}
	if i := data.sourceIndex(src.Project, src.ID); i >= 0 {
		source := &data.Sources[i]
		if state == "unknown" {
			if source.UnconfirmedWrites == nil {
				source.UnconfirmedWrites = map[string]string{}
			}
			source.UnconfirmedWrites[key] = truncateUTF8Bytes(sanitizeSingleLine(target), maxSourceErrorBytes)
		} else {
			delete(source.UnconfirmedWrites, key)
		}
	}
	if state == "retry" {
		delete(data.SourceEffects, key)
	} else {
		e.State = state
		data.SourceEffects[key] = e
	}
	return s.save(data)
}
