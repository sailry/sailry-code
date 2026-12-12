package desktop

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"

	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type projectNavRow struct {
	ProjectID protocol.ProjectID
	Name      string
	Charter   service.Charter
}

type executorMeta struct {
	Key           string
	ID            string
	Kind          string // "bot" or "group"
	Name          string
	Icon          string
	MemberAvatars []string
}

type taskRecordCache struct {
	cancel  context.CancelFunc
	records []service.TaskRecord
	loaded  bool
	failed  bool
}

type taskArtifactCache struct {
	cancel   context.CancelFunc
	revision uint64
	items    []protocol.ArtifactSummary
	loaded   bool
	failed   bool
}

type connectorAccountOption struct {
	ID      protocol.ConnectorAccountID `json:"id"`
	Kind    string                      `json:"kind"`
	Label   string                      `json:"label"`
	Account string                      `json:"account_name"`
}

// boardView caches the latest CommandCenterState from a profile's tasks.Store
// and integrates with live view.Services for real project names, Bot/Group
// identities, native module RPCs, and right-panel tabs.
type boardView struct {
	mu                sync.Mutex
	services          view.Services
	invalidateFn      func()
	fillContactPrompt func(node protocol.NodeID, contactKey, text string) bool
	sendContactPrompt func(node protocol.NodeID, contactKey, text string) bool
	openContact       func(node protocol.NodeID, contactKey string) bool
	activeContactKey  string
	readOnly          bool
	accepting         map[uint64]bool
	rpcVersion        string
	fetching          bool
	reloadNeeded      bool
	fetchedAt         time.Time
	pollInterval      time.Duration
	state             service.CommandCenterState
	router            *taskLinkRouter

	// Active modal dialog requests triggered from the Projects tab.
	charterDialogSeq  uint64
	charterDialogProj protocol.ProjectID
	sourcesDialogSeq  uint64
	sourcesDialogProj protocol.ProjectID

	// Cached per-item activity records fetched asynchronously for task detail tabs.
	records map[uint64]*taskRecordCache

	// Cached per-session HTML artifacts fetched asynchronously for task detail tabs.
	artifacts        map[protocol.SessionID]*taskArtifactCache
	artifactSessions map[uint64]protocol.SessionID

	// Cached connector accounts for External Sources dialog.
	sourceAccounts       []connectorAccountOption
	sourceAccountsLoaded bool
	sourceAccountsBusy   bool
	sourceAccountsReload bool
}

func newBoardView() *boardView {
	return &boardView{
		records:          make(map[uint64]*taskRecordCache),
		artifacts:        make(map[protocol.SessionID]*taskArtifactCache),
		artifactSessions: make(map[uint64]protocol.SessionID),
		pollInterval:     2 * time.Second,
	}
}

func (b *boardView) attachSlotContext(services view.Services, inv func()) {
	if b == nil {
		return
	}
	b.mu.Lock()
	if services.Snapshot != nil || services.OpenPanelTab != nil || services.Execute != nil {
		if services.Execute == nil && b.services.Execute != nil {
			services.Execute = b.services.Execute
		}
		if services.Prepare == nil && b.services.Prepare != nil {
			services.Prepare = b.services.Prepare
		}
		if services.Async == nil && b.services.Async != nil {
			services.Async = b.services.Async
		}
		if services.Post == nil && b.services.Post != nil {
			services.Post = b.services.Post
		}
		b.services = services
	}
	if inv != nil {
		b.invalidateFn = inv
	}
	b.mu.Unlock()
}

func (b *boardView) postToast(outcome kit.Outcome, msg string) {
	if b == nil || strings.TrimSpace(msg) == "" {
		return
	}
	if post := b.getServices().Post; post != nil {
		post(func(c *ui.Context) {
			if c != nil {
				kit.Toast(c, outcome, msg)
			}
		})
	}
}

func (b *boardView) postFailedToast(msg string) {
	b.postToast(kit.Failed, msg)
}

func (b *boardView) setFillContactPrompt(fn func(node protocol.NodeID, contactKey, text string) bool) {
	if b == nil || fn == nil {
		return
	}
	b.mu.Lock()
	b.fillContactPrompt = fn
	b.mu.Unlock()
}

func (b *boardView) setSendContactPrompt(fn func(node protocol.NodeID, contactKey, text string) bool) {
	if b == nil || fn == nil {
		return
	}
	b.mu.Lock()
	b.sendContactPrompt = fn
	b.mu.Unlock()
}

func (b *boardView) setActiveContact(key string) {
	if b == nil {
		return
	}
	norm := cmp.Or(service.NormalizeContactKey(key), strings.TrimSpace(key))
	if norm == "" {
		return
	}
	b.mu.Lock()
	b.activeContactKey = norm
	b.mu.Unlock()
}

