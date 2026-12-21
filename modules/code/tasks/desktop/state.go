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
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type projectNavRow struct {
	ProjectID protocol.ProjectID
	Name      string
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
	binding           uint64 // Changes only when switching between known profile nodes.
	invalidateFn      func()
	updates           map[*ui.Context]func(boardChange)
	fillContactPrompt func(node protocol.NodeID, contactKey, text string) bool
	openContact       func(node protocol.NodeID, contactKey string) bool
	activeContactKey  string
	readOnly          bool
	accepting         map[uint64]bool
	polling           map[string]bool
	rpcVersion        string
	fetching          bool
	reloadNeeded      bool
	fetchedAt         time.Time
	pollInterval      time.Duration
	state             service.CommandCenterState
	contacts          contactTaskIndex
	intake            *intakeIndex
	router            *taskLinkRouter

	// Cached per-item activity records fetched asynchronously for task detail tabs.
	records map[uint64]*taskRecordCache

	// Cached per-session HTML artifacts fetched asynchronously for task detail tabs.
	artifacts        map[protocol.SessionID]*taskArtifactCache
	artifactSessions map[uint64]protocol.SessionID

	// Cached connector accounts for External Sources dialog.
	sourceAccounts       []connectorAccountOption
	sourcePackages       []string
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
	old := b.services
	services.Node = cmp.Or(services.Node, old.Node)
	switched := old.Node != (protocol.NodeID{}) && old.Node != services.Node
	if switched {
		b.binding++
		b.clearTaskRecordsLocked()
		for _, a := range b.artifacts {
			if a.cancel != nil {
				a.cancel()
			}
		}
		clear(b.artifacts)
		clear(b.artifactSessions)
		clear(b.accepting)
		clear(b.polling)
		b.state, b.contacts, b.intake = service.CommandCenterState{}, contactTaskIndex{}, nil
		b.rpcVersion, b.fetchedAt, b.fetching, b.reloadNeeded = "", time.Time{}, false, false
		b.sourceAccounts, b.sourcePackages = nil, nil
		b.sourceAccountsLoaded, b.sourceAccountsBusy, b.sourceAccountsReload = false, false, false
		b.activeContactKey, b.fillContactPrompt, b.openContact, b.invalidateFn = "", nil, nil, nil
		b.readOnly = false
		b.services = services
	} else if services.Snapshot != nil || services.OpenPanelTab != nil || services.Execute != nil || services.Prepare != nil {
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
		if services.Connected == nil {
			services.Connected = old.Connected
		}
		b.services = services
	} else if old.Node != services.Node {
		b.services.Node = services.Node
	}
	if inv != nil {
		b.invalidateFn = inv
	}
	accessChanged := old.Node != b.services.Node || (old.Execute == nil) != (b.services.Execute == nil) || (old.Prepare == nil) != (b.services.Prepare == nil)
	b.mu.Unlock()
	if switched {
		b.notifyProjections(boardChange{kind: "binding"})
	} else if accessChanged {
		b.notifyProjections(boardChange{kind: "access"})
	}
}

func (b *boardView) bindingID() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.binding
}

