package desktop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	testprotocol "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestStepCRemoteHostWritesAndNilStoreGuards(t *testing.T) {
	peer := protocol.NodeID{2}
	proj := protocol.ProjectID{3}
	snap := &testprotocol.Snapshot{
		Node:     peer,
		Projects: []protocol.Project{{ID: proj, Name: "RemoteRepo"}},
	}
	workSource := assignmentParent(3, sailry, &proj)
	workSess := independentWork(t, 4, proj, workSource, "running")
	workSess.Activity.Run.Kind = "task"
	workID := protocol.NewRequestID()
	workSess.ProjectTask.Task = &workID
	var actionsCalled []string
	peerItem := service.Item{
		ID:         7,
		Revision:   2,
		Node:       peer,
		Project:    proj,
		Title:      "Run benchmark",
		Status:     service.InProgress,
		Session:    workSource.ID,
		Assignment: workSess.ID,
		WorkID:     workID,
		WorkTurn:   workSess.ProjectTask.Turn,
	}
	services := view.Services{
		Node:      peer,
		Connected: func() bool { return true },
		Snapshot:  func(id protocol.NodeID) (*testprotocol.Snapshot, bool) { return snap, id == peer },
		Prepare:   func(c protocol.Command) protocol.Request { return protocol.NewRequest(peer, c) },
		Execute: func(_ context.Context, req protocol.Request) (protocol.Output, error) {
			raw, err := json.Marshal(req.Command.Data)
			if err != nil {
				return protocol.Output{}, err
			}
			var call protocol.NativeModuleCall
			if err := json.Unmarshal(raw, &call); err != nil {
				return protocol.Output{}, err
			}
			actionsCalled = append(actionsCalled, call.Action)
			if call.Action == "board_list" {
				out, _ := json.Marshal(map[string]any{"items": []service.Item{peerItem}})
				return protocol.Output{Data: &protocol.NativeModuleResult{Output: out}}, nil
			}
			return protocol.Output{Data: &protocol.NativeModuleResult{Output: json.RawMessage(`{}`)}}, nil
		},
		Async: func(f func()) bool { f(); return true },
		Post:  func(f func(*ui.Context)) bool { f(nil); return true },
	}
	p := &workbench{
		ctx:     t.Context(),
		visible: func() bool { return true },
		active:  true,
		loaded:  true,
		board:   true,
		view:    viewBoard,
		services: services,
		store:   nil, // remote host has no local store
		data:    readCatalog(services, nil),
	}
	if !p.useNodeBoard() {
		t.Fatal("expected useNodeBoard() == true for connected peer with Prepare/Execute")
	}
	p.projectScreen()
	if p.projection.BoardReadOnly || !p.projection.CanWrite {
		t.Fatalf("remote host should be writable when loaded & connected: BoardReadOnly=%v CanWrite=%v",
			p.projection.BoardReadOnly, p.projection.CanWrite)
	}

	// Nil-store startTask guards for both PendingStart and team/role start must return an error without panicking.
	var errs []error
	p.startTask(service.Item{ID: 7, Node: peer, Project: proj, PendingStart: `{"x":1}`}, taskForm{}, func(err error) {
		errs = append(errs, err)
	})
	p.startTask(service.Item{ID: 7, Node: peer, Project: proj}, taskForm{
		Project: proj.String(),
		Owner:   "role:" + protocol.NewRoleID().String(),
	}, func(err error) {
		errs = append(errs, err)
	})
	if len(errs) != 2 || errs[0] == nil || errs[1] == nil {
		t.Fatalf("expected non-nil errors for nil-store startTask calls, got %+v", errs)
	}

	// checkTaskStop falls back to board_list RPC when store == nil && useNode == true.
	snap.Sessions = []view.Session{workSource, workSess}
	target := taskStopTarget{session: peerItem.Assignment, turn: peerItem.WorkTurn}
	if err := checkTaskStop(t.Context(), services, nil, true, peerItem, target); err != nil {
		t.Fatalf("checkTaskStop remote RPC fallback failed: %v", err)
	}
	if len(actionsCalled) != 1 || actionsCalled[0] != "board_list" {
		t.Fatalf("expected board_list RPC call, got %v", actionsCalled)
	}
}