func (b *boardView) activeScope() string {
	if b == nil {
		return ""
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.activeContactKey
}

func (b *boardView) fillTaskPrompt(item service.Item, text string) bool {
	if b == nil || strings.TrimSpace(text) == "" {
		return false
	}
	b.mu.Lock()
	fn := b.fillContactPrompt
	b.mu.Unlock()
	if fn == nil {
		return false
	}
	node, key := b.taskContact(item)
	return fn(node, key, text)
}

func (b *boardView) openTaskContact(item service.Item) bool {
	b.mu.Lock()
	fn := b.openContact
	b.mu.Unlock()
	if fn == nil {
		return false
	}
	node, key := b.taskContact(item)
	return fn(node, key)
}

func (b *boardView) taskContact(item service.Item) (protocol.NodeID, string) {
	st := b.snapshot()
	leadByProj := make(map[protocol.ProjectID]string, len(st.Charters))
	for _, ch := range st.Charters {
		if strings.TrimSpace(ch.Lead) != "" {
			leadByProj[ch.Project] = ch.Lead
		}
	}
	b.mu.Lock()
	node := cmp.Or(item.Node, b.services.Node)
	active := b.activeContactKey
	b.mu.Unlock()
	return node, cmp.Or(itemContactKey(item, leadByProj), active)
}

func (b *boardView) getServices() view.Services {
	if b == nil {
		return view.Services{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.services
}

func (b *boardView) invalidate() {
	if b == nil {
		return
	}
	b.mu.Lock()
	inv := b.invalidateFn
	b.mu.Unlock()
	if b.router != nil {
		b.router.refreshTabs()
	}
	if inv != nil {
		inv()
	}
}

func (b *boardView) forceReload() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.reloadNeeded = true
	b.clearTaskRecordsLocked()
	b.mu.Unlock()
	b.invalidate()
}

type commandCenterRPCResponse struct {
	Unchanged          bool                           `json:"unchanged,omitempty"`
	Version            string                         `json:"version,omitempty"`
	Bots               []service.Bot                  `json:"bots,omitempty"`
	Items              []service.Item                 `json:"items,omitempty"`
	Bindings           []service.Binding              `json:"bindings,omitempty"`
	Groups             []service.Group                `json:"groups,omitempty"`
	Charters           []service.Charter              `json:"charters,omitempty"`
	Reports            []service.Report               `json:"reports,omitempty"`
	Inbox              []service.InboxItem            `json:"inbox,omitempty"`
	WakeUsage          map[protocol.ProjectID]int     `json:"wake_usage,omitempty"`
	Minutes            []service.MeetingMinutes       `json:"minutes,omitempty"`
	Sources            []service.ProjectSource        `json:"sources,omitempty"`
	Triage             []service.TriageItem           `json:"triage,omitempty"`
	ContactPermissions map[string]protocol.Permission `json:"contact_permissions,omitempty"`
	SailryChat         *service.SailryChat            `json:"sailry_chat,omitempty"`
}

func (b *boardView) snapshot() service.CommandCenterState {
	if b == nil {
		return service.CommandCenterState{}
	}
	b.mu.Lock()
	st := b.state
	services := b.services
	shouldFetch := !b.fetching && services.Execute != nil && services.Prepare != nil &&
		(b.fetchedAt.IsZero() || b.reloadNeeded || time.Since(b.fetchedAt) >= b.pollInterval)
	var sinceVersion string
	if shouldFetch {
		b.fetching = true
		b.reloadNeeded = false
		sinceVersion = b.rpcVersion
	}
	b.mu.Unlock()
	if shouldFetch {
		b.fetchCommandCenterStateAsync(services, sinceVersion)
		b.mu.Lock()
		st = b.state
		b.mu.Unlock()
	}
	return st
}

func (b *boardView) fetchCommandCenterStateAsync(services view.Services, sinceVersion string) {
	// Failed first reads and rejected jobs must respect the poll interval too.
	// Leave a concurrent explicit reload pending for the next frame.
	failed := func() {
		b.mu.Lock()
		b.fetching = false
		b.fetchedAt = time.Now()
		b.mu.Unlock()
	}
	run := func() {
		raw, err := service.ReadBoardDocument(context.Background(), func(cursor service.BoardCursor) (json.RawMessage, error) {
			req := struct {
				service.BoardCursor
				SinceVersion string `json:"since_version,omitempty"`
			}{
				BoardCursor: cursor,
			}
			if cursor.Offset == 0 {
				req.SinceVersion = sinceVersion
			}
			return callTasksModule[json.RawMessage](services, context.Background(), "command_center_list", protocol.ProjectID{}, req)
		})
		var resp commandCenterRPCResponse
		if err != nil || json.Unmarshal(raw, &resp) != nil {
			failed()
			return
		}
		changed := false
		needRefetch := false
		b.mu.Lock()
		b.fetchedAt = time.Now()
		if resp.Unchanged {
			if resp.Version != "" {
				b.rpcVersion = resp.Version
			}
		} else {
			if resp.Version != b.rpcVersion && len(b.records) != 0 {
				b.clearTaskRecordsLocked()
			}
			b.rpcVersion = resp.Version
			b.state = service.CommandCenterState{
				Bots:               resp.Bots,
				Items:              resp.Items,
				Bindings:           resp.Bindings,
				Groups:             resp.Groups,
				Charters:           resp.Charters,
				Reports:            resp.Reports,
				Inbox:              resp.Inbox,
				WakeUsage:          resp.WakeUsage,
				Minutes:            resp.Minutes,
				Sources:            resp.Sources,
				TriageItems:        resp.Triage,
				ContactPermissions: resp.ContactPermissions,
				SailryChat:         resp.SailryChat,
			}
			changed = true
		}
		if b.reloadNeeded {
			// Keep b.fetching == true across the handoff so UI frames cannot
			// launch a duplicate concurrent fetch while the reload runs.
			b.reloadNeeded = false
			needRefetch = true
		} else {
			b.fetching = false
		}
		b.mu.Unlock()
		if changed {
			if services.Post != nil {
				services.Post(func(_ *ui.Context) { b.invalidate() })
			} else {
				b.invalidate()
			}
		}
		if needRefetch {
			b.fetchCommandCenterStateAsync(services, "")
			return
		}
	}
	if services.Async != nil {
		if !services.Async(run) {
			failed()
		}
		return
	}
	go run()
}

type liveCatalog struct {
	projects []protocol.Project
	roles    []protocol.RoleProfile
	teams    []protocol.TeamProfile
	sessions []view.Session
}

func (b *boardView) liveCatalog() liveCatalog {
	services := b.getServices()
	if services.Snapshot == nil {
		return liveCatalog{}
	}
	snap, ok := services.Snapshot(services.Node)
	if (!ok || snap == nil) && services.Nodes != nil {
		for _, n := range services.Nodes() {
			if n.Local {
				if s, found := services.Snapshot(n.ID); found && s != nil {
					snap = s
					break
				}
			}
		}
	}
	if snap == nil {
		return liveCatalog{}
	}
	return liveCatalog{
		projects: snap.Projects,
		roles:    snap.Roles,
		teams:    snap.Teams,
		sessions: snap.Sessions,
	}
}

// projectName resolves the human-readable project name from Harness's live
// Node snapshot. Never returns a raw UUID string.
func (b *boardView) projectName(id protocol.ProjectID) string {
	if id == (protocol.ProjectID{}) {
		return ""
	}
	cat := b.liveCatalog()
	for _, proj := range cat.projects {
		if proj.ID == id && strings.TrimSpace(proj.Name) != "" {
			return strings.TrimSpace(proj.Name)
		}
	}
	return ""
}

// charterProjects returns all live projects paired with their stored Charter
// (or a default Charter if not yet configured), sorted by name.
func (b *boardView) charterProjects() []projectNavRow {
	st := b.snapshot()
	charterByProj := make(map[protocol.ProjectID]service.Charter, len(st.Charters))
	for _, ch := range st.Charters {
		charterByProj[ch.Project] = ch
	}
	var rows []projectNavRow
	seen := make(map[protocol.ProjectID]bool)
	cat := b.liveCatalog()
	for _, proj := range cat.projects {
		ch, ok := charterByProj[proj.ID]
		if !ok {
			ch = service.Charter{
				Project:  proj.ID,
				Lead:     service.LeadBot,
				Autonomy: service.AutonomyPropose,
			}
		}
		rows = append(rows, projectNavRow{
			ProjectID: proj.ID,
			Name:      strings.TrimSpace(proj.Name),
			Charter:   ch,
		})
		seen[proj.ID] = true
	}
	// Include any stored charter whose project is not currently in the snapshot
	// only if we have a real name; never display raw UUIDs when live projects exist.
	for _, ch := range st.Charters {
		if seen[ch.Project] {
			continue
		}
		if name := b.projectName(ch.Project); name != "" {
			rows = append(rows, projectNavRow{
				ProjectID: ch.Project,
				Name:      name,
				Charter:   ch,
			})
		}
	}
	slices.SortFunc(rows, func(a, b projectNavRow) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.ProjectID.String(), b.ProjectID.String())
	})
	return rows
}

