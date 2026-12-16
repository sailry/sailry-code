package tasks

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	maxTerminalSourceEffects     = 256
	maxTerminalSourceEffectAgeMs = int64(7 * 24 * time.Hour / time.Millisecond)
	maxSourceEventReceipts       = 2000
)

var appID = regexp.MustCompile(`^cli_[a-z0-9]{1,96}$`)
var openID = regexp.MustCompile(`^ou_[a-zA-Z0-9_-]{1,100}$`)
var chatID = regexp.MustCompile(`^oc_[a-zA-Z0-9_-]{1,100}$`)

func validSourceValue(v string, n int) bool {
	return v != "" && len(v) <= n && strings.TrimSpace(v) == v && !strings.ContainsFunc(v, unicode.IsControl)
}

func validatePushBinding(s ProjectSource) error {
	switch s.Kind {
	case SourceKindWebhook:
		if !validSourceValue(s.Target, 128) || s.SubscriptionContact == "" || s.TargetRecipient != "" || s.AllowOwnerCommands || s.TwoWay != (SourceTwoWay{}) {
			return errors.New("invalid webhook source")
		}
	case SourceKindChannel:
		return validateBuiltinChannel(s)
	case SourceKindPlugin:
		if !validSourceValue(s.PackageID, 128) || strings.HasPrefix(s.PackageID, "builtin:") || (s.Target != "" && !validSourceValue(s.Target, 128)) || (s.Target == "" && !strings.HasPrefix(s.TargetRecipient, "team:")) {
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
	Target   string `json:"target,omitempty"`
	ThreadID string `json:"thread_id,omitempty"`
	ReplyTo  string `json:"reply_to,omitempty"`
	// Channel identity comes from the authenticated message path.
	Sender     *protocol.ConversationExternalSender `json:"-"`
	Role       ExternalMemberRole                   `json:"-"`
	SourceID   string                               `json:"source_id"`
	EventID    string                               `json:"event_id"`
	ExternalID string                               `json:"external_id"`
	Title      string                               `json:"title"`
	Body       string                               `json:"body,omitempty"`
	URL        string                               `json:"url,omitempty"`
	Revision   string                               `json:"revision,omitempty"`
}

type SourceReceipt struct {
	Order        int                `json:"order,omitempty"`
	Posted       bool               `json:"posted,omitempty"`
	Target       string             `json:"target,omitempty"`
	ThreadID     string             `json:"thread_id,omitempty"`
	ReplyTo      string             `json:"reply_to,omitempty"`
	Session      protocol.SessionID `json:"session,omitzero"`
	FirstSeenAt  int64              `json:"first_seen_at"`
	Fingerprint  string             `json:"fingerprint"`
	Binding      string             `json:"binding,omitempty"`
	ExternalID   string             `json:"external_id,omitempty"`
	Triage       uint64             `json:"triage_id,omitempty"`
	Inbox        uint64             `json:"inbox_id,omitempty"`
	Turn         protocol.TurnID    `json:"turn,omitzero"`
	OwnerMessage bool               `json:"owner_message,omitempty"`
}

type SourceEffect struct {
	Target     string `json:"target,omitempty"`
	ThreadID   string `json:"thread_id,omitempty"`
	ReplyTo    string `json:"reply_to,omitempty"`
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
	UpdatedAt  int64  `json:"updated_at,omitempty"`
}

func nextSourceReceiptOrder(events map[string]SourceReceipt) int {
	next := len(events) + 1
	for _, r := range events {
		if r.Order >= next {
			next = r.Order + 1
		}
	}
	return next
}

func nextSourceEffectSequence(records []TaskRecord, effects map[string]SourceEffect) int {
	next := len(records) + len(effects) + 1
	for _, e := range effects {
		if e.Sequence >= next {
			next = e.Sequence + 1
		}
	}
	return next
}

func (data *storeData) pruneSourceState(nowMs int64) {
	if len(data.SourceEffects) > 0 {
		type effectEntry struct {
			key string
			eff SourceEffect
		}
		var terminal []effectEntry
		for key, eff := range data.SourceEffects {
			if eff.State != "succeeded" && eff.State != "failed" {
				continue
			}
			if eff.UpdatedAt > 0 && nowMs > eff.UpdatedAt && nowMs-eff.UpdatedAt > maxTerminalSourceEffectAgeMs {
				delete(data.SourceEffects, key)
				continue
			}
			terminal = append(terminal, effectEntry{key: key, eff: eff})
		}
		if len(terminal) > maxTerminalSourceEffects {
			slices.SortFunc(terminal, func(a, b effectEntry) int {
				return cmp.Or(
					cmp.Compare(b.eff.UpdatedAt, a.eff.UpdatedAt),
					cmp.Compare(b.eff.Sequence, a.eff.Sequence),
					strings.Compare(a.key, b.key),
				)
			})
			for _, ent := range terminal[maxTerminalSourceEffects:] {
				delete(data.SourceEffects, ent.key)
			}
		}
		if len(data.SourceEffects) == 0 {
			data.SourceEffects = nil
		}
	}
	if len(data.SourceEvents) <= maxSourceEventReceipts {
		return
	}
	openInbox := make(map[uint64]bool)
	for _, in := range data.Inbox {
		if in.State == InboxOpen && in.ID != 0 {
			openInbox[in.ID] = true
		}
	}
	activeTasks := make(map[uint64]bool)
	activeRefIDs := make(map[string]bool)
	activeTurns := make(map[protocol.TurnID]bool)
	activeSessions := make(map[protocol.SessionID]bool)
	for _, it := range data.Items {
		if it.Finished() {
			continue
		}
		activeTasks[it.ID] = true
		if it.Session != (protocol.SessionID{}) {
			activeSessions[it.Session] = true
		}
		for i := 0; i < it.ExternalRefs.Len(); i++ {
			if refID := it.ExternalRefs.At(i).ID; refID != "" {
				activeRefIDs[refID] = true
			}
		}
		if it.SourceTurn != (protocol.TurnID{}) {
			activeTurns[it.SourceTurn] = true
		}
		if it.WorkTurn != (protocol.TurnID{}) {
			activeTurns[it.WorkTurn] = true
		}
	}
	activeTriage := make(map[uint64]bool)
	for _, tr := range data.TriageItems {
		if tr.Status == TriageOpen || (tr.CardID != 0 && activeTasks[tr.CardID]) {
			if tr.ID != 0 {
				activeTriage[tr.ID] = true
			}
			if tr.Ref.ID != "" {
				activeRefIDs[tr.Ref.ID] = true
			}
		}
	}
	isPinned := func(r SourceReceipt) bool {
		if r.Inbox != 0 && openInbox[r.Inbox] {
			return true
		}
		if r.Triage != 0 && activeTriage[r.Triage] {
			return true
		}
		if r.Binding != "" && r.ExternalID != "" && activeRefIDs[r.Binding+":"+r.ExternalID] {
			return true
		}
		if r.Turn != (protocol.TurnID{}) && activeTurns[r.Turn] {
			return true
		}
		return false
	}
	type receiptEntry struct {
		key string
		r   SourceReceipt
	}
	all := make([]receiptEntry, 0, len(data.SourceEvents))
	for key, r := range data.SourceEvents {
		all = append(all, receiptEntry{key: key, r: r})
	}
	slices.SortFunc(all, func(a, b receiptEntry) int {
		return cmp.Or(
			cmp.Compare(b.r.FirstSeenAt, a.r.FirstSeenAt),
			cmp.Compare(b.r.Order, a.r.Order),
			strings.Compare(a.key, b.key),
		)
	})
	pinnedOwnerKeys := make(map[string]bool)
	seenOwnerBinding := make(map[string]bool)
	seenOwnerBindingSession := make(map[string]bool)
	for _, ent := range all {
		if !ent.r.OwnerMessage || ent.r.Binding == "" {
			continue
		}
		if !seenOwnerBinding[ent.r.Binding] {
			seenOwnerBinding[ent.r.Binding] = true
			pinnedOwnerKeys[ent.key] = true
		}
		if ent.r.Session != (protocol.SessionID{}) && activeSessions[ent.r.Session] {
			bsKey := ent.r.Binding + "\x00" + ent.r.Session.String()
			if !seenOwnerBindingSession[bsKey] {
				seenOwnerBindingSession[bsKey] = true
				pinnedOwnerKeys[ent.key] = true
			}
		}
	}
	for _, ent := range all[maxSourceEventReceipts:] {
		if !isPinned(ent.r) && !pinnedOwnerKeys[ent.key] {
			delete(data.SourceEvents, ent.key)
		}
	}
}

// Older push reports linked inbox and triage only in the event receipt.
// Restore those links in memory so a subsequent write can persist them.
func (data *storeData) restoreSourceInboxLinks() {
	var missing map[uint64]*InboxItem
	for i := range data.Inbox {
		row := &data.Inbox[i]
		if row.TriageID == 0 && row.SourceID == "" && strings.HasPrefix(row.Key, "source:") {
			if missing == nil {
				missing = make(map[uint64]*InboxItem)
			}
			missing[row.ID] = row
		}
	}
	if len(missing) == 0 {
		return
	}
	sources := make(map[string]ProjectSource, len(data.Sources))
	for _, source := range data.Sources {
		sources[source.Binding] = source
	}
	for _, receipt := range data.SourceEvents {
		row := missing[receipt.Inbox]
		if row == nil || receipt.Triage == 0 {
			continue
		}
		row.TriageID = receipt.Triage
		if source, ok := sources[receipt.Binding]; ok && source.Project == row.Project {
			row.SourceID, row.Recipient = source.ID, source.TargetRecipient
		}
	}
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
// triage rows together. The channel adapter checks the sender before admitting a message.
func (s *Store) IngestSourceReport(node protocol.NodeID, source ProjectSource, report SourceReport, ownerMessage bool, now int64) (SourceReceipt, error) {
	receipt, _, err := s.ReceiveSourceReport(node, source, report, ownerMessage, now)
	return receipt, err
}

// ReceiveSourceReport distinguishes new deliveries from retries without changing the receipt.
func (s *Store) ReceiveSourceReport(node protocol.NodeID, source ProjectSource, report SourceReport, ownerMessage bool, now int64) (SourceReceipt, bool, error) {
	hasConfiguredOwner := source.OwnerExternalID != "" || slices.ContainsFunc(source.ExternalMembers, func(m ExternalMember) bool { return m.Role == ExternalMemberOwner })
	senderIsOwner := report.Sender == nil || func() bool {
		m, ok := source.ExternalMemberByID(report.Sender.ExternalID)
		return ok && m.Role == ExternalMemberOwner
	}()
	ownerAllowed := source.Kind == SourceKindFeishu || (source.Kind.Channel() && source.AllowOwnerCommands && hasConfiguredOwner && senderIsOwner)
	if !validSourceValue(report.EventID, 128) || !validSourceValue(report.ExternalID, 128) || strings.TrimSpace(report.Title) == "" || len(report.Title) > maxTriageTitleBytes || (!ownerMessage && report.Sender == nil && len(report.Body) > maxTriageSummaryBytes || len(report.Body) > 65536) || ownerMessage && !ownerAllowed {
		return SourceReceipt{}, false, errors.New("invalid source event")
	}
	if report.Target != "" && !validSourceValue(report.Target, 128) || report.ThreadID != "" && !validSourceValue(report.ThreadID, 128) || report.ReplyTo != "" && !validSourceValue(report.ReplyTo, 128) {
		return SourceReceipt{}, false, errors.New("invalid external message routing")
	}
	if !ownerMessage && source.Project == (protocol.ProjectID{}) && !source.WorkspaceSource() && !strings.HasPrefix(source.TargetRecipient, "team:") {
		return SourceReceipt{}, false, errors.New("project is required for triage reports")
	}
	pending := !ownerMessage && report.Role != ExternalMemberObserver
	var in TriageItem
	if pending && (source.Project != (protocol.ProjectID{}) || source.WorkspaceSource()) {
		ref := protocol.ExternalRef{Provider: string(source.Kind), Kind: "request", ID: source.Binding + ":" + report.ExternalID, Key: report.ExternalID, URL: report.URL, Revision: report.Revision}
		var err error
		in, err = normalizeTriageDraft(source.Project, source.ID, TriageItem{Ref: ref, Title: report.Title, Summary: report.Body}, now)
		if err != nil {
			return SourceReceipt{}, false, err
		}
	}
	key := sourceHash(source.Binding, report.EventID)
	raw, _ := json.Marshal(report)
	fingerprint := sourceHash(string(raw))
	if report.Sender != nil {
		fingerprint = sourceHash(fingerprint, report.Sender.ExternalID, string(report.Role))
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return SourceReceipt{}, false, err
	}
	if err := data.checkPushBinding(source); err != nil {
		return SourceReceipt{}, false, err
	}
	if prev, ok := data.SourceEvents[key]; ok {
		legacyOwnerReplay := prev.OwnerMessage && ownerMessage && prev.Fingerprint == sourceHash(string(raw)) && report.Sender != nil && report.Sender.ExternalID == source.OwnerExternalID
		if prev.OwnerMessage != ownerMessage || prev.Fingerprint != fingerprint && !legacyOwnerReplay {
			return SourceReceipt{}, false, ErrRevisionConflict
		}
		return prev, false, nil
	}
	receipt := SourceReceipt{Order: nextSourceReceiptOrder(data.SourceEvents), FirstSeenAt: now, Fingerprint: fingerprint, Binding: source.Binding, ExternalID: report.ExternalID, OwnerMessage: ownerMessage, Target: report.Target, ThreadID: report.ThreadID, ReplyTo: report.ReplyTo}
	if pending && (source.Project != (protocol.ProjectID{}) || source.WorkspaceSource()) {
		if _, _, err = data.upsertTriage(node, source.Project, []TriageItem{in}, now); err != nil {
			return SourceReceipt{}, false, err
		}
		for _, item := range data.TriageItems {
			if item.Project == source.Project && item.Key == in.Key {
				receipt.Triage = item.ID
				break
			}
		}
	}
	if pending && (receipt.Triage != 0 || source.Project == (protocol.ProjectID{})) {
		draft, err := normalizeInboxDraft(InboxItem{SourceID: source.ID, TriageID: receipt.Triage, Recipient: cmp.Or(source.SubscriptionContact, source.TargetRecipient), Project: source.Project, Kind: InboxDecision, Key: "source:" + sourceHash(source.Binding, report.ExternalID), Title: TruncateUTF8Bytes(report.Title, maxInboxTitleBytes), Body: TruncateUTF8Bytes(report.Body, maxTriageSummaryBytes), CreatedAt: now})
		if err != nil {
			return SourceReceipt{}, false, err
		}
		inbox, _, _, err := data.upsertInboxItem(draft, now, false)
		if err != nil {
			return SourceReceipt{}, false, err
		}
		receipt.Inbox = inbox.ID
	}
	if data.SourceEvents == nil {
		data.SourceEvents = make(map[string]SourceReceipt)
	}
	data.SourceEvents[key] = receipt
	return receipt, true, s.save(data)
}

// RecordChannelSession pins retries to the original conversation even after the group is reopened.
func (s *Store) RecordChannelSession(source ProjectSource, event string, session protocol.SessionID, posted bool) error {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	if err := data.checkPushBinding(source); err != nil {
		return err
	}
	key := sourceHash(source.Binding, event)
	r, ok := data.SourceEvents[key]
	if !ok || session == (protocol.SessionID{}) || r.Session != (protocol.SessionID{}) && r.Session != session {
		return ErrRevisionConflict
	}
	if r.Session == session && (!posted || r.Posted) {
		return nil
	}
	r.Session = session
	r.Posted = posted
	data.SourceEvents[key] = r
	return s.save(data)
}

func (s *Store) RecordSourceTurn(source ProjectSource, event string, turn protocol.TurnID, sessions ...protocol.SessionID) error {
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
	if len(sessions) > 0 {
		r.Session = sessions[0]
	}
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
	data, err := s.loadReadOnly()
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
		if src.Enabled && src.Kind.Channel() && src.Binding == matchedReceipt.Binding {
			return cloneProjectSource(src), matchedReceipt, true, nil
		}
	}
	return ProjectSource{}, SourceReceipt{}, false, nil
}

// QueueTurnReplyEffect records an idempotent outbound "turn_reply" SourceEffect
// for a completed turn that was originated by an external channel owner message.
func (s *Store) QueueTurnReplyEffect(source ProjectSource, receipt SourceReceipt, turn protocol.TurnID, replyText string) (SourceEffect, bool, error) {
	replyText = strings.TrimSpace(replyText)
	if !source.Kind.Channel() || source.Binding == "" || turn == (protocol.TurnID{}) || replyText == "" {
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
		Sequence:   nextSourceEffectSequence(data.Records, data.SourceEffects),
		Binding:    source.Binding,
		ExternalID: receipt.ExternalID,
		Target:     receipt.Target,
		ThreadID:   receipt.ThreadID,
		ReplyTo:    receipt.ReplyTo,
		Event:      "turn_reply",
		Title:      "Reply",
		Summary:    TruncateUTF8Bytes(replyText, 4096),
		State:      "pending",
		UpdatedAt:  time.Now().UnixMilli(),
	}
	if eff.ReplyTo == "" {
		eff.ReplyTo = receipt.ExternalID
	}
	data.SourceEffects[key] = eff
	return eff, true, s.save(data)
}

// OwnerChannelRoute identifies an enabled owner-command channel binding and its
// most recent reply coordinates (target/thread/replyTo).
type OwnerChannelRoute struct {
	Source   ProjectSource
	Target   string
	ThreadID string
	ReplyTo  string
}

// OwnerChannelRoutes returns deduplicated enabled AllowOwnerCommands channel
// routes associated with session, targetRecipient, or project.
func (s *Store) OwnerChannelRoutes(session protocol.SessionID, project protocol.ProjectID, targetRecipient string) ([]OwnerChannelRoute, error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, err
	}
	targetRecipient = strings.TrimSpace(targetRecipient)
	latestByBinding := make(map[string]SourceReceipt)
	latestSessionByBinding := make(map[string]SourceReceipt)
	newer := func(a, b SourceReceipt, hasB bool) bool {
		if !hasB {
			return true
		}
		if a.FirstSeenAt != b.FirstSeenAt {
			return a.FirstSeenAt > b.FirstSeenAt
		}
		return a.Order > b.Order
	}
	for _, r := range data.SourceEvents {
		if !r.OwnerMessage || r.Binding == "" {
			continue
		}
		if newer(r, latestByBinding[r.Binding], latestByBinding[r.Binding].Binding != "") {
			latestByBinding[r.Binding] = r
		}
		if session != (protocol.SessionID{}) && r.Session == session {
			if newer(r, latestSessionByBinding[r.Binding], latestSessionByBinding[r.Binding].Binding != "") {
				latestSessionByBinding[r.Binding] = r
			}
		}
	}
	var routes []OwnerChannelRoute
	seen := make(map[string]bool)
	addRoute := func(src ProjectSource, r SourceReceipt) {
		key := src.Binding + "\x00" + r.Target + "\x00" + r.ThreadID
		if seen[key] {
			return
		}
		seen[key] = true
		replyTo := r.ReplyTo
		if replyTo == "" {
			replyTo = r.ExternalID
		}
		routes = append(routes, OwnerChannelRoute{
			Source:   cloneProjectSource(src),
			Target:   r.Target,
			ThreadID: r.ThreadID,
			ReplyTo:  replyTo,
		})
	}
	// First prefer exact session matches so replies return to the exact chat
	// that initiated the task.
	for _, src := range data.Sources {
		if !src.Enabled || !src.Kind.Channel() || !src.AllowOwnerCommands || src.Binding == "" {
			continue
		}
		if r, ok := latestSessionByBinding[src.Binding]; ok {
			addRoute(src, r)
		}
	}
	if len(routes) > 0 {
		return routes, nil
	}
	// Fallback to bound owner channels matching targetRecipient or project that
	// have an established owner conversation route.
	for _, src := range data.Sources {
		if !src.Enabled || !src.Kind.Channel() || !src.AllowOwnerCommands || src.Binding == "" {
			continue
		}
		matched := false
		if targetRecipient != "" && strings.TrimSpace(src.TargetRecipient) == targetRecipient {
			matched = true
		}
		if project != (protocol.ProjectID{}) && src.Project == project {
			matched = true
		}
		if !matched {
			continue
		}
		if r, ok := latestByBinding[src.Binding]; ok {
			addRoute(src, r)
		}
	}
	return routes, nil
}

// QueueChannelEffect records an idempotent outbound plain-text message for an
// external IM channel source.
func (s *Store) QueueChannelEffect(source ProjectSource, target, threadID, replyTo, dedupeKey, event, title, body string) (SourceEffect, bool, error) {
	body = strings.TrimSpace(body)
	if !source.Kind.Channel() || source.Binding == "" || dedupeKey == "" || body == "" {
		return SourceEffect{}, false, nil
	}
	if event == "" {
		event = "turn_reply"
	}
	if title == "" {
		title = "Notification"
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
	key := sourceHash(source.Binding, event, dedupeKey)
	if existing, ok := data.SourceEffects[key]; ok {
		return existing, false, nil
	}
	if data.SourceEffects == nil {
		data.SourceEffects = make(map[string]SourceEffect)
	}
	eff := SourceEffect{
		ID:         key,
		Sequence:   nextSourceEffectSequence(data.Records, data.SourceEffects),
		Binding:    source.Binding,
		ExternalID: dedupeKey,
		Target:     target,
		ThreadID:   threadID,
		ReplyTo:    replyTo,
		Event:      event,
		Title:      TruncateUTF8Bytes(title, 256),
		Summary:    TruncateUTF8Bytes(body, 4096),
		State:      "pending",
		UpdatedAt:  time.Now().UnixMilli(),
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
	data, err := s.loadReadOnly()
	if err != nil {
		return nil, err
	}
	values := make([]SourceWake, 0, len(data.SourceWakes))
	for _, w := range data.SourceWakes {
		w.Event.ExternalRefs = slices.Clone(w.Event.ExternalRefs)
		values = append(values, w)
	}
	return values, nil
}
func (s *Store) FinishSourceWake(id string) error {
	return s.FinishSourceWakes(id)
}

// FinishSourceWakes clears the published batch in one board transaction.
func (s *Store) FinishSourceWakes(ids ...string) error {
	if len(ids) == 0 {
		return nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	before := len(data.SourceWakes)
	for _, id := range ids {
		delete(data.SourceWakes, id)
	}
	if len(data.SourceWakes) == before {
		return nil
	}
	return s.save(data)
}

// A ticket may receive later updates from other threads. Its first reported
// route remains the destination for delivery and acceptance notifications.
func (data *storeData) sourceTaskRoute(binding, externalID string) (string, string, string) {
	var first SourceReceipt
	var firstKey string
	for key, r := range data.SourceEvents {
		if r.Binding != binding || r.ExternalID != externalID || r.OwnerMessage || r.Triage == 0 {
			continue
		}
		if firstKey == "" || r.Order < first.Order || r.Order == first.Order && (r.FirstSeenAt < first.FirstSeenAt || r.FirstSeenAt == first.FirstSeenAt && key < firstKey) {
			first, firstKey = r, key
		}
	}
	return first.Target, first.ThreadID, first.ReplyTo
}

// A promoted reference belongs to the source that supplied it. A manually
// attached reference can only use the task's own project bindings. For a
// split task, wait for every selected project to reach the same milestone.
func (data *storeData) feedbackSources(item Item, ref protocol.ExternalRef, kind protocol.TaskFeedbackKind) []ProjectSource {
	key := externalRefMatchKey(ref)
	for _, t := range data.TriageItems {
		if t.Status != TriagePromoted || t.SourceID == "" || (t.CardID != item.ID && !slices.Contains(t.CardIDs, item.ID)) || externalRefMatchKey(t.Ref) != key {
			continue
		}
		i := data.sourceIndex(t.Project, t.SourceID)
		if i < 0 {
			return nil
		}
		src := data.Sources[i]
		scope := src.ExecutionProjects()
		if len(scope) > 0 && !slices.Contains(scope, item.Project) {
			return nil
		}
		for _, id := range t.CardIDs {
			other, err := data.item(id)
			if err != nil || other.Node != item.Node || (len(scope) > 0 && !slices.Contains(scope, other.Project)) || !itemHasRef(*other, key) {
				return nil
			}
			if other.Status != Done && !(kind == protocol.TaskFeedbackDelivered && other.Status == InReview) {
				return nil
			}
		}
		return []ProjectSource{src}
	}
	var sources []ProjectSource
	for _, src := range data.Sources {
		if src.Project == item.Project && src.Kind.Provider() == ref.Provider {
			sources = append(sources, src)
		}
	}
	return sources
}

func itemHasRef(item Item, key string) bool {
	for i := 0; i < item.ExternalRefs.Len(); i++ {
		if externalRefMatchKey(item.ExternalRefs.At(i)) == key {
			return true
		}
	}
	return false
}

// FeedbackSources rechecks the binding and linked tasks before publishing or
// consuming a wake. Legacy wakes without an item stay in their original project.
func (s *Store) FeedbackSources(project protocol.ProjectID, id uint64, ref protocol.ExternalRef, kind protocol.TaskFeedbackKind) ([]ProjectSource, error) {
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return nil, err
	}
	item := Item{Project: project}
	if id != 0 {
		current, err := data.item(id)
		if err != nil || current.Project != project || !itemHasRef(*current, externalRefMatchKey(ref)) {
			return nil, nil
		}
		if kind == protocol.TaskFeedbackDelivered && current.Status != InReview || kind == protocol.TaskFeedbackAccepted && current.Status != Done {
			return nil, nil
		}
		item = *current
	}
	sources := data.feedbackSources(item, ref, kind)
	for i, src := range sources {
		sources[i] = cloneProjectSource(src)
	}
	return sources, nil
}

// The external intent shares the board transition's durable write. Rebuilding
// the wake after a restart uses the originally captured issue reference.
func (data *storeData) recordSourceFeedback(item Item, kind protocol.TaskFeedbackKind, detail string) {
	if item.ExternalRefs.Len() == 0 {
		return
	}
	event := string(kind)
	for _, ref := range item.ExternalRefs.Slice() {
		for _, source := range data.feedbackSources(item, ref, kind) {
			if !source.Enabled || !source.Kind.Polled() || source.Kind.Provider() != ref.Provider || source.Kind == SourceKindRSSFeed || source.TwoWay == (SourceTwoWay{}) {
				continue
			}
			captured := BuildFeedbackEvent(item, kind, item.Title, detail, item.UpdatedAt)
			id := sourceHash(source.ID, fmt.Sprint(source.Revision), captured.Key)
			if data.SourceWakes == nil {
				data.SourceWakes = map[string]SourceWake{}
			}
			data.SourceWakes[id] = SourceWake{ID: id, SourceID: source.ID, Revision: source.Revision, Provider: ref.Provider, Event: captured}
		}
	}
	for _, source := range data.Sources {
		if !source.Enabled || !source.Kind.Channel() || source.Project != item.Project ||
			!(event == "accepted" && source.TwoWay.CommentOnDone || event == "delivered" && source.TwoWay.CommentOnDelivered) {
			continue
		}
		for i := 0; i < item.ExternalRefs.Len(); i++ {
			ref := item.ExternalRefs.At(i)
			ext, ok := strings.CutPrefix(ref.ID, source.Binding+":")
			if !ok || ref.Provider != string(source.Kind) || ref.Kind != "request" {
				continue
			}
			key := sourceHash(source.Binding, ext, fmt.Sprint(item.ID), fmt.Sprint(item.Revision), event)
			if data.SourceEffects == nil {
				data.SourceEffects = make(map[string]SourceEffect)
			}
			target, thread, replyTo := data.sourceTaskRoute(source.Binding, ext)
			data.SourceEffects[key] = SourceEffect{
				ID: key, Sequence: nextSourceEffectSequence(data.Records, data.SourceEffects), Binding: source.Binding, ExternalID: ext,
				Target: target, ThreadID: thread, ReplyTo: replyTo, Event: event, Title: item.Title,
				Summary: TruncateUTF8Bytes(detail, 512), Detail: TruncateUTF8Bytes(item.Delivery, 2048), State: "pending",
				UpdatedAt: max(item.UpdatedAt, time.Now().UnixMilli()),
			}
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
	e.State, e.Claim, e.UpdatedAt = "claimed", claim, time.Now().UnixMilli()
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
	e.State, e.Receipt, e.UpdatedAt = state, receipt, time.Now().UnixMilli()
	data.SourceEffects[id] = e
	return e, s.save(data)
}

// ReleaseSourceEffect returns a claimed effect to pending when delivery failed
// cleanly before transmission (for example, on a local disconnect race).
func (s *Store) ReleaseSourceEffect(src ProjectSource, claim, id string) error {
	if !validSourceValue(claim, 128) {
		return errors.New("invalid claim ID")
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	if err := data.checkPushBinding(src); err != nil {
		return err
	}
	e, ok := data.SourceEffects[id]
	if !ok || e.Claim != claim || e.Binding != src.Binding || e.State != "claimed" {
		return nil
	}
	e.State, e.Claim, e.UpdatedAt = "pending", "", time.Now().UnixMilli()
	data.SourceEffects[id] = e
	return s.save(data)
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
	data.SourceEffects[key] = SourceEffect{ID: key, State: "reserved", UpdatedAt: time.Now().UnixMilli()}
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
			source.UnconfirmedWrites[key] = TruncateUTF8Bytes(sanitizeSingleLine(target), maxSourceErrorBytes)
		} else {
			delete(source.UnconfirmedWrites, key)
		}
	}
	if state == "retry" {
		delete(data.SourceEffects, key)
	} else {
		e.State, e.UpdatedAt = state, time.Now().UnixMilli()
		data.SourceEffects[key] = e
	}
	return s.save(data)
}