func TestStepCReloadVsMutationAndGenInvalidation(t *testing.T) {
	node := protocol.NodeID{1}
	store := service.NewStore(t.TempDir())
	if _, err := store.Create(service.Draft{Title: "Existing", Node: node, Owner: "self"}); err != nil {
		t.Fatal(err)
	}

	var queuedAsync []func()
	var queuedPost []func(*ui.Context)
	services := view.Services{
		Node:      node,
		Connected: func() bool { return true },
		Async: func(f func()) bool {
			queuedAsync = append(queuedAsync, f)
			return true
		},
		Post: func(f func(*ui.Context)) bool {
			queuedPost = append(queuedPost, f)
			return true
		},
	}

	readCtx1, cancelReads1 := context.WithCancel(t.Context())
	p := &workbench{
		ctx:         t.Context(),
		readContext: readCtx1,
		cancelReads: cancelReads1,
		visible:     func() bool { return true },
		active:      true,
		reloading:   true, // simulate reload currently in flight
		services:    services,
		store:       store,
	}

	// Mutations must be allowed to start even while reloading is true.
	mutRan := false
	doneCalled := false
	p.runAfter(func() error {
		mutRan = true
		return nil
	}, func(err error) {
		doneCalled = true
	})
	if !p.mutating || len(queuedAsync) != 1 {
		t.Fatalf("expected mutation to queue while reloading: mutating=%v queued=%d", p.mutating, len(queuedAsync))
	}

	// close before async callback completes cancels readContext & drops stale callbacks.
	p.close()
	if readCtx1.Err() == nil {
		t.Fatal("close() did not cancel active readContext")
	}
	queuedAsync[0]()
	if !mutRan {
		t.Fatal("queued mutation worker did not run")
	}
	for _, post := range queuedPost {
		post(nil)
	}
	if p.loaded || len(p.items) != 0 || doneCalled {
		t.Fatalf("stale callback mutated closed workbench: loaded=%v items=%d doneCalled=%v", p.loaded, len(p.items), doneCalled)
	}

	// Also verify hide() cancels reads & drops stale reload UI callbacks.
	queuedAsync = nil
	queuedPost = nil
	readCtx2, cancelReads2 := context.WithCancel(t.Context())
	p2 := &workbench{
		ctx:         t.Context(),
		readContext: readCtx2,
		cancelReads: cancelReads2,
		visible:     func() bool { return true },
		active:      true,
		services:    services,
		store:       store,
	}
	p2.runAfter(nil, func(err error) {
		doneCalled = true
	})
	p2.workGen++ // simulate newer mutation superseding reload before post delivers
	p2.hide()
	if readCtx2.Err() == nil {
		t.Fatal("hide() did not cancel active readContext")
	}
	queuedAsync[0]()
	for _, post := range queuedPost {
		post(nil)
	}
	if p2.loaded || len(p2.items) != 0 || doneCalled {
		t.Fatalf("stale reload updated hidden workbench: loaded=%v items=%d doneCalled=%v", p2.loaded, len(p2.items), doneCalled)
	}
}