func (b *boardView) charterFor(project protocol.ProjectID) service.Charter {
	st := b.snapshot()
	for _, ch := range st.Charters {
		if ch.Project == project {
			return ch
		}
	}
	return service.Charter{
		Project:  project,
		Lead:     service.LeadBot,
		Autonomy: service.AutonomyPropose,
	}
}

func (b *boardView) executorInfo(key string) (executorMeta, bool) {
	norm := cmp.Or(service.NormalizeContactKey(key), strings.TrimSpace(key))
	if norm == "" {
		return executorMeta{}, false
	}
	cat := b.liveCatalog()
	roleIcon := func(r protocol.RoleProfile) string {
		if r.Appearance != nil {
			return r.Appearance.Icon
		}
		return ""
	}
	if id, ok := strings.CutPrefix(norm, "role:"); ok {
		for _, r := range cat.roles {
			if r.ID.String() == id {
				return executorMeta{
					Key:  norm,
					ID:   id,
					Kind: "bot",
					Name: strings.TrimSpace(r.Name),
					Icon: roleIcon(r),
				}, true
			}
		}
	}
	if id, ok := strings.CutPrefix(norm, "team:"); ok {
		avatarByRole := make(map[protocol.RoleID]string, len(cat.roles))
		for _, r := range cat.roles {
			avatarByRole[r.ID] = roleIcon(r)
		}
		for _, t := range cat.teams {
			if t.ID.String() == id {
				avatars := make([]string, 0, len(t.Members))
				for _, mid := range t.Members {
					avatars = append(avatars, avatarByRole[mid])
				}
				return executorMeta{
					Key:           norm,
					ID:            id,
					Kind:          "group",
					Name:          strings.TrimSpace(t.Name),
					MemberAvatars: avatars,
				}, true
			}
		}
	}
	return executorMeta{}, false
}