func (b *boardView) postToast(outcome kit.Outcome, msg string) {
	if b == nil || strings.TrimSpace(msg) == "" {
		return
	}
	s, binding := b.boundServices()
	if post := s.Post; post != nil {
		post(func(c *ui.Context) {
			if c != nil && binding == b.bindingID() {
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
	s, _ := b.boundServices()
	return s
}

func (b *boardView) boundServices() (view.Services, uint64) {
	if b == nil {
		return view.Services{}, 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.services, b.binding
}

type boardChange struct {
	kind string
	item uint64
}

func (b *boardView) invalidate() { b.changed(boardChange{}) }

func (b *boardView) notifyProjections(change boardChange) {
	b.mu.Lock()
	listeners := make([]func(boardChange), 0, len(b.updates))
	for _, post := range b.updates {
		listeners = append(listeners, post)
	}
	b.mu.Unlock()
	for _, post := range listeners {
		post(change)
	}
}

func (b *boardView) changed(change boardChange) {
	if b == nil {
		return
	}
	b.notifyProjections(change)
	b.refreshUI()
}

func (b *boardView) refreshUI() {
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

// Tab synchronization belongs to the service window, not the editor that
// submitted the mutation. Projections have their own independent dispatchers.
func (b *boardView) postRefresh(services view.Services, binding uint64) {
	refresh := func(*ui.Context) {
		if binding == b.bindingID() {
			b.refreshUI()
		}
	}
	if (services.Post == nil || !services.Post(refresh)) && services.Wake != nil && binding == b.bindingID() {
		services.Wake()
	}
}

func (b *boardView) forceReload() {
	if b == nil {
		return
	}
	if b.publishReload(b.bindingID(), nil) {
		b.refreshUI()
	}
}

// Publish shared state independently of the initiating window's lifetime.
// Only locked bookkeeping and per-window posts can run on a worker.
func (b *boardView) publishReload(binding uint64, rejected func() boardChange) bool {
	b.mu.Lock()
	if binding != b.binding {
		b.mu.Unlock()
		return false
	}
	b.reloadNeeded = true
	b.clearTaskRecordsLocked()
	var released boardChange
	if rejected != nil {
		released = rejected()
	}
	b.mu.Unlock()
	if released.kind != "" {
		b.notifyProjections(released)
	}
	b.notifyProjections(boardChange{})
	return true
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
	services, binding := b.services, b.binding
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
		b.fetchCommandCenterStateAsync(services, sinceVersion, binding)
		b.mu.Lock()
		st = b.state
		b.mu.Unlock()
	}
	return st
}

func (b *boardView) fetchCommandCenterStateAsync(services view.Services, sinceVersion string, binding uint64) {
	// Failed first reads and rejected jobs must respect the poll interval too.
	// Leave a concurrent explicit reload pending for the next frame.
	failed := func() {
		b.mu.Lock()
		if binding != b.binding {
			b.mu.Unlock()
			return
		}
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
			if binding != b.bindingID() {
				return nil, context.Canceled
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
		if binding != b.binding {
			b.mu.Unlock()
			return
		}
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
			b.contacts = contactTaskIndex{}
			b.intake = nil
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
		publish := func(*ui.Context) {
			if binding == b.bindingID() {
				b.invalidate()
			}
		}
		if changed && (services.Post == nil || !services.Post(publish)) && binding == b.bindingID() {
			b.notifyProjections(boardChange{})
			if services.Wake != nil {
				services.Wake()
			}
		}
		if needRefetch {
			b.fetchCommandCenterStateAsync(services, "", binding)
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

func (b *boardView) availableProjects() []projectNavRow {
	var rows []projectNavRow
	for _, proj := range b.liveCatalog().projects {
		rows = append(rows, projectNavRow{ProjectID: proj.ID, Name: strings.TrimSpace(proj.Name)})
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

func (b *boardView) applyUpdatedItem(binding uint64, updated service.Item) {
	if b == nil || updated.ID == 0 {
		return
	}
	b.mu.Lock()
	if binding != b.binding {
		b.mu.Unlock()
		return
	}
	b.state.Items = slices.Clone(b.state.Items)
	b.contacts = contactTaskIndex{}
	b.intake = nil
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
	// The mutation dispatcher publishes to all mounted windows.
}

func (b *boardView) runAsyncMutation(owner *ui.Context, fn func(services view.Services) error, done func(error)) {
	if !b.canWriteTasks() {
		if done != nil {
			done(errors.New("tasks service unavailable"))
		}
		return
	}
	b.dispatch(owner, true, fn, done, nil)
}

// A closing window may reject delivery after the mutation already ran. Only
// locked bookkeeping may run in that case, never editor callbacks or tab sync.
func (b *boardView) dispatchMutation(owner *ui.Context, fn func(view.Services) error, done func(error), rejected func() boardChange) {
	// Window-owned schedules refresh their own list, not board history or tabs.
	b.dispatch(owner, owner == nil, fn, done, rejected)
}

func (b *boardView) dispatch(owner *ui.Context, refreshBoard bool, fn func(view.Services) error, done func(error), rejected func() boardChange) {
	services, binding := b.boundServices()
	finish := func(err error) {
		if done != nil && binding == b.bindingID() {
			done(err)
		}
	}
	publish := func() {
		if refreshBoard && b.publishReload(binding, nil) {
			b.postRefresh(services, binding)
		}
	}
	if services.Async == nil || owner == nil && services.Post == nil {
		err := fn(services)
		publish()
		finish(err)
		return
	}
	if !services.Async(func() {
		if binding != b.bindingID() {
			return
		}
		err := fn(services)
		if binding != b.bindingID() {
			return
		}
		if owner != nil {
			publish()
			if done != nil {
				owner.Post(func() { finish(err) })
			}
			return
		}
		if !services.Post(func(*ui.Context) {
			if b.publishReload(binding, nil) {
				b.refreshUI()
				finish(err)
			}
		}) && b.publishReload(binding, rejected) && services.Wake != nil {
			services.Wake()
		}
	}) {
		finish(errors.New("tasks service unavailable"))
	}
}

func (b *boardView) saveDeliveryChecks(c *ui.Context, ch service.Charter, done func(error)) {
	b.runAsyncMutation(c, func(services view.Services) error {
		_, err := callTasksModule[service.Charter](services, context.Background(), "delivery_checks_save", ch.Project, struct {
			Project          protocol.ProjectID `json:"project"`
			ExpectedRevision uint64             `json:"expected_revision"`
			Commands         string             `json:"acceptance_commands"`
		}{ch.Project, ch.Revision, ch.AcceptanceCommands})
		return err
	}, done)
}

func (b *boardView) saveEngineeringSource(c *ui.Context, src service.ProjectSource, expectedRev uint64, done func(service.ProjectSource, error)) {
	var saved service.ProjectSource
	b.runAsyncMutation(c, func(services view.Services) error {
		if !src.TaskSource() {
			return fmt.Errorf("unsupported engineering source kind %q", src.Kind)
		}
		if services.Execute != nil && services.Prepare != nil {
			var err error
			saved, err = callTasksModule[service.ProjectSource](services, context.Background(), "source_save", protocol.ProjectID{}, struct {
				service.ProjectSource
				ExpectedRevision uint64 `json:"expected_revision"`
			}{src, expectedRev})
			return err
		}
		return errors.New("tasks service unavailable")
	}, func(err error) { done(saved, err) })
}

// The protocol rejects nil UUIDs. Omit project entirely for workspace sources.
func sourceInput(project protocol.ProjectID, fields map[string]any) map[string]any {
	if project != (protocol.ProjectID{}) {
		fields["project"] = project
	}
	return fields
}

func (b *boardView) deleteEngineeringSource(c *ui.Context, project protocol.ProjectID, id string, expectedRev uint64, done func(error)) {
	b.runAsyncMutation(c, func(services view.Services) error {
		if services.Execute != nil && services.Prepare != nil {
			_, err := callTasksModule[json.RawMessage](services, context.Background(), "source_delete", protocol.ProjectID{}, sourceInput(project, map[string]any{
				"id":                id,
				"expected_revision": expectedRev,
			}))
			return err
		}
		return errors.New("tasks service unavailable")
	}, done)
}

func (b *boardView) sourcePolling(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.polling[id]
}

func (b *boardView) syncSource(src service.ProjectSource) {
	if !b.canWriteTasks() {
		return
	}
	b.mu.Lock()
	if !src.Enabled || !src.Kind.Polled() || src.ID == "" || b.polling[src.ID] {
		b.mu.Unlock()
		return
	}
	if b.polling == nil {
		b.polling = make(map[string]bool)
	}
	b.polling[src.ID] = true
	binding := b.binding
	b.mu.Unlock()
	b.notifyProjections(boardChange{kind: "polling"})
	if binding != b.bindingID() {
		return
	}
	type syncResult struct {
		Polled       int               `json:"polled"`
		NewOrChanged int               `json:"new_or_changed"`
		Errors       map[string]string `json:"errors,omitempty"`
	}
	var result syncResult
	b.dispatchMutation(nil, func(services view.Services) error {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var err error
		result, err = callTasksModule[syncResult](services, ctx, "source_poll_now", src.Project, sourceInput(src.Project, map[string]any{"source_id": src.ID, "summary_only": true}))
		return err
	}, func(err error) {
		b.mu.Lock()
		delete(b.polling, src.ID)
		b.mu.Unlock()
		b.notifyProjections(boardChange{kind: "polling"})
		if post := b.getServices().Post; post != nil {
			post(func(c *ui.Context) {
				if c == nil || binding != b.bindingID() {
					return
				}
				name := feedLabel(&src)
				problem := cmp.Or(result.Errors[src.ID], result.Errors["schedule"])
				switch {
				case err != nil:
					problem = err.Error()
				case result.Polled == 0 && problem == "":
					problem = i18n.T(c, "tasks_sync_unavailable")
				}
				switch {
				case problem != "":
					kit.Toast(c, kit.Failed, i18n.T(c, "tasks_sync_failed", "source", name, "reason", problem))
				case result.NewOrChanged == 0:
					kit.Toast(c, kit.Done, i18n.T(c, "tasks_sync_current", "source", name))
				default:
					kit.Toast(c, kit.Done, i18n.T(c, "tasks_sources_polled", "source", name, "count", result.NewOrChanged))
				}
			})
		}
	}, func() boardChange {
		delete(b.polling, src.ID)
		return boardChange{kind: "polling"}
	})
}

func taskMutationProject(item service.Item) protocol.ProjectID {
	if item.ExecutionNode != (protocol.NodeID{}) && item.ExecutionNode != item.Node {
		return protocol.ProjectID{}
	}
	return item.Project
}

func (b *boardView) answerTaskQuestion(c *ui.Context, item service.Item, answer string, done func(error)) {
	binding := b.bindingID()
	b.runAsyncMutation(c, func(services view.Services) error {
		if services.Execute != nil && services.Prepare != nil {
			updated, err := callTasksModule[service.Item](services, context.Background(), "card_answer", taskMutationProject(item), map[string]any{
				"item":     item.ID,
				"revision": item.Revision,
				"answer":   answer,
			})
			if err == nil && updated.ID != 0 {
				b.applyUpdatedItem(binding, updated)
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
	binding := b.binding
	b.mu.Unlock()
	b.notifyProjections(boardChange{kind: "review", item: item.ID})
	if binding != b.bindingID() {
		return
	}
	b.dispatchMutation(nil, func(services view.Services) error {
		updated, err := callTasksModule[service.Item](services, context.Background(), action, taskMutationProject(item), map[string]uint64{
			"item":     item.ID,
			"revision": item.Revision,
		})
		if err == nil {
			b.applyUpdatedItem(binding, updated)
		}
		return err
	}, func(err error) {
		b.mu.Lock()
		delete(b.accepting, item.ID)
		b.mu.Unlock()
		b.notifyProjections(boardChange{kind: "review", item: item.ID})
		if err != nil {
			b.postFailedToast(err.Error())
		}
	}, func() boardChange {
		delete(b.accepting, item.ID)
		return boardChange{kind: "review", item: item.ID}
	})
}

func (b *boardView) cancelTask(c *ui.Context, item service.Item, done func(error)) {
	binding := b.bindingID()
	b.runAsyncMutation(c, func(services view.Services) error {
		if services.Execute != nil && services.Prepare != nil {
			updated, err := callTasksModule[service.Item](services, context.Background(), "card_cancel", taskMutationProject(item), map[string]any{
				"item":     item.ID,
				"revision": item.Revision,
			})
			if err == nil && updated.ID != 0 {
				b.applyUpdatedItem(binding, updated)
			}
			return err
		}
		return errors.New("tasks service unavailable")
	}, done)
}

func (b *boardView) dismissTriage(c *ui.Context, project protocol.ProjectID, triageID uint64, done func(error)) {
	b.runAsyncMutation(c, func(services view.Services) error {
		if services.Execute != nil && services.Prepare != nil {
			_, err := callTasksModule[json.RawMessage](services, context.Background(), "triage_dismiss", project, sourceInput(project, map[string]any{"id": triageID}))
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
	if services.Execute == nil || services.Prepare == nil || services.Async == nil {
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
		if !finish(res.Records, err != nil) {
			return
		}
		// A service window can discard an accepted post on close. Publish to
		// each mounted pane first; only tab refresh depends on that queue.
		b.notifyProjections(boardChange{kind: "history", item: itemID})
		refresh := func(*ui.Context) {
			b.mu.Lock()
			current := b.records[itemID] == entry
			b.mu.Unlock()
			if current {
				b.refreshUI()
			}
		}
		if (services.Post == nil || !services.Post(refresh)) && services.Wake != nil {
			services.Wake()
		}
	}) && finish(nil, true) {
		b.changed(boardChange{kind: "history", item: itemID})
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
	b.changed(boardChange{kind: "history", item: itemID})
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
				b.changed(boardChange{kind: "artifacts", item: item.ID})
			}
		}) && finish(nil, true) && services.Wake != nil {
			services.Wake()
		}
	}) && finish(nil, true) {
		b.changed(boardChange{kind: "artifacts", item: item.ID})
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
	services, binding := b.services, b.binding
	if services.Execute == nil || services.Prepare == nil || services.Async == nil || services.Post == nil {
		out := slices.Clone(b.sourceAccounts)
		b.mu.Unlock()
		return out
	}
	b.sourceAccountsBusy = true
	b.sourceAccountsReload = false
	out := slices.Clone(b.sourceAccounts)
	b.mu.Unlock()

	finish := func(accounts []connectorAccountOption, packages []string, ok bool) bool {
		b.mu.Lock()
		if binding != b.binding {
			b.mu.Unlock()
			return false
		}
		b.sourceAccountsBusy = false
		if ok {
			b.sourceAccounts = accounts
			b.sourcePackages = packages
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
		if binding != b.bindingID() {
			return
		}
		res, err := callTasksModule[struct {
			Accounts []connectorAccountOption `json:"accounts"`
			Packages []string                 `json:"packages"`
		}](services, context.Background(), "source_accounts", protocol.ProjectID{}, map[string]any{})
		if !services.Post(func(_ *ui.Context) {
			if finish(res.Accounts, res.Packages, err == nil) {
				b.changed(boardChange{kind: "accounts"})
			}
		}) {
			if finish(res.Accounts, res.Packages, err == nil) {
				b.notifyProjections(boardChange{kind: "accounts"})
				if services.Wake != nil {
					services.Wake()
				}
			}
		}
	}) {
		finish(nil, nil, false)
	}
	return out
}