func TestStepCReadHostIndexAndInboxOrdering(t *testing.T) {
	local, peer := protocol.NodeID{1}, protocol.NodeID{2}
	projChartered, projUncharted := protocol.ProjectID{10}, protocol.ProjectID{11}
	leadRole := protocol.NewRoleID()
	leadBotID := "0123456789abcdef0123456789abcdef"

	liveLead := view.Session{
		ID:            protocol.SessionID{20},
		CreationOrder: 5,
		Association: &view.ConversationAssociation{
			Namespace: assistantNamespace,
			Kind:      view.ProjectLeadAssociationKind,
			ID:        "project:" + projChartered.String(),
		},
		Roles: testprotocol.RoleSnapshot{
			Execution: protocol.ConversationExecutionModel,
		},
	}
	liveLead.Activity.Title = "Alpha lead"
	setCardTestRun(t, &liveLead, "running", "approval")

	retiredLead := view.Session{
		ID:            protocol.SessionID{21},
		CreationOrder: 2,
		Association:   liveLead.Association,
		Roles:         liveLead.Roles,
	}
	setCardTestRun(t, &retiredLead, "running", "approval")

	inputWaitSess := view.Session{
		ID:            protocol.SessionID{22},
		CreationOrder: 6,
		Association: &view.ConversationAssociation{
			Namespace: assistantNamespace,
			Kind:      view.ProjectLeadAssociationKind,
			ID:        "project:" + projChartered.String(),
		},
		Roles: testprotocol.RoleSnapshot{
			Execution: protocol.ConversationExecutionModel,
		},
	}
	setCardTestRun(t, &inputWaitSess, "running", "input")

	unchartedRoleSess := view.Session{
		ID:            protocol.SessionID{23},
		CreationOrder: 1,
		Association: &view.ConversationAssociation{
			Namespace: assistantNamespace,
			Kind:      view.ProjectLeadAssociationKind,
			ID:        "project:" + projUncharted.String(),
		},
		Roles: testprotocol.RoleSnapshot{
			Execution: protocol.ConversationExecutionTeam,
			Profiles:  []protocol.RoleProfile{{ID: leadRole, Name: "Role"}},
		},
	}
	setCardTestRun(t, &unchartedRoleSess, "running", "approval")

	snap := &testprotocol.Snapshot{
		Node: peer,
		Projects: []protocol.Project{
			{ID: projUncharted, Name: "Zeta"},
			{ID: projChartered, Name: "Alpha"},
		},
		Roles:    []protocol.RoleProfile{{ID: leadRole, Name: "Arch"}},
		Sessions: []view.Session{retiredLead, liveLead, inputWaitSess, unchartedRoleSess},
	}

	idxPayload := hostCommandCenterIndex{
		Bots: []service.Bot{
			{ID: service.DefaultBotID, Name: "Sailry"},
			{ID: leadBotID, Name: "Alpha Bot"},
		},
		Charters: []service.Charter{
			{
				Project:         projChartered,
				Lead:            service.BotLead(leadBotID),
				Session:         liveLead.ID,
				RetiredSessions: []protocol.SessionID{retiredLead.ID},
			},
		},
		OpenInbox: []service.InboxItem{
			{ID: 1, Kind: service.InboxBrief, Project: projChartered, Title: "Older", State: service.InboxOpen, CreatedAt: 100},
			{ID: 5, Kind: service.InboxBlocked, Project: projUncharted, Title: "Newer", State: service.InboxOpen, CreatedAt: 200},
			{ID: 9, Kind: service.InboxDecision, Project: projUncharted, Title: "Highest ID", State: service.InboxOpen, CreatedAt: 200},
		},
	}
	rawIdx, err := json.Marshal(idxPayload)
	if err != nil {
		t.Fatal(err)
	}

	var calledNode protocol.NodeID
	var calledAction string
	base := view.Services{
		Node:      local,
		Connected: func() bool { return true },
		Snapshot:  func(id protocol.NodeID) (*testprotocol.Snapshot, bool) { return snap, id == peer },
		PrepareOn: func(n protocol.NodeID, cmd protocol.Command) (protocol.Request, error) {
			return protocol.Request{Target: n, Command: cmd}, nil
		},
		ExecuteOn: func(_ context.Context, n protocol.NodeID, req protocol.Request) (protocol.Output, error) {
			calledNode = n
			raw, _ := json.Marshal(req.Command.Data)
			var call protocol.NativeModuleCall
			_ = json.Unmarshal(raw, &call)
			calledAction = call.Action
			return protocol.Output{Data: &protocol.NativeModuleResult{Output: rawIdx}}, nil
		},
	}

	got, err := readHostIndex(t.Context(), base, peer)
	if err != nil {
		t.Fatalf("readHostIndex failed: %v", err)
	}
	if calledNode != peer || calledAction != "command_center_index" {
		t.Fatalf("expected peer command_center_index, got node=%v action=%q", calledNode, calledAction)
	}
	if len(got.Projects) != 2 || got.Projects[0].Name != "Alpha" || got.Projects[1].Name != "Zeta" {
		t.Fatalf("expected sorted chartered + uncharted projects, got %+v", got.Projects)
	}
	if !got.Projects[0].Waiting || got.Projects[0].LeadRow.Name != "Alpha Bot" {
		t.Fatalf("chartered project lead/waiting mismatch: %+v", got.Projects[0])
	}
	if got.Projects[1].Waiting || got.Projects[1].LeadRow.Name != "Sailry" {
		t.Fatalf("uncharted project fallback mismatch: %+v", got.Projects[1])
	}
	// Total inbox = 1 live approval (retired & input-wait excluded) + 3 open stored items = 4.
	if got.Inbox != 4 || len(got.Items) != 4 {
		t.Fatalf("expected 4 inbox items, got inbox=%d items=%+v", got.Inbox, got.Items)
	}
	if !got.Items[0].LiveApproval || got.Items[1].ID != 9 || got.Items[2].ID != 5 || got.Items[3].ID != 1 {
		t.Fatalf("unexpected compareInboxRows order: %+v", got.Items)
	}
}