// Look up only the exact executor projection. A missing remote node or a
// missing session is unknown, not evidence that work is idle.
func (b *boardView) sessionActivity(node protocol.NodeID, id protocol.SessionID) (title string, busy, known bool) {
	services := b.getServices()
	if id == (protocol.SessionID{}) || services.Snapshot == nil {
		return
	}
	snap, ok := services.Snapshot(node)
	if !ok || snap == nil || (snap.Node != (protocol.NodeID{}) && snap.Node != node) {
		return
	}
	for _, sess := range snap.Sessions {
		if sess.ID != id {
			continue
		}
		a := sess.Activity
		title = strings.TrimSpace(a.Title)
		if sess.Archived {
			return title, false, true
		}
		run := a.Run
		own := run != nil && (run.Origin == nil || *run.Origin == id) && (run.Session == (protocol.SessionID{}) || run.Session == id)
		if a.Waiting != nil && (run == nil || own) {
			return title, false, true
		}
		busy = a.Background > 0 || !a.QueuePaused && (a.Queued > 0 || own && run.Status == protocol.ConversationStatusQueued) || own && (run.Status == protocol.ConversationStatusRunning || run.Status == protocol.ConversationStatusStopping)
		return title, busy, true
	}
	return
}

func (b *boardView) sessionRunning(node protocol.NodeID, id protocol.SessionID) bool {
	_, busy, _ := b.sessionActivity(node, id)
	return busy
}

func (b *boardView) itemHasRunningSession(item service.Item) bool {
	node, id := b.process(item)
	return b.sessionRunning(node, id)
}

func (b *boardView) process(it service.Item) (protocol.NodeID, protocol.SessionID) {
	base := cmp.Or(it.Node, b.getServices().Node)
	if it.Assignment != (protocol.SessionID{}) {
		return cmp.Or(it.ExecutionNode, base), it.Assignment
	}
	return base, protocol.SessionID{}
}

func (b *boardView) itemIsPreReviewing(item service.Item) bool {
	return !item.Finished() && item.PreReviewStatus == service.PreReviewPending && strings.TrimSpace(item.NeedsInput) == ""
}

func (b *boardView) itemIsBusy(item service.Item) bool {
	return b.itemHasRunningSession(item) || b.itemIsPreReviewing(item)
}

func (b *boardView) item(id uint64) (service.Item, bool) {
	if b == nil || id == 0 {
		return service.Item{}, false
	}
	st := b.snapshot()
	for _, it := range st.Items {
		if it.ID == id {
			return it, true
		}
	}
	return service.Item{}, false
}

func (b *boardView) itemByWorkID(workID string) (service.Item, bool) {
	if b == nil || strings.TrimSpace(workID) == "" {
		return service.Item{}, false
	}
	st := b.snapshot()
	for _, it := range st.Items {
		if it.WorkID != (protocol.RequestID{}) && strings.EqualFold(it.WorkID.String(), workID) {
			return it, true
		}
	}
	return service.Item{}, false
}

func (b *boardView) itemsForSession(node protocol.NodeID, session protocol.SessionID) []service.Item {
	if session == (protocol.SessionID{}) {
		return nil
	}
	st := b.snapshot()
	var out []service.Item
	for _, it := range st.Items {
		if n, id := b.process(it); (n == node && id == session) || (it.Session == session && cmp.Or(it.Node, b.getServices().Node) == node) {
			out = append(out, it)
		}
	}
	return out
}

func itemContactKey(item service.Item, leadByProj map[protocol.ProjectID]string) string {
	if key := service.NormalizeContactKey(item.SourceGroup); key != "" {
		return key
	}
	if key := service.NormalizeContactKey(item.ContactExecutor()); key != "" {
		return key
	}
	return service.NormalizeContactKey(leadByProj[item.Project])
}

func (b *boardView) contactTasks(contactKey string) (waiting, abnormal, running, recentDone []service.Item) {
	st := b.snapshot()
	leadByProj := make(map[protocol.ProjectID]string, len(st.Charters))
	for _, ch := range st.Charters {
		if strings.TrimSpace(ch.Lead) != "" {
			leadByProj[ch.Project] = ch.Lead
		}
	}
	blockedItems := make(map[uint64]bool)
	for _, inb := range st.Inbox {
		if inb.State == service.InboxOpen && inb.Item != 0 &&
			(inb.Kind == service.InboxBlocked || inb.Kind == service.InboxDecision || inb.Kind == service.InboxApproval) {
			blockedItems[inb.Item] = true
		}
	}
	target := cmp.Or(service.NormalizeContactKey(contactKey), contactKey)
	for _, it := range st.Items {
		if itemContactKey(it, leadByProj) != target {
			continue
		}
		switch {
		case it.NeedsOwnerAction() || blockedItems[it.ID]:
			waiting = append(waiting, it)
		case it.Status == service.Failed:
			abnormal = append(abnormal, it)
		case it.Status == service.InProgress || it.Status == service.Todo || it.Status == service.InReview:
			running = append(running, it)
		case it.Status == service.Done:
			recentDone = append(recentDone, it)
		}
	}
	sortRecent := func(list []service.Item) {
		slices.SortFunc(list, func(a, b service.Item) int {
			if c := cmp.Compare(b.UpdatedAt, a.UpdatedAt); c != 0 {
				return c
			}
			return cmp.Compare(b.ID, a.ID)
		})
	}
	sortRecent(waiting)
	sortRecent(abnormal)
	sortRecent(running)
	sortRecent(recentDone)
	if len(recentDone) > 5 {
		recentDone = recentDone[:5]
	}
	return waiting, abnormal, running, recentDone
}

