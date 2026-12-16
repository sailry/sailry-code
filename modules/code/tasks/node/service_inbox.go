package tasksnode

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (bc *boardCallCtx) callInboxAction() (json.RawMessage, []protocol.Event, error) {
	s := bc.s
	ctx := bc.ctx
	host := bc.host
	user := bc.user
	allowed := bc.allowed
	nodeID := bc.nodeID
	pinnedProject := bc.pinnedProject
	projectScoped := bc.projectScoped
	requestID := bc.requestID
	call := bc.call
	_, _, _, _, _, _, _, _, _, _ = s, ctx, host, user, allowed, nodeID, pinnedProject, projectScoped, requestID, call
	changedEvents := bc.changedEvents
	requireProject := bc.requireProject
	requireItemProject := bc.requireItemProject
	requireItemAccess := bc.requireItemAccess
	projectVisible := bc.projectVisible
	requireFeedbackSource := bc.requireFeedbackSource
	inboxVisible := bc.inboxVisible
	requireInboxAccess := bc.requireInboxAccess
	historyBots := bc.historyBots
	_, _, _, _, _, _, _, _, _ = changedEvents, requireProject, requireItemProject, requireItemAccess, projectVisible, requireFeedbackSource, inboxVisible, requireInboxAccess, historyBots

	switch call.Action {
	case "command_center_list":
		var req struct {
			assistant.BoardCursor
			SummaryOnly  bool   `json:"summary_only,omitempty"`
			SinceVersion string `json:"since_version,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil {
			return nil, nil, invalidCall("invalid board cursor")
		}
		cursor := req.BoardCursor
		cacheable := !projectScoped
		var version assistant.BoardFileVersion
		var versionToken string
		if cacheable {
			version = s.store.BoardFileVersion()
			versionToken = s.boardVersionToken(version, nodeID, user.ID, user.Local, allowed, req.SummaryOnly)
			if req.SinceVersion != "" && cursor.Offset == 0 && cursor.Snapshot == "" && req.SinceVersion == versionToken {
				return encodeJSON(struct {
					Unchanged bool   `json:"unchanged"`
					Version   string `json:"version"`
				}{
					Unchanged: true,
					Version:   versionToken,
				}, nil)
			}
			if cursor.Offset > 0 {
				s.boardPageMu.Lock()
				cached := s.boardPage
				if req.SummaryOnly {
					cached = s.summaryBoardPage
				}
				s.boardPageMu.Unlock()
				if cached.owner == user.ID && cached.local == user.Local && version.Matches(cached.version) && time.Now().Before(cached.until) && maps.Equal(allowed, cached.projects) {
					page, err := cached.document.Page(cursor)
					return page, nil, err
				}
			}
		}
		state, err := s.store.ReadCommandCenterState(nowOrWall(host))
		if err != nil {
			return nil, nil, err
		}
		filteredItems := make([]assistant.Item, 0, len(state.Items))
		itemsByID := make(map[uint64]assistant.Item, len(state.Items))
		for _, it := range state.Items {
			itemsByID[it.ID] = it
			if it.Node != nodeID || requireItemProject(it, false) != nil {
				continue
			}
			filteredItems = append(filteredItems, it)
		}
		if req.SummaryOnly {
			compactItems := make([]assistant.Item, len(filteredItems))
			for i, it := range filteredItems {
				compactItems[i] = compactItemForSummary(it)
			}
			document, err := json.Marshal(commandCenterSummaryPayload{
				Version: versionToken,
				Items:   compactItems,
			})
			if err != nil {
				return nil, nil, err
			}
			snapshot := assistant.NewBoardDocument(document)
			if cacheable && cursor.Offset == 0 && len(document) > protocol.NativeModuleJSONLimit && len(document) <= 8<<20 {
				s.boardPageMu.Lock()
				s.summaryBoardPage = cachedBoardDocument{owner: user.ID, local: user.Local, projects: maps.Clone(allowed), version: version, until: time.Now().Add(time.Minute), document: snapshot}
				s.boardPageMu.Unlock()
			}
			page, err := snapshot.Page(cursor)
			return page, nil, err
		}
		visibleBindings := state.Bindings
		visibleGroups := state.Groups
		var visibleMinutes []assistant.MeetingMinutes
		if !user.Local || projectScoped {
			visibleBindings = nil
			visibleGroups = nil
		} else {
			visibleMinutes = state.Minutes
		}
		filteredCharters := make([]assistant.Charter, 0, len(state.Charters))
		for _, c := range state.Charters {
			if projectVisible(c.Project) {
				if !user.Local {
					c.AcceptanceCommands = ""
				}
				filteredCharters = append(filteredCharters, c)
			}
		}
		filteredReports := make([]assistant.Report, 0, len(state.Reports))
		for _, r := range state.Reports {
			if projectVisible(r.Project) {
				filteredReports = append(filteredReports, r)
			}
		}
		slices.SortStableFunc(filteredReports, compareReportsNewestFirst)
		filteredInbox := make([]assistant.InboxItem, 0, len(state.Inbox))
		for _, it := range state.Inbox {
			if inboxVisible(it, itemsByID) {
				filteredInbox = append(filteredInbox, it)
			}
		}
		slices.SortStableFunc(filteredInbox, compareInboxOpenNewestFirst)
		filteredWakeUsage := make(map[protocol.ProjectID]int)
		for pid, count := range state.WakeUsage {
			if projectVisible(pid) {
				filteredWakeUsage[pid] = count
			}
		}
		filteredSources := make([]assistant.ProjectSource, 0, len(state.Sources))
		for _, src := range state.Sources {
			if !projectVisible(src.Project) || src.TargetRecipient != "" && !user.Local {
				continue
			}
			src.AdditionalProjects = slices.DeleteFunc(slices.Clone(src.AdditionalProjects), func(id protocol.ProjectID) bool { return !projectVisible(id) })
			filteredSources = append(filteredSources, redactClientSource(src, user.Local))
		}
		filteredTriage := make([]assistant.TriageItem, 0, len(state.TriageItems))
		for _, it := range state.TriageItems {
			visible := inboxVisible(assistant.InboxItem{Project: it.Project, Item: it.CardID, SourceID: it.SourceID}, itemsByID)
			if !visible && user.Local && !bc.projectScoped && it.CardID != 0 && projectVisible(it.Project) {
				// A source may be converted into a task in a different authorized project.
				linked, ok := itemsByID[it.CardID]
				visible = ok && linked.Node == nodeID && requireItemProject(linked, false) == nil
			}
			if visible {
				it.CardIDs = slices.DeleteFunc(slices.Clone(it.CardIDs), func(id uint64) bool {
					item, ok := itemsByID[id]
					return !ok || item.Node != nodeID || requireItemProject(item, false) != nil
				})
				filteredTriage = append(filteredTriage, it)
			}
		}
		var standingGrants []protocol.StandingApproval
		if user.Local {
			if rawGrants, grantErr := host.ListStandingApprovals(ctx, nil); grantErr == nil {
				nowMs := nowOrWall(host).UnixMilli()
				for _, g := range filterDispatchStandingGrants(rawGrants, nil, nowMs) {
					if g.Scope.Project != nil && !projectVisible(*g.Scope.Project) {
						continue
					}
					standingGrants = append(standingGrants, g)
				}
			}
		}
		bots := make([]assistant.Bot, 0, len(state.Bots))
		for _, b := range state.Bots {
			if b.VisibleTo(user.ID) {
				bots = append(bots, b)
			}
		}
		history, err := historyBots()
		if err != nil {
			return nil, nil, err
		}
		proposals, err := deskProposals(ctx, host, pinnedProject, projectVisible)
		if err != nil {
			return nil, nil, err
		}
		var visibleContactPermissions map[string]protocol.Permission
		var visibleSailryChat *assistant.SailryChat
		if user.Local && !projectScoped {
			visibleContactPermissions = state.ContactPermissions
			visibleSailryChat = state.SailryChat
		}
		document, err := json.Marshal(commandCenterListPayload{
			Version:            versionToken,
			Proposals:          proposals,
			HistoryBots:        history,
			Bots:               bots,
			Items:              filteredItems,
			Bindings:           visibleBindings,
			Groups:             visibleGroups,
			Charters:           filteredCharters,
			Reports:            filteredReports,
			Inbox:              filteredInbox,
			WakeUsage:          filteredWakeUsage,
			Minutes:            visibleMinutes,
			Sources:            filteredSources,
			Triage:             compactTriageForList(filteredTriage),
			StandingGrants:     standingGrants,
			ContactPermissions: visibleContactPermissions,
			SailryChat:         visibleSailryChat,
		})
		if err != nil {
			return nil, nil, err
		}
		snapshot := assistant.NewBoardDocument(document)
		if cacheable && cursor.Offset == 0 && len(document) > protocol.NativeModuleJSONLimit && len(document) <= 8<<20 {
			s.boardPageMu.Lock()
			s.boardPage = cachedBoardDocument{owner: user.ID, local: user.Local, projects: maps.Clone(allowed), version: version, until: time.Now().Add(time.Minute), document: snapshot}
			s.boardPageMu.Unlock()
		}
		page, err := snapshot.Page(cursor)
		return page, nil, err

	case "command_center_index":
		state, err := s.store.ReadCommandCenterState(nowOrWall(host))
		if err != nil {
			return nil, nil, err
		}
		itemsByID := make(map[uint64]assistant.Item, len(state.Items))
		visibleItems := make([]assistant.Item, 0, len(state.Items))
		for _, it := range state.Items {
			itemsByID[it.ID] = it
			if it.Node == nodeID && requireItemProject(it, false) == nil {
				visibleItems = append(visibleItems, it)
			}
		}
		charters := make([]assistant.Charter, 0, len(state.Charters))
		for _, c := range state.Charters {
			if projectVisible(c.Project) {
				if !user.Local {
					c.AcceptanceCommands = ""
				}
				charters = append(charters, c)
			}
		}
		openInbox := make([]assistant.InboxItem, 0, len(state.Inbox))
		for _, it := range state.Inbox {
			if it.State == assistant.InboxOpen && inboxVisible(it, itemsByID) {
				openInbox = append(openInbox, it)
			}
		}
		slices.SortStableFunc(openInbox, compareInboxOpenNewestFirst)
		openTriage := make([]assistant.TriageItem, 0, len(state.TriageItems))
		for _, it := range state.TriageItems {
			if it.Status == assistant.TriageOpen && projectVisible(it.Project) && requireFeedbackSource(it.Project, it.SourceID) == nil {
				openTriage = append(openTriage, it)
			}
		}
		proposals, err := deskProposals(ctx, host, pinnedProject, projectVisible)
		if err != nil {
			return nil, nil, err
		}
		waitingProposals := make([]assistant.WaitingProposal, len(proposals))
		for i, p := range proposals {
			waitingProposals[i] = assistant.WaitingProposal{
				Project:   p.Project,
				Session:   p.Session,
				Recipient: proposalWaitingRecipient(ctx, host, p.Session),
			}
		}
		waitingCounts := assistant.ComputeContactWaitingCounts(nodeID, visibleItems, charters, waitingProposals, openInbox, openTriage)
		return encodeJSON(struct {
			Proposals     []protocol.ProjectTaskProposal `json:"proposals,omitempty"`
			WaitingCounts map[string]int                 `json:"waiting_counts,omitempty"`
			Charters      []assistant.Charter            `json:"charters"`
			OpenInbox     []assistant.InboxItem          `json:"open_inbox"`
		}{proposals, waitingCounts, charters, openInbox}, nil)

	case "report_list":
		var req struct {
			Project protocol.ProjectID `json:"project,omitzero"`
			Limit   int                `json:"limit,omitempty"`
		}
		if len(call.Input) > 0 {
			if err := json.Unmarshal(call.Input, &req); err != nil {
				return nil, nil, invalidCall("invalid report_list payload")
			}
		}
		if req.Limit < 0 {
			return nil, nil, invalidCall("invalid report_list limit")
		}
		targetProject := req.Project
		if targetProject != (protocol.ProjectID{}) {
			if err := requireProject(targetProject, false); err != nil {
				return nil, nil, err
			}
			reports, err := s.store.ListReports(targetProject, req.Limit)
			if err != nil {
				return nil, nil, err
			}
			return encodeJSON(struct {
				Reports []assistant.Report `json:"reports"`
			}{reports}, nil)
		}
		if projectScoped {
			if err := requireProject(pinnedProject, false); err != nil {
				return nil, nil, err
			}
			reports, err := s.store.ListReports(pinnedProject, req.Limit)
			if err != nil {
				return nil, nil, err
			}
			return encodeJSON(struct {
				Reports []assistant.Report `json:"reports"`
			}{reports}, nil)
		}
		all, err := s.store.ListReports(protocol.ProjectID{}, 0)
		if err != nil {
			return nil, nil, err
		}
		filtered := make([]assistant.Report, 0, len(all))
		for _, r := range all {
			if _, ok := allowed[r.Project]; !ok {
				continue
			}
			filtered = append(filtered, r)
			if req.Limit > 0 && len(filtered) >= req.Limit {
				break
			}
		}
		return encodeJSON(struct {
			Reports []assistant.Report `json:"reports"`
		}{filtered}, nil)

	case "inbox_detail":
		var req struct {
			ID uint64 `json:"id"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.ID == 0 {
			return nil, nil, invalidCall("invalid inbox_detail payload")
		}
		var detail struct {
			Inbox  *assistant.InboxItem  `json:"inbox,omitempty"`
			Triage *assistant.TriageItem `json:"triage,omitempty"`
		}
		row, found, err := s.readInboxItem(req.ID)
		if err != nil {
			return nil, nil, err
		}
		triageID := req.ID
		if found {
			if err := requireInboxAccess(row, false); err != nil {
				return nil, nil, err
			}
			detail.Inbox = &row
			triageID = row.TriageID
		}
		if triageID != 0 {
			triage, exists, err := s.store.ReadTriageItem(triageID)
			if err != nil {
				return nil, nil, err
			}
			if exists && (!found || triage.Project == row.Project && (row.SourceID == "" || row.SourceID == triage.SourceID)) {
				gate := requireInboxAccess(assistant.InboxItem{Project: triage.Project, Item: triage.CardID, SourceID: triage.SourceID}, false)
				if gate == nil {
					detail.Triage = &triage
				} else if !found {
					return nil, nil, gate
				}
			}
		}
		if !found && detail.Triage == nil {
			return nil, nil, &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: "feedback is unavailable"}
		}
		return encodeJSON(detail, nil)

	case "inbox_list":
		var req struct {
			Project       protocol.ProjectID `json:"project,omitzero"`
			IncludeClosed bool               `json:"include_closed,omitempty"`
		}
		if len(call.Input) > 0 {
			if err := json.Unmarshal(call.Input, &req); err != nil {
				return nil, nil, invalidCall("invalid inbox_list payload")
			}
		}
		if req.Project != (protocol.ProjectID{}) {
			if err := requireProject(req.Project, false); err != nil {
				return nil, nil, err
			}
			items, err := s.store.ListInbox(req.Project, req.IncludeClosed)
			if err != nil {
				return nil, nil, err
			}
			return encodeJSON(struct {
				Inbox []assistant.InboxItem `json:"inbox"`
			}{items}, nil)
		}
		if projectScoped {
			if err := requireProject(pinnedProject, false); err != nil {
				return nil, nil, err
			}
			items, err := s.store.ListInbox(pinnedProject, req.IncludeClosed)
			if err != nil {
				return nil, nil, err
			}
			return encodeJSON(struct {
				Inbox []assistant.InboxItem `json:"inbox"`
			}{items}, nil)
		}
		all, err := s.store.ListInbox(protocol.ProjectID{}, req.IncludeClosed)
		if err != nil {
			return nil, nil, err
		}
		filtered := make([]assistant.InboxItem, 0, len(all))
		for _, it := range all {
			if inboxVisible(it, nil) {
				filtered = append(filtered, it)
			}
		}
		return encodeJSON(struct {
			Inbox []assistant.InboxItem `json:"inbox"`
		}{filtered}, nil)

	case "inbox_resolve":
		var req struct {
			ID    uint64 `json:"id"`
			State string `json:"state,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.ID == 0 {
			return nil, nil, invalidCall("invalid inbox_resolve payload")
		}
		state := strings.TrimSpace(req.State)
		if state == "" {
			state = assistant.InboxResolved
		}
		row, found, err := s.readInboxItem(req.ID)
		if err != nil {
			return nil, nil, err
		}
		if !found {
			return nil, nil, &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: fmt.Sprintf("inbox item %d not found", req.ID)}
		}
		if err := requireInboxAccess(row, true); err != nil {
			return nil, nil, err
		}
		resolved, err := s.store.ResolveInboxItem(req.ID, state)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		resolveInboxNotices(ctx, host, resolved)
		return encodeJSON(resolved, changedEvents(true))

	case "inbox_delete":
		var req struct {
			IDs         []uint64 `json:"ids"`
			HandledOnly bool     `json:"handled_only"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || len(req.IDs) == 0 || slices.Contains(req.IDs, 0) {
			return nil, nil, invalidCall("invalid inbox_delete payload")
		}
		all, err := s.store.ListInbox(protocol.ProjectID{}, true)
		if err != nil {
			return nil, nil, err
		}
		for _, id := range req.IDs {
			idx := slices.IndexFunc(all, func(it assistant.InboxItem) bool { return it.ID == id })
			if idx < 0 {
				continue
			}
			if err := requireInboxAccess(all[idx], true); err != nil {
				return nil, nil, err
			}
		}
		removed, err := s.store.DeleteInboxItems(req.IDs, req.HandledOnly)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		// A deleted item's notification goes with it.
		resolveInboxNotices(ctx, host, removed...)
		return encodeJSON(struct {
			Deleted int `json:"deleted"`
		}{len(removed)}, changedEvents(len(removed) > 0))

	case "inbox_reopen":
		var req struct {
			ID uint64 `json:"id"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.ID == 0 {
			return nil, nil, invalidCall("invalid inbox_reopen payload")
		}
		row, found, err := s.readInboxItem(req.ID)
		if err != nil {
			return nil, nil, err
		}
		if !found {
			return nil, nil, &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: fmt.Sprintf("inbox item %d not found", req.ID)}
		}
		if err := requireInboxAccess(row, true); err != nil {
			return nil, nil, err
		}
		reopened, changed, err := s.store.ReopenInboxItem(req.ID)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		if changed {
			publishInboxNotice(ctx, host, reopened)
		}
		return encodeJSON(reopened, changedEvents(changed))

	case "inbox_resolve_session":
		var req struct {
			Session protocol.SessionID    `json:"session"`
			Kinds   []assistant.InboxKind `json:"kinds,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Session == (protocol.SessionID{}) {
			return nil, nil, invalidCall("invalid inbox_resolve_session payload")
		}
		if !user.Local {
			return nil, nil, permissionDenied("inbox writes are restricted to the local user")
		}
		if err := host.CheckSessionAccess(ctx, req.Session); err != nil {
			return nil, nil, err
		}
		if projectScoped {
			all, err := s.store.ListInbox(protocol.ProjectID{}, false)
			if err != nil {
				return nil, nil, err
			}
			for _, it := range all {
				if it.Session == req.Session && it.Project != pinnedProject {
					return nil, nil, permissionDenied("session inbox items exceed call project scope")
				}
			}
		}
		resolved, err := s.store.ResolveSessionInbox(req.Session, req.Kinds...)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		if len(resolved) > 0 {
			resolveInboxNotices(ctx, host, resolved...)
		}
		return encodeJSON(struct {
			Resolved []assistant.InboxItem `json:"resolved"`
		}{resolved}, changedEvents(len(resolved) > 0))

	default:
		return nil, nil, invalidCall(fmt.Sprintf("unsupported assistant action %q", call.Action))
	}
}

type commandCenterListPayload struct {
	Version            string                                     `json:"version,omitempty"`
	Proposals          []protocol.ProjectTaskProposal             `json:"proposals,omitempty"`
	HistoryBots        map[string]assistant.HistoricalBotIdentity `json:"history_bots,omitempty"`
	Bots               []assistant.Bot                            `json:"bots"`
	Items              []assistant.Item                           `json:"items"`
	Bindings           []assistant.Binding                        `json:"bindings,omitempty"`
	Groups             []assistant.Group                          `json:"groups"`
	Charters           []assistant.Charter                        `json:"charters"`
	Reports            []assistant.Report                         `json:"reports"`
	Inbox              []assistant.InboxItem                      `json:"inbox"`
	WakeUsage          map[protocol.ProjectID]int                 `json:"wake_usage,omitempty"`
	Minutes            []assistant.MeetingMinutes                 `json:"minutes,omitempty"`
	Sources            []assistant.ProjectSource                  `json:"sources,omitempty"`
	Triage             []assistant.TriageItem                     `json:"triage,omitempty"`
	StandingGrants     []protocol.StandingApproval                `json:"standing_grants,omitempty"`
	ContactPermissions map[string]protocol.Permission             `json:"contact_permissions,omitempty"`
	SailryChat         *assistant.SailryChat                      `json:"sailry_chat,omitempty"`
}

type commandCenterSummaryPayload struct {
	Version string           `json:"version,omitempty"`
	Items   []assistant.Item `json:"items"`
}

const summaryPreviewMaxRunes = 240

func (s *BoardService) boardVersionToken(
	version assistant.BoardFileVersion,
	nodeID protocol.NodeID,
	userID protocol.UserID,
	local bool,
	allowed map[protocol.ProjectID]string,
	summaryOnly bool,
) string {
	exists := version.Matches(version)
	s.boardPageMu.Lock()
	if s.boardVersionEpoch == "" {
		var raw [8]byte
		if _, err := rand.Read(raw[:]); err == nil {
			s.boardVersionEpoch = hex.EncodeToString(raw[:])
		} else {
			s.boardVersionEpoch = strconv.FormatInt(time.Now().UnixNano(), 16)
		}
	}
	if !s.boardVersionKnown {
		s.boardVersionKnown = true
		s.boardVersionExists = exists
		s.boardVersion = version
		s.boardVersionGen = 1
	} else if exists != s.boardVersionExists || (exists && !version.Matches(s.boardVersion)) {
		s.boardVersionExists = exists
		s.boardVersion = version
		s.boardVersionGen++
	}
	epoch := s.boardVersionEpoch
	gen := s.boardVersionGen
	s.boardPageMu.Unlock()

	h := sha256.New()
	writePart := func(v string) {
		_, _ = h.Write([]byte(v))
		_, _ = h.Write([]byte{0})
	}
	writePart(epoch)
	writePart(strconv.FormatUint(gen, 10))
	writePart(nodeID.String())
	writePart(userID.String())
	if local {
		writePart("1")
	} else {
		writePart("0")
	}
	if summaryOnly {
		writePart("1")
	} else {
		writePart("0")
	}
	if len(allowed) > 0 {
		ids := make([]string, 0, len(allowed))
		for pid := range allowed {
			ids = append(ids, pid.String())
		}
		slices.Sort(ids)
		for _, id := range ids {
			writePart(id)
		}
	}
	sum := h.Sum(nil)
	return hex.EncodeToString(sum[:16])
}

func compactSummaryPreview(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if s == "" || maxRunes <= 0 {
		return ""
	}
	collapsed := strings.Join(strings.Fields(s), " ")
	runes := []rune(collapsed)
	if len(runes) <= maxRunes {
		return collapsed
	}
	return strings.TrimSpace(string(runes[:maxRunes]))
}

func compactItemForSummary(it assistant.Item) assistant.Item {
	it.Description = compactSummaryPreview(it.Description, summaryPreviewMaxRunes)
	it.Delivery = compactSummaryPreview(it.Delivery, summaryPreviewMaxRunes)
	it.Progress = compactSummaryPreview(it.Progress, summaryPreviewMaxRunes)
	it.FailureReason = compactSummaryPreview(it.FailureReason, summaryPreviewMaxRunes)
	it.ReviewNote = compactSummaryPreview(it.ReviewNote, summaryPreviewMaxRunes)
	it.PreReviewNote = compactSummaryPreview(it.PreReviewNote, summaryPreviewMaxRunes)
	it.OwnerAsk = compactSummaryPreview(it.OwnerAsk, summaryPreviewMaxRunes)
	it.NeedsInput = compactSummaryPreview(it.NeedsInput, summaryPreviewMaxRunes)
	it.AcceptanceCriteria = ""
	it.ReportSections = ""
	// The mobile review queue needs presence, not the late delivery's contents.
	if it.Status == assistant.Done && it.NeedsOwnerReview() {
		it.PendingDelivery = "…"
	} else {
		it.PendingDelivery = ""
	}
	it.PendingStart = ""
	return it
}

func compactTriageForList(items []assistant.TriageItem) []assistant.TriageItem {
	if len(items) == 0 {
		return items
	}
	out := make([]assistant.TriageItem, len(items))
	for i, it := range items {
		compact := assistant.TriageItem{
			SubscriptionContact: it.SubscriptionContact,
			ID:                  it.ID,
			Key:                 it.Key,
			Project:             it.Project,
			SourceID:            it.SourceID,
			Ref: protocol.ExternalRef{
				Provider: it.Ref.Provider,
				Kind:     it.Ref.Kind,
				ID:       it.Ref.ID,
				Key:      it.Ref.Key,
			},
			Author:      it.Author,
			Title:       assistant.TruncateUTF8Bytes(it.Title, 200),
			Status:      it.Status,
			CIState:     it.CIState,
			CardID:      it.CardID,
			CardIDs:     it.CardIDs,
			FirstSeenAt: it.FirstSeenAt,
			UpdatedAt:   it.UpdatedAt,
			UpdatedSeq:  it.UpdatedSeq,
		}
		compact.Summary = assistant.TruncateUTF8Bytes(it.Summary, 200)
		if link, err := url.Parse(it.Ref.URL); err == nil && (link.Scheme == "http" || link.Scheme == "https") && link.Hostname() != "" && link.User == nil {
			compact.Ref.URL = it.Ref.URL
		}
		out[i] = compact
	}
	return out
}