func TestStepCRetiredLeadSessionAcrossABASwitch(t *testing.T) {
	proj := protocol.ProjectID{30}
	botA, botB := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	assoc := &view.ConversationAssociation{
		Namespace: assistantNamespace,
		Kind:      view.ProjectLeadAssociationKind,
		ID:        "project:" + proj.String(),
	}
	sessA1 := view.Session{
		ID:            protocol.SessionID{1},
		CreationOrder: 1,
		Association:   assoc,
		Roles:         testprotocol.RoleSnapshot{Execution: protocol.ConversationExecutionModel},
	}
	sessB := view.Session{
		ID:            protocol.SessionID{2},
		CreationOrder: 2,
		Association:   assoc,
		Roles:         testprotocol.RoleSnapshot{Execution: protocol.ConversationExecutionModel},
	}
	sessA2 := view.Session{
		ID:            protocol.SessionID{3},
		CreationOrder: 3,
		Association:   assoc,
		Roles:         testprotocol.RoleSnapshot{Execution: protocol.ConversationExecutionModel},
	}
	_ = botB

	// Returned to botA with bound sessA2: previous sessA1 and sessB are retired.
	charterBound := service.Charter{
		Project:              proj,
		Lead:                 service.BotLead(botA),
		Session:              sessA2.ID,
		LeadGeneration:       3,
		LeadMinCreationOrder: 2,
		RetiredSessions:      []protocol.SessionID{sessA1.ID, sessB.ID},
	}
	if isCurrentLeadSession(sessA1, charterBound) || isCurrentLeadSession(sessB, charterBound) {
		t.Fatal("retired lead sessions must not match current charter")
	}
	if !isCurrentLeadSession(sessA2, charterBound) {
		t.Fatal("new returned lead session should match bound charter")
	}

	// Unbound charter after switch back to botA also rejects pre-switch creation orders.
	charterUnbound := charterBound
	charterUnbound.Session = protocol.SessionID{}
	charterUnbound.RetiredSessions = nil
	if isCurrentLeadSession(sessA1, charterUnbound) || isCurrentLeadSession(sessB, charterUnbound) {
		t.Fatal("LeadMinCreationOrder should reject sessions created at or before switch")
	}
	if !isCurrentLeadSession(sessA2, charterUnbound) {
		t.Fatal("session created after LeadMinCreationOrder should match unbound charter")
	}
}