func (b *boardView) contactWaitingCount(node protocol.NodeID, contactKey string) int {
	st := b.snapshot()
	var openInbox []service.InboxItem
	for _, inb := range st.Inbox {
		if inb.State == service.InboxOpen {
			openInbox = append(openInbox, inb)
		}
	}
	awaitingSummary := make(map[protocol.ProjectID]bool, len(st.Charters))
	for _, ch := range st.Charters {
		if ch.FeedbackSummaryAt > 0 && strings.TrimSpace(ch.Lead) != "" {
			awaitingSummary[ch.Project] = true
		}
	}
	var openTriage []service.TriageItem
	for _, tr := range st.TriageItems {
		if tr.Status == service.TriageOpen && awaitingSummary[tr.Project] {
			openTriage = append(openTriage, tr)
		}
	}
	counts := service.ComputeContactWaitingCounts(node, st.Items, st.Charters, nil, openInbox, openTriage)
	target := cmp.Or(service.NormalizeContactKey(contactKey), contactKey)
	return counts[target]
}

func (b *boardView) projectEngineeringSources(project protocol.ProjectID) []service.ProjectSource {
	st := b.snapshot()
	var out []service.ProjectSource
	for _, src := range st.Sources {
		if src.Project == project && src.Kind.Polled() {
			out = append(out, src)
		}
	}
	return out
}

func (b *boardView) openCharterDialog(project protocol.ProjectID) {
	if b == nil || project == (protocol.ProjectID{}) {
		return
	}
	b.mu.Lock()
	b.charterDialogSeq++
	b.charterDialogProj = project
	b.mu.Unlock()
	b.invalidate()
}

func (b *boardView) openSourcesDialog(project protocol.ProjectID) {
	if b == nil || project == (protocol.ProjectID{}) {
		return
	}
	b.mu.Lock()
	b.sourcesDialogSeq++
	b.sourcesDialogProj = project
	b.mu.Unlock()
	b.connectorAccounts(true)
	b.invalidate()
}

func (b *boardView) pendingCharterDialog() (uint64, protocol.ProjectID) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.charterDialogSeq, b.charterDialogProj
}

func (b *boardView) pendingSourcesDialog() (uint64, protocol.ProjectID) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sourcesDialogSeq, b.sourcesDialogProj
}

func callTasksModule[T any](services view.Services, ctx context.Context, action string, project protocol.ProjectID, payload any) (T, error) {
	var zero T
	if services.Prepare == nil || services.Execute == nil {
		return zero, errors.New("tasks service unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var input json.RawMessage
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return zero, err
		}
		input = raw
	} else {
		input = json.RawMessage(`{}`)
	}
	out, err := services.Execute(ctx, services.Prepare(protocol.Command{
		Kind: protocol.CallNativeModule,
		Data: &protocol.NativeModuleCall{
			Module:    "tasks",
			Scope:     protocol.NativeModuleScopeProfile,
			ProjectID: project,
			Action:    action,
			ReadOnly:  service.ReadOnlyAction(action),
			Input:     input,
		},
	}))
	if err != nil {
		return zero, err
	}
	var res protocol.NativeModuleResult
	switch v := out.Data.(type) {
	case *protocol.NativeModuleResult:
		if v != nil {
			res = *v
		}
	case protocol.NativeModuleResult:
		res = v
	default:
		return zero, errors.New("unexpected tasks module response")
	}
	var value T
	if len(res.Output) > 0 {
		if err := json.Unmarshal(res.Output, &value); err != nil {
			return zero, err
		}
	}
	return value, nil
}

func (b *boardView) applyUpdatedItem(updated service.Item) {
	if b == nil || updated.ID == 0 {
		return
	}
	b.mu.Lock()
	replaced := false
	for i := range b.state.Items {
		if b.state.Items[i].ID == updated.ID {
			b.state.Items[i] = updated
			replaced = true
			break
		}
	}
	if !replaced {
		b.state.Items = append(b.state.Items, updated)
	}
	b.rpcVersion = ""
	b.mu.Unlock()
	b.invalidate()
}

func (b *boardView) runAsyncMutation(fn func(services view.Services) error, done func(error)) {
	services := b.getServices()
	if services.Async == nil || services.Post == nil {
		err := fn(services)
		b.forceReload()
		if done != nil {
			done(err)
		}
		return
	}
	if !services.Async(func() {
		err := fn(services)
		if !services.Post(func(_ *ui.Context) {
			b.forceReload()
			if done != nil {
				done(err)
			}
		}) {
			b.forceReload()
			if done != nil {
				done(err)
			}
		}
	}) {
		if done != nil {
			done(errors.New("tasks service unavailable"))
		}
	}
}

func (b *boardView) saveCharter(ch service.Charter, expectedRev uint64, done func(error)) {
	b.runAsyncMutation(func(services view.Services) error {
		_, err := saveCharterWith(services, ch, expectedRev)
		return err
	}, done)
}

func saveCharterWith(services view.Services, ch service.Charter, expectedRev uint64) (service.Charter, error) {
	saved, err := callTasksModule[service.Charter](services, context.Background(), "charter_save", ch.Project, struct {
		service.Charter
		ExpectedRevision uint64 `json:"expected_revision"`
	}{ch, expectedRev})
	if err == nil && saved.ScheduleError != "" {
		err = errors.New(saved.ScheduleError)
	}
	return saved, err
}

func (b *boardView) saveEngineeringSource(src service.ProjectSource, expectedRev uint64, done func(error)) {
	b.runAsyncMutation(func(services view.Services) error {
		if !src.Kind.Polled() {
			return fmt.Errorf("unsupported engineering source kind %q", src.Kind)
		}
		if services.Execute != nil && services.Prepare != nil {
			_, err := callTasksModule[service.ProjectSource](services, context.Background(), "source_save", src.Project, struct {
				service.ProjectSource
				ExpectedRevision uint64 `json:"expected_revision"`
			}{src, expectedRev})
			return err
		}
		return errors.New("tasks service unavailable")
	}, done)
}

func (b *boardView) deleteEngineeringSource(project protocol.ProjectID, id string, expectedRev uint64, done func(error)) {
	b.runAsyncMutation(func(services view.Services) error {
		if services.Execute != nil && services.Prepare != nil {
			_, err := callTasksModule[json.RawMessage](services, context.Background(), "source_delete", project, map[string]any{
				"project":           project,
				"id":                id,
				"expected_revision": expectedRev,
			})
			return err
		}
		return errors.New("tasks service unavailable")
	}, done)
}

func (b *boardView) pollEngineeringSources(project protocol.ProjectID, sourceID string, done func(int, error)) {
	services := b.getServices()
	run := func() (int, error) {
		if services.Execute == nil || services.Prepare == nil {
			return 0, errors.New("tasks service unavailable")
		}
		res, err := callTasksModule[struct {
			NewOrChanged int               `json:"new_or_changed"`
			Errors       map[string]string `json:"errors,omitempty"`
		}](services, context.Background(), "source_poll_now", project, map[string]any{
			"project":   project,
			"source_id": sourceID,
		})
		if err != nil {
			return res.NewOrChanged, err
		}
		for _, msg := range res.Errors {
			if strings.TrimSpace(msg) != "" {
				return res.NewOrChanged, errors.New(msg)
			}
		}
		return res.NewOrChanged, nil
	}
	if services.Async == nil || services.Post == nil {
		n, err := run()
		b.forceReload()
		if done != nil {
			done(n, err)
		}
		return
	}
	services.Async(func() {
		n, err := run()
		services.Post(func(_ *ui.Context) {
			b.forceReload()
			if done != nil {
				done(n, err)
			}
		})
	})
}

func taskMutationProject(item service.Item) protocol.ProjectID {
	if item.ExecutionNode != (protocol.NodeID{}) && item.ExecutionNode != item.Node {
		return protocol.ProjectID{}
	}
	return item.Project
}

func (b *boardView) answerTaskQuestion(item service.Item, answer string, done func(error)) {
	b.runAsyncMutation(func(services view.Services) error {
		if services.Execute != nil && services.Prepare != nil {
			updated, err := callTasksModule[service.Item](services, context.Background(), "card_answer", taskMutationProject(item), map[string]any{
				"item":     item.ID,
				"revision": item.Revision,
				"answer":   answer,
			})
			if err == nil && updated.ID != 0 {
				b.applyUpdatedItem(updated)
			}
			return err
		}
		return errors.New("tasks service unavailable")
	}, done)
}

func (b *boardView) canWriteTasks() bool {
	b.mu.Lock()
	readOnly, services := b.readOnly, b.services
	b.mu.Unlock()
	return !readOnly && services.Execute != nil && services.Prepare != nil && (services.Connected == nil || services.Connected())
}

func (b *boardView) acceptTask(item service.Item) {
	b.submitReviewAction(item, "card_accept")
}

func (b *boardView) needsDeliveryCheck(item service.Item) bool {
	if item.Status != service.InReview {
		return false
	}
	return item.NeedsDeliveryCheck(service.AcceptanceRuleHash(b.charterFor(item.Project).AcceptanceCommands))
}

func (b *boardView) reviewActionPending(id uint64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.accepting[id]
}