func TestStepCCrossHostDeepLinkAndInboxFilterReset(t *testing.T) {
	local, peer := protocol.NodeID{1}, protocol.NodeID{2}
	base := view.Services{
		Node:      local,
		Connected: func() bool { return true },
		Nodes: func() []view.NodeInfo {
			return []view.NodeInfo{{ID: local, Local: true, Connected: true}, {ID: peer, Connected: true}}
		},
		PrepareOn: func(n protocol.NodeID, c protocol.Command) (protocol.Request, error) {
			return protocol.Request{Target: n, Command: c}, nil
		},
		ExecuteOn: func(_ context.Context, _ protocol.NodeID, _ protocol.Request) (protocol.Output, error) {
			return protocol.Output{}, nil
		},
	}

	p := &workbench{
		services: base,
		hosts:    hostState{base: base},
	}
	p.setCurrentNode(local)

	dl := assistantDeepLink{
		node:    peer,
		payload: service.NoticePayload{Kind: string(service.InboxReview), Item: 42},
	}
	p.applyDeepLink(dl)
	if p.services.Node != peer || p.currentNode() != peer {
		t.Fatalf("expected applyDeepLink to switch to peer %v, got %v", peer, p.services.Node)
	}
	requeued, ok := p.takePendingDeepLink()
	if !ok || !requeued.switched || requeued.node != peer {
		t.Fatalf("expected switched pending deep link, got %+v ok=%v", requeued, ok)
	}

	// Guard against looping when host stays mismatched after switched=true.
	p.services.Node = local
	p.applyDeepLink(requeued)
	if p.hasPendingDeepLink() {
		t.Fatal("switched deep link must not re-queue indefinitely")
	}

	// normalizeInboxProjectFilter resets stale project selection after host change.
	filter := &inboxFilterState{project: protocol.ProjectID{99}.String()}
	normalizeInboxProjectFilter(filter, screen{
		AvailableProjects: []projectRow{{Key: protocol.ProjectID{1}.String(), Name: "One"}},
	})
	if filter.project != boardAllProjects {
		t.Fatalf("expected stale filter reset to %q, got %q", boardAllProjects, filter.project)
	}
}