// Rechecking and accepting the same revision must not race.
func (b *boardView) submitReviewAction(item service.Item, action string) {
	if !b.canWriteTasks() {
		return
	}
	b.mu.Lock()
	if b.accepting[item.ID] {
		b.mu.Unlock()
		return
	}
	if b.accepting == nil {
		b.accepting = make(map[uint64]bool)
	}
	b.accepting[item.ID] = true
	b.mu.Unlock()
	b.runAsyncMutation(func(services view.Services) error {
		updated, err := callTasksModule[service.Item](services, context.Background(), action, taskMutationProject(item), map[string]uint64{
			"item":     item.ID,
			"revision": item.Revision,
		})
		if err == nil {
			b.applyUpdatedItem(updated)
		}
		return err
	}, func(err error) {
		b.mu.Lock()
		delete(b.accepting, item.ID)
		b.mu.Unlock()
		if err != nil {
			b.postFailedToast(err.Error())
		}
	})
}

func (b *boardView) cancelTask(item service.Item, done func(error)) {
	b.runAsyncMutation(func(services view.Services) error {
		if services.Execute != nil && services.Prepare != nil {
			updated, err := callTasksModule[service.Item](services, context.Background(), "card_cancel", taskMutationProject(item), map[string]any{
				"item":     item.ID,
				"revision": item.Revision,
			})
			if err == nil && updated.ID != 0 {
				b.applyUpdatedItem(updated)
			}
			return err
		}
		return errors.New("tasks service unavailable")
	}, done)
}

func (b *boardView) promoteTriage(project protocol.ProjectID, triageID uint64, done func(error)) {
	b.runAsyncMutation(func(services view.Services) error {
		if services.Execute != nil && services.Prepare != nil {
			_, err := callTasksModule[service.Item](services, context.Background(), "triage_promote", project, map[string]any{
				"project": project,
				"id":      triageID,
			})
			return err
		}
		return errors.New("tasks service unavailable")
	}, done)
}

func (b *boardView) dismissTriage(project protocol.ProjectID, triageID uint64, done func(error)) {
	b.runAsyncMutation(func(services view.Services) error {
		if services.Execute != nil && services.Prepare != nil {
			_, err := callTasksModule[json.RawMessage](services, context.Background(), "triage_dismiss", project, map[string]any{
				"project": project,
				"id":      triageID,
			})
			return err
		}
		return errors.New("tasks service unavailable")
	}, done)
}

func (b *boardView) clearTaskRecordsLocked() {
	for _, entry := range b.records {
		if entry.cancel != nil {
			entry.cancel()
		}
	}
	clear(b.records)
}

func (b *boardView) releaseTaskDetail(id uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if entry := b.records[id]; entry != nil && entry.cancel != nil {
		entry.cancel()
	}
	delete(b.records, id)
	b.releaseArtifactsLocked(id)
}

// Several tasks can share one execution session. Keep the read until its last tab leaves.
func (b *boardView) releaseArtifactsLocked(id uint64) {
	session, ok := b.artifactSessions[id]
	if !ok {
		return
	}
	delete(b.artifactSessions, id)
	for _, other := range b.artifactSessions {
		if other == session {
			return
		}
	}
	if entry := b.artifacts[session]; entry != nil && entry.cancel != nil {
		entry.cancel()
	}
	delete(b.artifacts, session)
}

func (b *boardView) taskRecords(itemID uint64) ([]service.TaskRecord, bool) {
	if b == nil || itemID == 0 {
		return nil, false
	}
	b.mu.Lock()
	entry := b.records[itemID]
	if entry != nil {
		out, failed := entry.records, entry.failed
		b.mu.Unlock()
		return out, failed
	}
	services := b.services
	if services.Execute == nil || services.Prepare == nil || services.Async == nil || services.Post == nil {
		b.mu.Unlock()
		return nil, false
	}
	ctx, cancel := context.WithCancel(context.Background())
	entry = &taskRecordCache{cancel: cancel}
	b.records[itemID] = entry
	b.mu.Unlock()

	finish := func(records []service.TaskRecord, failed bool) bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.records[itemID] != entry || entry.loaded || entry.failed {
			return false
		}
		cancel()
		entry.cancel = nil
		entry.records, entry.loaded, entry.failed = records, !failed, failed
		return true
	}
	if !services.Async(func() {
		if ctx.Err() != nil {
			return
		}
		res, err := callTasksModule[struct {
			Records []service.TaskRecord `json:"records"`
		}](services, ctx, "board_history", protocol.ProjectID{}, map[string]any{
			"item": itemID,
		})
		if ctx.Err() != nil {
			return
		}
		if !services.Post(func(_ *ui.Context) {
			if finish(res.Records, err != nil) {
				b.invalidate()
			}
		}) && finish(nil, true) && services.Wake != nil {
			// The UI queue rejected the result. Only wake the window from this worker.
			services.Wake()
		}
	}) && finish(nil, true) {
		b.invalidate()
	}
	return nil, false
}

func (b *boardView) retryTaskRecords(itemID uint64) {
	b.mu.Lock()
	if entry := b.records[itemID]; entry == nil || !entry.failed {
		b.mu.Unlock()
		return
	}
	delete(b.records, itemID)
	b.mu.Unlock()
	b.invalidate()
}

func (b *boardView) cachedArtifactTitle(sessionID protocol.SessionID, artifactID protocol.ArtifactID) string {
	if b == nil || sessionID == (protocol.SessionID{}) || artifactID == (protocol.ArtifactID{}) {
		return ""
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	entry := b.artifacts[sessionID]
	if entry == nil {
		return ""
	}
	for _, art := range entry.items {
		if art.ID == artifactID {
			return strings.TrimSpace(art.Title)
		}
	}
	return ""
}

func decodeArtifactPage(data any) (protocol.ArtifactPage, bool) {
	switch v := data.(type) {
	case protocol.ArtifactPage:
		return v, true
	case *protocol.ArtifactPage:
		if v != nil {
			return *v, true
		}
	default:
		if raw, err := json.Marshal(data); err == nil {
			var page protocol.ArtifactPage
			if json.Unmarshal(raw, &page) == nil {
				return page, true
			}
		}
	}
	return protocol.ArtifactPage{}, false
}

func (b *boardView) taskArtifacts(item service.Item) []protocol.ArtifactSummary {
	if b == nil || item.Assignment == (protocol.SessionID{}) {
		return nil
	}
	sessionID := item.Assignment
	node, _ := b.process(item)
	b.mu.Lock()
	if b.artifacts == nil {
		b.artifacts = make(map[protocol.SessionID]*taskArtifactCache)
	}
	if b.artifactSessions[item.ID] != sessionID {
		b.releaseArtifactsLocked(item.ID)
		b.artifactSessions[item.ID] = sessionID
	}
	entry := b.artifacts[sessionID]
	if entry != nil && entry.revision == item.Revision {
		out := entry.items
		b.mu.Unlock()
		return out
	}
	var prev []protocol.ArtifactSummary
	if entry != nil {
		prev = entry.items
	}
	services := b.services
	if services.ExecuteOn == nil || services.PrepareOn == nil || services.Async == nil || services.Post == nil {
		b.mu.Unlock()
		return prev
	}
	if entry != nil && entry.cancel != nil {
		entry.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	next := &taskArtifactCache{revision: item.Revision, items: prev, cancel: cancel}
	b.artifacts[sessionID] = next
	b.mu.Unlock()

	if node == (protocol.NodeID{}) {
		node = services.Node
	}
	finish := func(items []protocol.ArtifactSummary, failed bool) bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.artifacts[sessionID] != next || next.loaded || next.failed {
			return false
		}
		if !failed {
			next.items = items
		}
		cancel()
		next.cancel = nil
		next.loaded, next.failed = !failed, failed
		return true
	}
	if !services.Async(func() {
		if ctx.Err() != nil {
			return
		}
		req, err := services.PrepareOn(node, protocol.Command{
			Kind: "list_artifacts",
			Data: &protocol.CommandListArtifactsPayload{Session: sessionID, Limit: 32},
		})
		var items []protocol.ArtifactSummary
		if err == nil {
			var out protocol.Output
			out, err = services.ExecuteOn(ctx, node, req)
			if err == nil {
				if page, ok := decodeArtifactPage(out.Data); ok {
					items = page.Items
				}
			}
		}
		if ctx.Err() != nil {
			return
		}
		if !services.Post(func(_ *ui.Context) {
			if finish(items, err != nil) {
				b.invalidate()
			}
		}) && finish(nil, true) && services.Wake != nil {
			services.Wake()
		}
	}) && finish(nil, true) {
		b.invalidate()
	}
	return prev
}

func (b *boardView) connectorAccounts(refresh bool) []connectorAccountOption {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	if !refresh && b.sourceAccountsLoaded {
		out := slices.Clone(b.sourceAccounts)
		b.mu.Unlock()
		return out
	}
	if b.sourceAccountsBusy {
		if refresh {
			b.sourceAccountsReload = true
		}
		out := slices.Clone(b.sourceAccounts)
		b.mu.Unlock()
		return out
	}
	services := b.services
	if services.Execute == nil || services.Prepare == nil || services.Async == nil || services.Post == nil {
		out := slices.Clone(b.sourceAccounts)
		b.mu.Unlock()
		return out
	}
	b.sourceAccountsBusy = true
	b.sourceAccountsReload = false
	out := slices.Clone(b.sourceAccounts)
	b.mu.Unlock()

	finish := func(accounts []connectorAccountOption, ok bool) bool {
		b.mu.Lock()
		b.sourceAccountsBusy = false
		if ok {
			b.sourceAccounts = accounts
			b.sourceAccountsLoaded = true
		}
		retry := b.sourceAccountsReload
		b.sourceAccountsReload = false
		b.mu.Unlock()
		if retry {
			b.connectorAccounts(true)
		}
		return ok
	}

	if !services.Async(func() {
		res, err := callTasksModule[struct {
			Accounts []connectorAccountOption `json:"accounts"`
		}](services, context.Background(), "source_accounts", protocol.ProjectID{}, map[string]any{})
		if !services.Post(func(_ *ui.Context) {
			if finish(res.Accounts, err == nil) {
				b.invalidate()
			}
		}) {
			if finish(res.Accounts, err == nil) && services.Wake != nil {
				services.Wake()
			}
		}
	}) {
		finish(nil, false)
	}
	return out
}