func TestStepCDialogAndBoardLifecycleResets(t *testing.T) {
	hostA, hostB := protocol.NodeID{1}, protocol.NodeID{2}

	// botDialogState: Host change closes; PageLifetime clears busy and bumps attempt.
	bd := botDialogState{open: true, busy: true, lastHost: hostA, lastLifetime: 1, attempt: 1}
	bd.sync(screen{Host: hostA, PageLifetime: 2})
	if bd.busy || bd.attempt != 2 || !bd.open {
		t.Fatalf("botDialogState PageLifetime reset failed: %+v", bd)
	}
	bd.sync(screen{Host: hostB, PageLifetime: 2})
	if bd.open || bd.lastHost != hostB {
		t.Fatalf("botDialogState Host change did not close dialog: %+v", bd)
	}

	// charterDialogState: Host change closes; PageLifetime clears busy.
	cd := charterDialogState{open: true, busy: true, lastHost: hostA, lastLifetime: 1, attempt: 1}
	cd.syncRequest(screen{Host: hostA, PageLifetime: 2})
	if cd.busy || cd.attempt != 2 || !cd.open {
		t.Fatalf("charterDialogState PageLifetime reset failed: %+v", cd)
	}
	cd.syncRequest(screen{Host: hostB, PageLifetime: 2})
	if cd.open || cd.lastHost != hostB {
		t.Fatalf("charterDialogState Host change did not close dialog: %+v", cd)
	}

	// digestDialogState: Host change closes; PageLifetime clears busy.
	dd := digestDialogState{open: true, busy: true, lastHost: hostA, lastLifetime: 1, attempt: 1}
	dd.syncRequest(screen{Host: hostA, PageLifetime: 2})
	if dd.busy || dd.attempt != 2 || !dd.open {
		t.Fatalf("digestDialogState PageLifetime reset failed: %+v", dd)
	}
	dd.syncRequest(screen{Host: hostB, PageLifetime: 2})
	if dd.open || dd.lastHost != hostB {
		t.Fatalf("digestDialogState Host change did not close dialog: %+v", dd)
	}

	// minutesUIState: PageLifetime clears ending/busy; Host clears maps.
	ms := minutesUIState{
		pageLifetime:   1,
		lastHost:       hostA,
		endingSession:  protocol.SessionID{9},
		busyID:         4,
		initialized:    map[uint64]bool{1: true},
		selectedTodos:  map[uint64]map[uint64]bool{1: {2: true}},
		defaultProject: map[uint64]string{1: "p"},
	}
	ms.sync(screen{Host: hostA, PageLifetime: 2})
	if ms.endingSession != (protocol.SessionID{}) || ms.busyID != 0 {
		t.Fatalf("minutesUIState PageLifetime reset failed: %+v", ms)
	}
	ms.sync(screen{Host: hostB, PageLifetime: 2})
	if len(ms.initialized) != 0 || len(ms.selectedTodos) != 0 || len(ms.defaultProject) != 0 {
		t.Fatalf("minutesUIState Host reset did not clear maps: %+v", ms)
	}

	// taskBoardUI & taskDetailUI: (Node, ID) scoping and PageLifetime reset.
	tb := taskBoardUI{
		pageLifetime: 1,
		lastHost:     hostA,
		create:       taskCreateForm{open: true, busy: true, attempt: 1},
		pick:         taskOwnerPick{item: service.Item{ID: 1}, busy: true, attempt: 1},
		detail:       taskDetailUI{node: hostA, item: 1, busy: true, attempt: 1, edit: taskForm{Title: "draft"}},
	}
	tb.syncScope(screen{Host: hostA, PageLifetime: 2})
	if tb.create.busy || tb.pick.busy || tb.detail.busy {
		t.Fatalf("taskBoardUI PageLifetime did not clear busy flags: %+v", tb)
	}
	tb.syncScope(screen{Host: hostB, PageLifetime: 2})
	if tb.create.open || tb.pick.item.ID != 0 || tb.detail.item != 0 {
		t.Fatalf("taskBoardUI Host reset failed: %+v", tb)
	}

	tb.detail.bind(service.Item{ID: 1, Node: hostA, Title: "One"})
	tb.detail.editing = true
	tb.detail.bind(service.Item{ID: 1, Node: hostB, Title: "Other host task 1"})
	if tb.detail.node != hostB || tb.detail.editing {
		t.Fatalf("taskDetailUI.bind did not reset across different hosts with same item ID: %+v", tb.detail)
	}

	// Cancel on OS-native kit.Confirm delete dialog keeps bot intact without calling DeleteBot.
	cat := i18n.New(Locales)
	s := botScreen()
	var deleted []string
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderBotDialog(c, s, screenActions{
			DeleteBot: func(id string, _ uint64, done func(error)) {
				deleted = append(deleted, id)
				done(nil)
			},
		})
	}, 900, 700)
	tester.SetLocale("en")
	s.BotDialog = botDialogRequest{seq: 1, id: testBotID}
	tester.Frame()
	delBtn, ok := tester.AccessByRole(ui.RoleButton, "Delete")
	if !ok {
		t.Fatalf("missing Delete button in %q", tester.Texts())
	}
	tester.ClickAt(delBtn.Bounds.X+delBtn.Bounds.W/2, delBtn.Bounds.Y+delBtn.Bounds.H/2)
	tester.Frame()
	if !tester.HasText("Delete Bot") {
		t.Fatalf("missing OS-native Delete Bot confirmation: %q", tester.Texts())
	}
	var cancelConfirm ui.AccessInfo
	var foundCancel bool
	for _, entry := range tester.AccessAll() {
		if entry.Role == ui.RoleButton && strings.EqualFold(entry.Name, "Cancel") && entry.Bounds.X > delBtn.Bounds.X {
			cancelConfirm = entry
			foundCancel = true
		}
	}
	if !foundCancel {
		if entry, ok := tester.AccessByRole(ui.RoleButton, "Cancel"); ok {
			cancelConfirm = entry
			foundCancel = true
		}
	}
	if !foundCancel {
		t.Fatalf("missing Cancel button on delete confirmation: %q", tester.Texts())
	}
	tester.ClickAt(cancelConfirm.Bounds.X+cancelConfirm.Bounds.W/2, cancelConfirm.Bounds.Y+cancelConfirm.Bounds.H/2)
	tester.Frame()
	if len(deleted) != 0 {
		t.Fatalf("cancelling Delete Bot confirmation called DeleteBot: %v", deleted)
	}
}
