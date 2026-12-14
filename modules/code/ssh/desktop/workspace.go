package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/codecmd"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type profileRef struct {
	id       protocol.SshID
	revision uint64
}

type pendingOp struct {
	task        pendingTask
	target      *profileRef
	silentError bool
	settled     func(c *ui.Context)
	after       func(c *ui.Context, output protocol.Output)
}

type pendingTerminalClose struct {
	id        protocol.TerminalID
	selection int
}

type fileScope struct {
	browser  *sftpBrowser
	profile  protocol.SshProfile
	revision int64
}

// sshPage owns the live pure-Go SSH workspace UI state for one shown instance.
// All fields are read and written on the window's UI thread; background I/O
// dispatches state updates via post().
type sshPage struct {
	ctx       context.Context
	cancel    context.CancelFunc
	services  view.Services
	drafts    *requestDrafts
	views     *resourceViews
	transfers transferClient
	sidebar   *sshSidebar
	vis       *view.Visibility
	shown     bool

	connected     bool
	loaded        bool
	moduleMissing bool
	profiles      []protocol.SshProfile
	projects      []protocol.Project
	worktrees     []protocol.Worktree

	selected          protocol.SshID
	fileProfile       protocol.SshID
	openGen           uint64
	opening           bool
	terminals         []protocol.TerminalInfo
	activeTerminal    protocol.TerminalID
	home              bool
	terminalSelection int
	terminalClose     *pendingTerminalClose
	closingTerminals  map[protocol.TerminalID]bool
	ended             map[protocol.TerminalID]bool
	dismissed         map[protocol.TerminalID]bool

	browsers   map[protocol.SshID]*sftpBrowser
	sftpOpen   bool
	splitTop   float32
	lastSplitH float32
	pending    *pendingOp
	outcome    *protocol.SshOutcome
	target     *profileRef
	resume     bool
	toastSeq   uint64
	lastLaunch any

	refreshRevision int
	refreshing      bool
	refreshAgain    bool

	editor                   *connectionEditor
	importDlg                *sshImportDialog
	scanSSH                  func() (sshScanResult, error)
	importHintDismissedLocal bool
	confirmation             *confirmationDialog
	fileEdit                 *fileEditDialog
	transfer                 *transferDialogState
	commandOpen              bool
	commandText              string

	jobs              []transferSnapshot
	transfersObserved bool
}

func newSSHPage(parent context.Context, services view.Services, store *transferStore, sidebar *sshSidebar) *sshPage {
	ctx, cancel := context.WithCancel(parent)
	connected := true
	if services.Connected != nil {
		connected = services.Connected()
	}
	p := &sshPage{
		ctx:              ctx,
		cancel:           cancel,
		services:         services,
		drafts:           newRequestDrafts(services),
		views:            newResourceViews(services),
		transfers:        newTransferClient(parent, store, services),
		sidebar:          sidebar,
		vis:              view.NewVisibility(),
		shown:            true,
		connected:        connected,
		closingTerminals: map[protocol.TerminalID]bool{},
		ended:            map[protocol.TerminalID]bool{},
		dismissed:        map[protocol.TerminalID]bool{},
		browsers:         map[protocol.SshID]*sftpBrowser{},
	}
	p.vis.Set(ctx, true)
	p.startWatchers()
	return p
}

// The current window supplies embedded terminals only when the product
// registered a terminal runtime. Standalone SSH retains file browsing.
func (p *sshPage) hasTerminal() bool { return p.services.MountTerminal != nil }

func (p *sshPage) setVisible(shown bool) {
	p.shown = shown
	p.vis.Set(p.ctx, shown)
	if !shown {
		p.views.releaseMounted()
	}
}

func (p *sshPage) close() {
	p.shown = false
	p.vis.Set(p.ctx, false)
	p.cancel()
	if p.editor != nil {
		p.editor.clearSecrets()
		p.editor = nil
	}
	for _, b := range p.browsers {
		b.close()
	}
	p.browsers = nil
	p.views.release()
}

func (p *sshPage) post(fn func(c *ui.Context)) {
	if p.ctx.Err() != nil || p.services.Post == nil {
		return
	}
	p.services.Post(func(c *ui.Context) {
		if p.ctx.Err() == nil {
			fn(c)
		}
	})
}

func (p *sshPage) goAsync(fn func()) {
	if p.ctx.Err() != nil {
		return
	}
	if p.services.Async != nil {
		p.services.Async(fn)
		return
	}
	go fn()
}

func (p *sshPage) startWatchers() {
	if p.services.Next != nil {
		p.goAsync(func() {
			seen := ""
			for p.ctx.Err() == nil {
				change, err := p.vis.NextChange(p.ctx, p.services, seen)
				if err != nil {
					if p.ctx.Err() != nil {
						return
					}
					timer := time.NewTimer(500 * time.Millisecond)
					select {
					case <-p.ctx.Done():
						timer.Stop()
						return
					case <-timer.C:
					}
					continue
				}
				seen = change.Cursor
				p.post(func(c *ui.Context) {
					p.connected = change.Connected
					if change.Connected {
						p.refresh(c)
					}
				})
			}
		})
	}
	if p.transfers.store != nil {
		p.goAsync(func() {
			var seen uint64
			for {
				cursor, list, err := p.transfers.store.waitChange(p.ctx, seen)
				if err != nil {
					return
				}
				seen = cursor
				p.post(func(c *ui.Context) {
					p.onTransfersChanged(c, list)
				})
			}
		})
	}
}

func (p *sshPage) toast(c *ui.Context, id, kind, message string) {
	if c == nil || message == "" {
		return
	}
	c.AddToast(ui.Toast{
		ID:      fmt.Sprintf("ssh/%p/%s", p, id),
		Title:   message,
		Type:    kind,
		Timeout: kit.ToastDuration(c),
	})
}

func (p *sshPage) reportFault(c *ui.Context, fault *protocol.Fault, key string) {
	if key == "" {
		key = failureKey(fault)
	}
	label := i18n.T(c, key)
	if label == key {
		label = i18n.T(c, "ssh_failed")
	}
	detail := ""
	if fault != nil {
		detail = strings.TrimSpace(fault.Message)
	}
	message := label
	if detail != "" && detail != label {
		message = label + ": " + detail
	}
	p.toastSeq++
	p.toast(c, fmt.Sprintf("error-%d", p.toastSeq), "error", message)
}

func (p *sshPage) reportError(c *ui.Context, err error, key string) {
	if err == nil {
		p.reportFault(c, nil, key)
		return
	}
	p.reportFault(c, sshTransferFault(err), key)
}

func (p *sshPage) locked() bool {
	return !p.connected || p.moduleMissing || p.pending != nil
}

func (p *sshPage) connectionLocked(profile protocol.SshProfile) bool {
	if !p.connected {
		return true
	}
	if p.pending == nil {
		return false
	}
	return !(p.pending.target != nil && p.pending.target.id == profile.ID &&
		(p.pending.task.commandKind() == "open_ssh_terminal" || (!p.hasTerminal() && p.resume && p.pending.task.commandKind() == "check_ssh")) &&
		p.pending.task.isUnknown() && !p.pending.task.isRunning())
}

func (p *sshPage) findProfile(id protocol.SshID) (protocol.SshProfile, bool) {
	for _, prof := range p.profiles {
		if prof.ID == id {
			return prof, true
		}
	}
	return protocol.SshProfile{}, false
}

func (p *sshPage) selectedProfile() (protocol.SshProfile, bool) {
	return p.findProfile(p.selected)
}

func (p *sshPage) activeTerminalInfo() (protocol.TerminalInfo, bool) {
	if p.home || p.activeTerminal == (protocol.TerminalID{}) {
		return protocol.TerminalInfo{}, false
	}
	for _, info := range p.terminals {
		if info.ID == p.activeTerminal {
			return info, true
		}
	}
	return protocol.TerminalInfo{}, false
}

func (p *sshPage) activeProfile() (protocol.SshProfile, bool) {
	if !p.hasTerminal() {
		return p.findProfile(p.fileProfile)
	}
	info, ok := p.activeTerminalInfo()
	if !ok || info.Ssh == nil {
		return protocol.SshProfile{}, false
	}
	return p.findProfile(*info.Ssh)
}

func (p *sshPage) activeBrowser() *sftpBrowser {
	prof, ok := p.activeProfile()
	if !ok {
		return nil
	}
	return p.browsers[prof.ID]
}

func (p *sshPage) connectedProfileSet() map[protocol.SshID]bool {
	set := make(map[protocol.SshID]bool, len(p.terminals))
	if !p.hasTerminal() {
		for id := range p.browsers {
			set[id] = true
		}
		return set
	}
	for _, info := range p.terminals {
		if info.Status.Kind == "running" && info.Ssh != nil {
			set[*info.Ssh] = true
		}
	}
	return set
}

func (p *sshPage) onTransfersChanged(c *ui.Context, list []transferSnapshot) {
	prev := p.jobs
	p.jobs = list
	if !p.transfersObserved {
		p.transfersObserved = true
		return
	}
	for _, job := range p.jobs {
		var old *transferSnapshot
		for i := range prev {
			if prev[i].ID == job.ID {
				old = &prev[i]
				break
			}
		}
		if old != nil && old.Stage == job.Stage && reflect.DeepEqual(old.Error, job.Error) {
			continue
		}
		if job.Stage == "cancelled" {
			p.toast(c, "transfer-"+job.ID.String(), "info", i18n.T(c, "ssh_cancelled"))
		} else if job.Error != nil || job.Stage == "uncertain" {
			key := "ssh_files_action_failed"
			if job.Stage == "uncertain" {
				key = "ssh_files_uncertain"
			}
			msg := ""
			if job.Error != nil && job.Error.Message != "" {
				if localized := i18n.T(c, job.Error.Message); localized != job.Error.Message {
					msg = localized
				}
			}
			if msg == "" {
				msg = i18n.T(c, key)
			}
			p.toast(c, "transfer-"+job.ID.String(), "error", msg)
		}
		if job.Stage == sshTransferDone {
			p.toast(c, "transfer-"+job.ID.String(), "info", i18n.T(c, "ssh_transfer_done"))
			if b := p.browsers[job.Profile]; b != nil {
				p.loadBrowser(b, b.path, false)
			}
		}
		if old == nil && (job.Stage == sshTransferPreparing || job.Stage == sshTransferTransferring) {
			p.sftpOpen = true
		}
	}
}

func (p *sshPage) readCommand(ctx context.Context, cmd protocol.Command) (protocol.Output, error) {
	req := p.services.Prepare(cmd)
	if req.ID == (protocol.RequestID{}) {
		return protocol.Output{}, sshTransferKey("SSH workspace is closed")
	}
	return p.services.Execute(ctx, req)
}

func (p *sshPage) refresh(c *ui.Context) {
	p.refreshRevision++
	p.refreshAgain = true
	if p.refreshing {
		return
	}
	p.refreshing = true
	p.runNextRefresh()
}

func (p *sshPage) runNextRefresh() {
	rev := p.refreshRevision
	p.refreshAgain = false
	known := slices.Clone(p.terminals)
	initialLoad := !p.loaded
	selected := p.selected
	activeTerm := p.activeTerminal
	termIdx := slices.IndexFunc(known, func(info protocol.TerminalInfo) bool { return info.ID == activeTerm })

	p.goAsync(func() {
		out, err := p.readCommand(p.ctx, protocol.Command{Kind: "list_ssh"})
		if err != nil {
			code := sshTransferFault(err).Code
			p.post(func(c *ui.Context) {
				if code == protocol.ErrorCodeNotConfigured {
					if rev == p.refreshRevision {
						p.loaded = true
						p.moduleMissing = true
					}
				} else {
					p.reportError(c, err, "")
				}
				p.finishRefreshCycle()
			})
			return
		}
		profiles, _ := protocol.DataAs[[]protocol.SshProfile](out.Data)
		nextSelected := selected
		if nextSelected == (protocol.SshID{}) && len(profiles) > 0 {
			nextSelected = profiles[0].ID
		}
		termMap := map[protocol.TerminalID]protocol.TerminalInfo{}
		if p.hasTerminal() {
			profSet := map[protocol.SshID]bool{}
			for _, prof := range profiles {
				profSet[prof.ID] = true
			}
			ids := map[protocol.SshID]bool{}
			if initialLoad {
				for _, prof := range profiles {
					ids[prof.ID] = true
				}
			} else {
				for _, info := range known {
					if info.Ssh != nil && profSet[*info.Ssh] {
						ids[*info.Ssh] = true
					}
				}
				if nextSelected != (protocol.SshID{}) && profSet[nextSelected] {
					ids[nextSelected] = true
				}
			}
			for id := range ids {
				cmd, cErr := dataCommand("list_ssh_terminals", map[string]any{"profile": id})
				if cErr != nil {
					continue
				}
				tOut, tErr := p.readCommand(p.ctx, cmd)
				if tErr == nil && tOut.Kind == "terminals" {
					if list, ok := protocol.DataAs[[]protocol.TerminalInfo](tOut.Data); ok {
						for _, info := range list {
							termMap[info.ID] = info
						}
					}
				}
			}
			for _, prev := range known {
				if _, ok := termMap[prev.ID]; ok {
					continue
				}
				inspected := p.inspectTerminalSync(prev)
				if inspected != nil && inspected.Status.Kind != "closed" {
					termMap[inspected.ID] = *inspected
				}
			}
		}
		var projects []protocol.Project
		var worktrees []protocol.Worktree
		if catOut, catErr := p.readCommand(p.ctx, protocol.Command{Kind: "read_project_catalog"}); catErr == nil && catOut.Kind == "project_catalog" {
			if cat, ok := protocol.DataAs[protocol.ProjectsCatalog](catOut.Data); ok {
				projects, worktrees = cat.Projects, cat.Worktrees
			}
		}

		p.post(func(c *ui.Context) {
			if rev == p.refreshRevision {
				p.applyInventory(c, known, termIdx, profiles, nextSelected, termMap, projects, worktrees)
			}
			p.finishRefreshCycle()
		})
	})
}

func (p *sshPage) finishRefreshCycle() {
	if p.refreshAgain && p.shown && p.ctx.Err() == nil {
		p.runNextRefresh()
		return
	}
	p.refreshing = false
}

func (p *sshPage) inspectTerminalSync(previous protocol.TerminalInfo) *protocol.TerminalInfo {
	cmd, err := dataCommand("inspect_terminal", map[string]any{"terminal": previous.ID})
	if err != nil {
		return &previous
	}
	out, err := p.readCommand(p.ctx, cmd)
	if err != nil {
		if sshTransferFault(err).Code == protocol.ErrorCodeNotFound {
			return nil
		}
		return &previous
	}
	if out.Kind == "terminal_snapshot" {
		var snap struct {
			Info protocol.TerminalInfo `json:"info"`
		}
		if body, mErr := json.Marshal(out.Data); mErr == nil && json.Unmarshal(body, &snap) == nil {
			info := snap.Info
			return &info
		}
	}
	return &previous
}

func (p *sshPage) applyInventory(
	c *ui.Context,
	known []protocol.TerminalInfo,
	terminalIndex int,
	profiles []protocol.SshProfile,
	selected protocol.SshID,
	termMap map[protocol.TerminalID]protocol.TerminalInfo,
	projects []protocol.Project,
	worktrees []protocol.Worktree,
) {
	p.moduleMissing = false
	p.projects = projects
	p.worktrees = worktrees
	if p.transfer != nil && p.transfer.worktree != (protocol.WorktreeID{}) {
		if !slices.ContainsFunc(worktrees, func(t protocol.Worktree) bool { return t.Project != nil && t.ID == p.transfer.worktree }) {
			p.transfer.worktree = protocol.WorktreeID{}
		}
	}
	for _, k := range known {
		if _, exists := termMap[k.ID]; !exists && !p.closingTerminals[k.ID] {
			p.views.releaseTerminal(k.ID)
		}
	}
	profIDs := map[protocol.SshID]bool{}
	for _, prof := range profiles {
		profIDs[prof.ID] = true
	}
	for _, prof := range p.profiles {
		if !profIDs[prof.ID] {
			p.sidebar.removeProfile(prof.ID)
		}
	}
	openProfs := map[protocol.SshID]bool{}
	for _, info := range termMap {
		if info.Ssh != nil {
			openProfs[*info.Ssh] = true
		}
	}
	if !p.hasTerminal() {
		for _, prof := range profiles {
			if b := p.browsers[prof.ID]; b != nil && b.profile.Revision == prof.Revision {
				openProfs[prof.ID] = true
			}
		}
	}
	for id := range p.browsers {
		if !profIDs[id] || !openProfs[id] {
			p.releaseBrowser(id)
		}
	}
	p.profiles = profiles
	// A refresh can finish while a double-click is looking up terminals.
	// Keep the newer selection unless that profile is no longer available.
	if !profIDs[p.selected] {
		p.selected = selected
	}

	// If connection editor is open on an existing profile whose revision updated (e.g. via trust), keep revision aligned.
	if p.editor != nil && p.editor.original.Revision > 0 {
		if latest, ok := p.findProfile(p.editor.original.ID); ok && latest.Revision > p.editor.original.Revision {
			p.editor.original.Revision = latest.Revision
			p.editor.original.HostKey = latest.HostKey
		}
	}

	p.loaded = true
	if !p.hasTerminal() {
		return
	}
	// Keep existing terminal order stable, appending any new terminals.
	var nextTerms []protocol.TerminalInfo
	added := map[protocol.TerminalID]bool{}
	for _, k := range known {
		if info, ok := termMap[k.ID]; ok && info.Status.Kind != "closed" && !p.closingTerminals[info.ID] {
			nextTerms = append(nextTerms, info)
			added[info.ID] = true
		}
	}
	var extra []protocol.TerminalInfo
	for _, info := range termMap {
		if !added[info.ID] && info.Status.Kind != "closed" && !p.closingTerminals[info.ID] {
			extra = append(extra, info)
		}
	}
	slices.SortFunc(extra, func(a, b protocol.TerminalInfo) int {
		return strings.Compare(a.ID.String(), b.ID.String())
	})
	p.terminals = append(nextTerms, extra...)

	for id := range p.ended {
		if _, exists := termMap[id]; !exists {
			delete(p.ended, id)
		}
	}
	for id := range p.dismissed {
		if _, exists := termMap[id]; !exists {
			delete(p.dismissed, id)
		}
	}
	for id := range p.closingTerminals {
		if _, exists := termMap[id]; !exists {
			delete(p.closingTerminals, id)
		}
	}

	if !slices.ContainsFunc(p.terminals, func(info protocol.TerminalInfo) bool { return info.ID == p.activeTerminal }) {
		if len(p.terminals) == 0 {
			p.activeTerminal = protocol.TerminalID{}
			p.sftpOpen = false
		} else {
			idx := min(max(terminalIndex, 0), len(p.terminals)-1)
			p.activeTerminal = p.terminals[idx].ID
		}
	}
	if p.activeTerminal != (protocol.TerminalID{}) {
		p.selectTerminal(p.activeTerminal, false)
	}
	p.focusSuccessor()
	p.endExited(c)
}

func (p *sshPage) endExited(c *ui.Context) {
	for _, info := range p.terminals {
		kind := info.Status.Kind
		if (kind != "exited" && kind != "failed") || p.ended[info.ID] {
			continue
		}
		p.ended[info.ID] = true
		if kind == "failed" {
			p.toast(c, "exit-"+info.ID.String(), "error", i18n.T(c, "ssh_terminal_ended"))
		} else {
			var exited struct {
				Code uint32 `json:"code"`
			}
			if body, mErr := json.Marshal(info.Status.Data); mErr == nil && json.Unmarshal(body, &exited) == nil && exited.Code != 0 {
				p.toast(c, "exit-"+info.ID.String(), "error", i18n.T(c, "ssh_terminal_exited", "code", exited.Code))
			}
		}
	}
	p.closeEnded(c)
}

func (p *sshPage) closeEnded(c *ui.Context) {
	if p.locked() || p.hostKeyRequired() != nil {
		return
	}
	for _, info := range p.terminals {
		if p.ended[info.ID] && !p.dismissed[info.ID] && !p.closingTerminals[info.ID] {
			p.dismissed[info.ID] = true
			p.closeTerminal(c, info.ID)
			return
		}
	}
}

func (p *sshPage) executeTask(
	c *ui.Context,
	task pendingTask,
	target *profileRef,
	silentError bool,
	settled func(c *ui.Context),
	after func(c *ui.Context, output protocol.Output),
) {
	if p.locked() {
		task.release()
		return
	}
	p.pending = &pendingOp{task: task, target: target, silentError: silentError, settled: settled, after: after}
	if !(p.commandOpen && p.outcome != nil && p.outcome.Kind == "completed") {
		p.outcome = nil
	}
	p.target = target
	p.goAsync(func() {
		task.start(p.ctx, func() {
			p.post(func(*ui.Context) {})
		})
		p.post(func(c *ui.Context) {
			if task.isUnknown() {
				f := task.uncertaintyFault()
				if f == nil {
					f = &protocol.Fault{Code: protocol.ErrorCodeOutcomeUnknown}
				}
				p.reportFault(c, f, "")
			}
			p.finishPending(c)
		})
	})
}

func (p *sshPage) executeCommand(
	c *ui.Context,
	cmd protocol.Command,
	target *profileRef,
	silentError bool,
	after func(c *ui.Context, output protocol.Output),
) {
	if p.locked() {
		return
	}
	req, err := newSSHRequest(p.drafts, cmd)
	if err != nil {
		if !silentError {
			p.reportError(c, err, "")
		}
		return
	}
	p.executeTask(c, req, target, silentError, nil, after)
}

func (p *sshPage) finishPending(c *ui.Context) {
	op := p.pending
	if op == nil || !op.task.isDone() {
		return
	}
	p.pending = nil
	op.task.release()
	if op.settled != nil {
		op.settled(c)
	}
	if fault := op.task.resultError(); fault != nil {
		if !op.silentError {
			p.reportFault(c, fault, "")
		}
		return
	}
	outPtr := op.task.resultOutput()
	if outPtr == nil {
		return
	}
	output := *outPtr
	if outcome, ok := decodeSshOutcome(output); ok {
		p.outcome = &outcome
		switch outcome.Kind {
		case "connected":
			// Opening files already shows the connection. A toast would cover its path editor.
			if p.hasTerminal() || !p.resume {
				p.toast(c, "success", "info", i18n.T(c, "ssh_connected"))
			}
		case "transferred":
			if payload, ok := protocol.DataAs[protocol.SshOutcomeTransferredPayload](outcome.Data); ok {
				p.toast(c, "success", "info", i18n.T(c, "ssh_transferred", "size", payload.Bytes))
			}
		case "terminal":
			if info, ok := protocol.DataAs[protocol.TerminalInfo](outcome.Data); ok {
				if !slices.ContainsFunc(p.terminals, func(t protocol.TerminalInfo) bool { return t.ID == info.ID }) {
					p.terminals = append(p.terminals, info)
				}
				p.selectTerminal(info.ID, true)
				p.refresh(c)
			}
		case "host_key_required":
			p.target = op.target
		case "completed":
			if completed, ok := protocol.DataAs[protocol.SshOutcomeCompletedPayload](outcome.Data); ok {
				kind := "info"
				if completed.ExitCode != 0 {
					kind = "error"
				}
				p.toast(c, "command-result", kind, i18n.T(c, "ssh_command_exited", "code", completed.ExitCode))
			}
		}
	}
	switch output.Kind {
	case "ssh_profile", "ssh_profiles", "terminal":
		p.refresh(c)
	}
	if op.after != nil {
		op.after(c, output)
	}
}

func (p *sshPage) inspectPending(c *ui.Context) {
	op := p.pending
	if op == nil {
		return
	}
	p.goAsync(func() {
		op.task.check(p.ctx, func() {
			p.post(func(*ui.Context) {})
		})
		p.post(func(c *ui.Context) {
			if op.task.isUnknown() {
				f := op.task.uncertaintyFault()
				if f == nil {
					f = &protocol.Fault{Code: protocol.ErrorCodeOutcomeUnknown}
				}
				p.reportFault(c, f, "")
			}
			p.finishPending(c)
		})
	})
}

func (p *sshPage) cancelPending() {
	op := p.pending
	if op == nil {
		return
	}
	unknown := op.task.isUnknown()
	p.goAsync(func() {
		op.task.cancel(p.ctx)
		if unknown {
			op.task.check(p.ctx, func() {
				p.post(func(*ui.Context) {})
			})
			p.post(func(c *ui.Context) {
				if p.pending != op {
					return
				}
				if op.task.isUnknown() && !op.task.isRunning() {
					op.task.dismiss()
					op.silentError = true
				}
				p.finishPending(c)
			})
		}
	})
}

func (p *sshPage) dismissPending(c *ui.Context) {
	op := p.pending
	if op == nil || !op.task.isUnknown() || op.task.isRunning() {
		return
	}
	op.task.dismiss()
	op.silentError = true
	p.finishPending(c)
}

func (p *sshPage) openProfile(c *ui.Context, id protocol.SshID) {
	profile, ok := p.findProfile(id)
	if !ok {
		return
	}
	if !p.connected {
		p.reportFault(c, &protocol.Fault{Code: protocol.ErrorCodeUnavailable}, "ssh_unavailable")
		return
	}
	if p.connectionLocked(profile) {
		p.reportFault(c, &protocol.Fault{Code: protocol.ErrorCodeBusy}, "ssh_busy")
		return
	}
	// Reopening an unconfirmed connection checks its original request first.
	if p.pending != nil {
		p.inspectPending(c)
		return
	}
	p.selected = profile.ID
	if !p.hasTerminal() {
		p.checkConnection(c, profile, true)
		return
	}
	p.openGen++
	p.opening = true
	gen := p.openGen
	p.resume = true
	launchVal := p.lastLaunch
	if p.services.TerminalLaunch != nil && c != nil {
		launchVal = p.services.TerminalLaunch(c)
		p.lastLaunch = launchVal
	}
	p.goAsync(func() {
		listCmd, cErr := dataCommand("list_ssh_terminals", map[string]any{"profile": profile.ID})
		var out protocol.Output
		var err error
		if cErr != nil {
			err = cErr
		} else {
			out, err = p.readCommand(p.ctx, listCmd)
		}
		p.post(func(c *ui.Context) {
			if gen != p.openGen {
				return
			}
			p.opening = false
			if p.selected != profile.ID || p.locked() {
				return
			}
			if _, exists := p.findProfile(profile.ID); !exists {
				return
			}
			if err != nil {
				p.reportError(c, err, "")
				return
			}
			if out.Kind == "terminals" {
				if list, ok := protocol.DataAs[[]protocol.TerminalInfo](out.Data); ok {
					for _, info := range list {
						if !slices.ContainsFunc(p.terminals, func(t protocol.TerminalInfo) bool { return t.ID == info.ID }) && info.Status.Kind != "closed" {
							p.terminals = append(p.terminals, info)
						}
					}
					for _, info := range list {
						if info.Status.Kind == "running" {
							p.selectTerminal(info.ID, true)
							return
						}
					}
				}
			}
			prevHome, prevTerm := p.home, p.activeTerminal
			p.home = true
			p.terminalSelection++
			p.terminalClose = nil

			cmd, cmdErr := sshModuleCommand("open_ssh_terminal", false, map[string]any{
				"profile":           profile.ID,
				"expected_revision": profile.Revision,
				"launch":            launchVal,
			})
			if cmdErr != nil {
				p.reportError(c, cmdErr, "")
				return
			}
			ref := &profileRef{id: profile.ID, revision: profile.Revision}
			req, reqErr := newSSHRequest(p.drafts, cmd)
			if reqErr != nil {
				p.reportError(c, reqErr, "")
				return
			}
			p.executeTask(c, req, ref, false, func(c *ui.Context) {
				if req.resultOutput() == nil && prevTerm != (protocol.TerminalID{}) &&
					slices.ContainsFunc(p.terminals, func(t protocol.TerminalInfo) bool { return t.ID == prevTerm }) {
					p.home = prevHome
					p.activeTerminal = prevTerm
				}
			}, nil)
		})
	})
}

func (p *sshPage) selectTerminal(id protocol.TerminalID, focus bool) {
	idx := slices.IndexFunc(p.terminals, func(info protocol.TerminalInfo) bool { return info.ID == id })
	if idx < 0 {
		return
	}
	info := p.terminals[idx]
	if focus {
		p.home = false
	}
	p.activeTerminal = id
	if !p.commandOpen && info.Ssh != nil && (focus || !p.opening) {
		p.selected = *info.Ssh
	}
	if info.Ssh != nil {
		if prof, ok := p.findProfile(*info.Ssh); ok {
			p.ensureBrowser(prof)
		}
	}
	if focus {
		p.terminalSelection++
		p.terminalClose = nil
		if p.shown {
			p.views.focus(id)
		}
	}
}

func (p *sshPage) ensureBrowser(prof protocol.SshProfile) {
	b := p.browsers[prof.ID]
	if b == nil || !reflect.DeepEqual(b.profile, prof) {
		if b != nil {
			b.close()
		}
		b = newSFTPBrowser(prof)
		p.browsers[prof.ID] = b
		p.loadBrowser(b, ".", false)
	}
}

func (p *sshPage) releaseBrowser(id protocol.SshID) {
	if b := p.browsers[id]; b != nil {
		b.close()
		delete(p.browsers, id)
		p.views.releaseConversation(id)
	}
	if p.fileProfile == id {
		p.fileProfile = protocol.SshID{}
	}
}

func (p *sshPage) focusSuccessor() {
	closeState := p.terminalClose
	if closeState == nil {
		return
	}
	if closeState.selection != p.terminalSelection {
		p.terminalClose = nil
		return
	}
	if slices.ContainsFunc(p.terminals, func(info protocol.TerminalInfo) bool { return info.ID == closeState.id }) {
		return
	}
	p.terminalClose = nil
	if p.activeTerminal != (protocol.TerminalID{}) {
		p.selectTerminal(p.activeTerminal, true)
	}
}

func (p *sshPage) closeTerminal(c *ui.Context, id protocol.TerminalID) {
	if id == (protocol.TerminalID{}) || p.closingTerminals[id] {
		return
	}
	prevTerminals := slices.Clone(p.terminals)
	prevActive, prevHome := p.activeTerminal, p.home
	active := !p.home && p.activeTerminal == id
	selection := p.terminalSelection
	index := slices.IndexFunc(p.terminals, func(info protocol.TerminalInfo) bool { return info.ID == id })

	// Optimistically remove the tab so a closed or already-ended terminal never lingers.
	p.closingTerminals[id] = true
	p.terminals = slices.DeleteFunc(p.terminals, func(info protocol.TerminalInfo) bool { return info.ID == id })
	if p.activeTerminal == id {
		if len(p.terminals) == 0 {
			p.activeTerminal = protocol.TerminalID{}
			p.sftpOpen = false
		} else {
			nextIdx := min(max(index, 0), len(p.terminals)-1)
			p.activeTerminal = p.terminals[nextIdx].ID
			p.selectTerminal(p.activeTerminal, active)
		}
	}
	p.views.releaseTerminal(id)

	cmd, err := dataCommand("close_ssh_terminal", map[string]any{"terminal": id})
	var req *sshRequest
	if err == nil {
		req, err = newSSHRequest(p.drafts, cmd)
	}
	if err != nil {
		delete(p.closingTerminals, id)
		p.terminals = prevTerminals
		p.activeTerminal = prevActive
		p.home = prevHome
		p.reportError(c, err, "")
		return
	}
	// Run close_ssh_terminal independently of p.pending so closing a tab is never
	// blocked by an unrelated pending or unconfirmed SSH operation.
	p.goAsync(func() {
		defer p.drafts.forgetNative(req.id)
		_, fault, callErr := p.drafts.completeNative(p.ctx, req.id)
		p.post(func(c *ui.Context) {
			delete(p.closingTerminals, id)
			if callErr != nil {
				fault = &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: callErr.Error()}
			}
			if fault != nil {
				msg := strings.ToLower(fault.Message)
				alreadyGone := fault.Code == protocol.ErrorCodeNotFound ||
					strings.Contains(msg, "not running") ||
					strings.Contains(msg, "not found") ||
					strings.Contains(msg, "closed")
				if !alreadyGone {
					p.terminals = prevTerminals
					p.activeTerminal = prevActive
					p.home = prevHome
					p.reportFault(c, fault, "")
					return
				}
			}
			if active && selection == p.terminalSelection {
				p.terminalClose = &pendingTerminalClose{id: id, selection: selection}
				p.focusSuccessor()
			}
			if p.connected {
				p.refresh(c)
			}
		})
	})
}

func (p *sshPage) trustHostKey(c *ui.Context, key protocol.SshHostKey) {
	if p.target == nil || p.locked() {
		return
	}
	target := *p.target
	shouldResume := p.resume
	cmd, err := dataCommand("trust_ssh", map[string]any{
		"profile":           target.id,
		"expected_revision": target.revision,
		"key":               key,
	})
	if err != nil {
		p.reportError(c, err, "")
		return
	}
	p.executeCommand(c, cmd, &target, false, func(c *ui.Context, output protocol.Output) {
		p.outcome = nil
		if saved, ok := protocol.DataAs[protocol.SshProfile](output.Data); ok {
			for i := range p.profiles {
				if p.profiles[i].ID == saved.ID {
					p.profiles[i] = saved
					break
				}
			}
			if p.editor != nil && p.editor.original.ID == saved.ID {
				p.editor.original.Revision = saved.Revision
				p.editor.original.HostKey = saved.HostKey
			}
		}
		p.refresh(c)
		if shouldResume {
			p.openProfile(c, target.id)
		}
	})
}

func (p *sshPage) openEditor(profile *protocol.SshProfile, defaultFolder string) {
	if p.locked() {
		return
	}
	p.closeDialog()
	p.editor = newConnectionEditor(profile, defaultFolder)
}

func (p *sshPage) chooseEditorKeyFile(c *ui.Context, ed *connectionEditor) {
	if p.editor != ed || p.locked() || ed.pickingKey || p.services.PickSecret == nil {
		return
	}
	ed.pickingKey = true
	title := i18n.T(c, "ssh_key_choose")
	p.goAsync(func() {
		data, name, err := p.services.PickSecret(p.ctx, title)
		p.post(func(c *ui.Context) {
			ed.pickingKey = false
			if p.editor != ed {
				clear(data)
				return
			}
			if err != nil {
				clear(data)
				if !errors.Is(err, context.Canceled) {
					p.reportError(c, err, "ssh_key_read_failed")
				}
				return
			}
			if len(data) > 0 {
				clear(ed.keyFileBytes)
				ed.keyFileBytes = data
				ed.keyFileName = name
			}
		})
	})
}

func (p *sshPage) saveEditor(c *ui.Context, ed *connectionEditor) {
	if p.editor != ed || p.locked() || ed.pickingKey {
		return
	}
	payload, err := ed.buildSavePayload()
	if err != nil {
		p.reportError(c, err, "ssh_invalid")
		return
	}
	ref := &profileRef{id: payload.Profile.ID, revision: payload.ExpectedRevision}
	cmd := protocol.Command{Kind: "save_ssh", Data: payload}
	p.executeCommand(c, cmd, ref, false, func(c *ui.Context, _ protocol.Output) {
		p.refresh(c)
		if p.editor == ed {
			p.closeDialog()
		}
	})
}

func (p *sshPage) checkProfile(c *ui.Context, profile protocol.SshProfile) {
	p.checkConnection(c, profile, false)
}

func (p *sshPage) checkConnection(c *ui.Context, profile protocol.SshProfile, openFiles bool) {
	if p.locked() {
		return
	}
	p.resume = openFiles
	ref := &profileRef{id: profile.ID, revision: profile.Revision}
	cmd := codecmd.MustCommand("ssh", "check_ssh", false, protocol.CommandCheckSshPayload{Profile: profile.ID, ExpectedRevision: profile.Revision})
	var after func(*ui.Context, protocol.Output)
	if openFiles {
		after = func(_ *ui.Context, out protocol.Output) {
			// The trust dialog resumes the same open request after saving the key.
			outcome, ok := decodeSshOutcome(out)
			if !ok || outcome.Kind != "connected" {
				return
			}
			current, ok := p.findProfile(profile.ID)
			if !ok || current.Revision != profile.Revision {
				return
			}
			p.ensureBrowser(current)
			p.focusConnectedProfile(current.ID)
		}
	}
	p.executeCommand(c, cmd, ref, false, after)
}

func (p *sshPage) moveProfile(c *ui.Context, id protocol.SshID, folder string) {
	if p.locked() {
		return
	}
	profile, ok := p.findProfile(id)
	if !ok {
		return
	}
	updated := profile
	updated.Folder = strings.TrimSpace(folder)
	ref := &profileRef{id: profile.ID, revision: profile.Revision}
	cmd := protocol.Command{
		Kind: "save_ssh",
		Data: protocol.CommandSaveSshPayload{Profile: updated, ExpectedRevision: profile.Revision},
	}
	p.executeCommand(c, cmd, ref, false, nil)
}

func (p *sshPage) renameFolder(c *ui.Context, oldFolder, nextFolder string) {
	if p.locked() {
		return
	}
	var ids []protocol.SshID
	for _, prof := range p.profiles {
		if strings.TrimSpace(prof.Folder) == oldFolder {
			ids = append(ids, prof.ID)
		}
	}
	p.moveProfilesSequentially(c, ids, strings.TrimSpace(nextFolder))
}

func (p *sshPage) moveProfilesSequentially(c *ui.Context, ids []protocol.SshID, nextFolder string) {
	if len(ids) == 0 || p.locked() {
		return
	}
	nextFolder = strings.TrimSpace(nextFolder)
	id := ids[0]
	rest := ids[1:]
	prof, ok := p.findProfile(id)
	if !ok || prof.Source != nil || strings.TrimSpace(prof.Folder) == nextFolder {
		p.moveProfilesSequentially(c, rest, nextFolder)
		return
	}
	updated := prof
	updated.Folder = nextFolder
	ref := &profileRef{id: prof.ID, revision: prof.Revision}
	cmd := protocol.Command{
		Kind: "save_ssh",
		Data: protocol.CommandSaveSshPayload{Profile: updated, ExpectedRevision: prof.Revision},
	}
	p.executeCommand(c, cmd, ref, false, func(c *ui.Context, _ protocol.Output) {
		p.moveProfilesSequentially(c, rest, nextFolder)
	})
}

func (p *sshPage) promptRemoveProfile(c *ui.Context, id protocol.SshID) {
	if p.locked() {
		return
	}
	profile, ok := p.findProfile(id)
	if !ok {
		return
	}
	p.selected = profile.ID
	p.confirmation = &confirmationDialog{
		titleKey: "settings_delete",
		text:     i18n.T(c, "ssh_remove_confirm", "name", profile.Name),
		run: func(c *ui.Context) {
			p.removeProfilesSequentially(c, []profileRef{{id: profile.ID, revision: profile.Revision}})
		},
	}
}

func (p *sshPage) promptRemoveSelected(c *ui.Context, ids []protocol.SshID) {
	if p.locked() {
		return
	}
	var refs []profileRef
	var labels []string
	for _, id := range ids {
		profile, ok := p.findProfile(id)
		if !ok || profile.Source != nil {
			continue
		}
		refs = append(refs, profileRef{id: profile.ID, revision: profile.Revision})
		labels = append(labels, fmt.Sprintf("%s (%s@%s)", profile.Name, profile.Username, net.JoinHostPort(profile.Host, fmt.Sprint(profile.Port))))
	}
	if len(refs) == 0 {
		return
	}
	p.confirmation = &confirmationDialog{
		titleKey: "settings_delete",
		text:     i18n.T(c, "ssh_remove_selected_confirm", "count", len(refs)),
		items:    labels,
		run:      func(c *ui.Context) { p.removeProfilesSequentially(c, refs) },
	}
}

func (p *sshPage) removeProfilesSequentially(c *ui.Context, refs []profileRef) {
	if len(refs) == 0 {
		return
	}
	ref := refs[0]
	cmd := protocol.Command{Kind: "remove_ssh", Data: &protocol.CommandRemoveSshPayload{
		Profile:          ref.id,
		ExpectedRevision: ref.revision,
	}}
	p.executeCommand(c, cmd, &ref, false, func(c *ui.Context, _ protocol.Output) {
		p.removeProfilesSequentially(c, refs[1:])
	})
}

func (p *sshPage) openCommandDialog(id protocol.SshID) {
	if p.locked() {
		return
	}
	p.closeDialog()
	p.selected = id
	p.outcome = nil
	p.commandOpen = true
}

func (p *sshPage) runSSHCommand(c *ui.Context) {
	profile, ok := p.selectedProfile()
	if !ok || strings.TrimSpace(p.commandText) == "" || p.locked() {
		return
	}
	p.resume = false
	ref := &profileRef{id: profile.ID, revision: profile.Revision}
	p.executeCommand(c, codecmd.MustCommand("ssh", "run_ssh", false, protocol.CommandRunSshPayload{
		Profile:          profile.ID,
		ExpectedRevision: profile.Revision,
		Command:          p.commandText,
		TimeoutMs:        300000,
	}), ref, false, nil)
}

func (p *sshPage) openTransferDialog(id protocol.SshID) {
	if p.locked() {
		return
	}
	profile, ok := p.findProfile(id)
	if !ok {
		return
	}
	p.closeDialog()
	p.selected = profile.ID
	var firstTree protocol.WorktreeID
	for _, tree := range p.worktrees {
		if tree.Project != nil {
			firstTree = tree.ID
			break
		}
	}
	p.transfer = &transferDialogState{profile: profile, worktree: firstTree}
	p.outcome = nil
}

func (p *sshPage) submitTransferFile(c *ui.Context, direction protocol.SshDirection) {
	dlg := p.transfer
	if dlg == nil || dlg.worktree == (protocol.WorktreeID{}) || p.locked() {
		return
	}
	p.resume = false
	cmd := codecmd.MustCommand("ssh", "transfer_ssh", false, protocol.CommandTransferSshPayload{
		Profile:          dlg.profile.ID,
		ExpectedRevision: dlg.profile.Revision,
		Transfer: protocol.SshTransfer{
			Worktree:   dlg.worktree,
			Path:       dlg.projectPath,
			RemotePath: dlg.remotePath,
			Direction:  direction,
		},
		TimeoutMs: 300000,
	})
	ref := &profileRef{id: dlg.profile.ID, revision: dlg.profile.Revision}
	run := func(c *ui.Context) {
		p.executeCommand(c, cmd, ref, false, nil)
	}
	if direction == protocol.SshDirectionUpload {
		p.confirmation = &confirmationDialog{
			titleKey: "ssh_upload",
			text:     i18n.T(c, "ssh_upload_confirm", "path", dlg.remotePath),
			run:      run,
		}
		return
	}
	run(c)
}

func (p *sshPage) confirmDialog(c *ui.Context) {
	dlg := p.confirmation
	if dlg == nil || p.locked() {
		return
	}
	p.confirmation = nil
	if dlg.run != nil {
		dlg.run(c)
	}
}

func (p *sshPage) closeDialog() {
	if p.editor != nil {
		p.editor.clearSecrets()
		p.editor = nil
	}
	if p.importDlg != nil {
		p.importDlg.clearSecrets()
		p.importDlg = nil
	}
	p.fileEdit = nil
	p.transfer = nil
	p.confirmation = nil
	p.commandOpen = false
	if p.hostKeyRequired() != nil {
		p.outcome = nil
		p.resume = false
	}
}

// SFTP browser operations.

func (p *sshPage) loadBrowser(b *sftpBrowser, targetPath string, appendPage bool) {
	if b == nil || b.isClosed() || b.pending || strings.TrimSpace(targetPath) == "" {
		return
	}
	b.pending = true
	b.errorKey = ""
	if !appendPage {
		b.generation++
	}
	gen := b.generation
	var after *protocol.SshCursor
	if appendPage {
		after = b.next
	}
	profile := b.profile
	p.goAsync(func() {
		out, err := p.readCommand(p.ctx, codecmd.MustCommand("ssh", "browse_ssh_directory", true, protocol.CommandBrowseSshDirectoryPayload{
			Profile:          profile.ID,
			ExpectedRevision: profile.Revision,
			Path:             targetPath,
			After:            after,
		}))
		p.post(func(c *ui.Context) {
			if b.isClosed() || gen != b.generation {
				return
			}
			b.pending = false
			if err != nil {
				b.errorKey = "ssh_files_failed"
				p.reportError(c, err, "ssh_files_failed")
				return
			}
			outcome, ok := decodeSshOutcome(out)
			if !ok {
				b.errorKey = "ssh_files_failed"
				p.reportFault(c, invalid("invalid directory response"), "ssh_files_failed")
				return
			}
			if outcome.Kind == "host_key_required" {
				key := "ssh_key_unknown"
				if hk, ok := protocol.DataAs[protocol.SshOutcomeHostKeyRequiredPayload](outcome.Data); ok && hk.Changed {
					key = "ssh_key_changed"
				}
				b.errorKey = key
				p.reportFault(c, nil, key)
				return
			}
			dir, ok := protocol.DataAs[protocol.SshDirectory](outcome.Data)
			if outcome.Kind != "directory" || !ok {
				b.errorKey = "ssh_files_failed"
				p.reportFault(c, invalid("invalid directory response"), "ssh_files_failed")
				return
			}
			if b.path != dir.Path {
				b.selected.Clear()
				b.selectedRow = -1
			}
			b.path = dir.Path
			b.pathInput = dir.Path
			b.editing = false
			if appendPage {
				b.entries = append(b.entries, dir.Entries...)
			} else {
				b.entries = dir.Entries
			}
			b.next = dir.Next
			b.advanceRevision()
		})
	})
}

func (p *sshPage) currentFileScope(b *sftpBrowser) fileScope {
	return fileScope{browser: b, profile: b.profile, revision: b.currentRevision()}
}

func (p *sshPage) fileOwner(scope fileScope) bool {
	if scope.browser == nil || scope.browser.isClosed() || p.activeBrowser() != scope.browser {
		return false
	}
	prof, ok := p.findProfile(scope.profile.ID)
	return ok && prof.Revision == scope.profile.Revision
}

func (p *sshPage) fileCurrent(scope fileScope) bool {
	return p.fileOwner(scope) && scope.browser.currentRevision() == scope.revision
}

func (p *sshPage) runFileAction(c *ui.Context, b *sftpBrowser, action, target string) {
	if b == nil || p.locked() {
		return
	}
	scope := p.currentFileScope(b)
	paths := b.selectedPaths()
	if target != "" && !slices.Contains(paths, target) {
		paths = []string{target}
	}
	directory := sanitizeRemoteTargetDir(b, target)

	switch action {
	case "refresh":
		p.loadBrowser(b, b.path, false)
	case "copy_path":
		if len(paths) > 0 && p.services.WriteClipboard != nil {
			if err := p.services.WriteClipboard(strings.Join(paths, "\n")); err != nil {
				p.toast(c, "clipboard-error", "error", err.Error())
			}
		}
	case "copy", "cut":
		if len(paths) > 0 {
			b.clipboard = &fileClipboard{paths: slices.Clone(paths), cut: action == "cut"}
		}
	case "paste":
		if b.clipboard == nil || len(b.clipboard.paths) == 0 {
			return
		}
		clip := b.clipboard
		cmds := make([]protocol.Command, 0, len(clip.paths))
		for _, src := range clip.paths {
			dest := remoteJoin(directory, remoteBase(src))
			var fileAct protocol.SshFileAction
			if clip.cut {
				fileAct = protocol.SshFileAction{Kind: "move", Data: protocol.SshFileActionMovePayload{Destination: dest}}
			} else {
				fileAct = protocol.SshFileAction{Kind: "copy", Data: protocol.SshFileActionCopyPayload{Destination: dest}}
			}
			cmds = append(cmds, codecmd.MustCommand("ssh", "modify_ssh_file", false, protocol.CommandModifySshFilePayload{
				Profile:          scope.profile.ID,
				ExpectedRevision: scope.profile.Revision,
				Path:             src,
				Action:           fileAct,
			}))
		}
		p.mutateFiles(c, scope, cmds, func() {
			if clip.cut {
				b.clipboard = nil
			}
		})
	case "upload":
		p.goAsync(func() {
			ids, err := p.transfers.selectUpload(p.ctx, scope.profile, directory)
			p.post(func(c *ui.Context) {
				if err != nil {
					if !errors.Is(err, context.Canceled) {
						p.reportError(c, err, "files_upload_picker")
					}
					return
				}
				if p.fileOwner(scope) {
					for _, id := range ids {
						_ = p.transfers.action(id, "start")
					}
				} else {
					for _, id := range ids {
						_ = p.transfers.action(id, "dismiss")
					}
				}
			})
		})
	case "download":
		if len(paths) == 0 {
			return
		}
		targets := make([]downloadTarget, 0, len(paths))
		for _, item := range paths {
			entry, _ := b.entryByPath(item)
			targets = append(targets, downloadTarget{Path: item, Directory: entry.Kind == protocol.EntryKindDirectory})
		}
		p.goAsync(func() {
			ids, err := p.transfers.selectDownload(p.ctx, scope.profile, targets)
			p.post(func(c *ui.Context) {
				if err != nil {
					if !errors.Is(err, context.Canceled) {
						p.reportError(c, err, "files_download_failed")
					}
					return
				}
				if p.fileOwner(scope) {
					for _, id := range ids {
						// Existing destinations stay in sshTransferExists until explicit Replace.
						_ = p.transfers.action(id, "start")
					}
				} else {
					for _, id := range ids {
						_ = p.transfers.action(id, "dismiss")
					}
				}
			})
		})
	case "rename", "new_file", "new_directory":
		initial := ""
		editPath := ""
		if action == "rename" && len(paths) > 0 {
			editPath = paths[0]
			initial = remoteBase(editPath)
		}
		p.fileEdit = &fileEditDialog{
			scope:     scope,
			action:    action,
			path:      editPath,
			directory: directory,
			value:     initial,
		}
	case "delete":
		if len(paths) == 0 {
			return
		}
		p.confirmation = &confirmationDialog{
			titleKey: "settings_delete",
			text:     i18n.T(c, "ssh_files_delete_confirm") + "\n" + strings.Join(paths, "\n"),
			run: func(c *ui.Context) {
				cmds := make([]protocol.Command, 0, len(paths))
				for _, item := range paths {
					cmds = append(cmds, codecmd.MustCommand("ssh", "modify_ssh_file", false, protocol.CommandModifySshFilePayload{
						Profile:          scope.profile.ID,
						ExpectedRevision: scope.profile.Revision,
						Path:             item,
						Action:           protocol.SshFileAction{Kind: "remove"},
					}))
				}
				p.mutateFiles(c, scope, cmds, nil)
			},
		}
	}
}

func (p *sshPage) submitFileEdit(c *ui.Context) {
	dlg := p.fileEdit
	if dlg == nil || p.locked() || !p.fileCurrent(dlg.scope) {
		return
	}
	if !validRemoteEntryName(dlg.value) {
		return
	}
	var cmd protocol.Command
	if dlg.action == "rename" {
		cmd = codecmd.MustCommand("ssh", "modify_ssh_file", false, protocol.CommandModifySshFilePayload{
			Profile:          dlg.scope.profile.ID,
			ExpectedRevision: dlg.scope.profile.Revision,
			Path:             dlg.path,
			Action: protocol.SshFileAction{
				Kind: "move",
				Data: protocol.SshFileActionMovePayload{Destination: remoteJoin(remoteParent(dlg.path), dlg.value)},
			},
		})
	} else {
		cmd = codecmd.MustCommand("ssh", "modify_ssh_file", false, protocol.CommandModifySshFilePayload{
			Profile:          dlg.scope.profile.ID,
			ExpectedRevision: dlg.scope.profile.Revision,
			Path:             remoteJoin(dlg.directory, dlg.value),
			Action: protocol.SshFileAction{
				Kind: "create",
				Data: protocol.SshFileActionCreatePayload{Directory: dlg.action == "new_directory"},
			},
		})
	}
	scope := dlg.scope
	p.closeDialog()
	p.mutateFiles(c, scope, []protocol.Command{cmd}, nil)
}

func (p *sshPage) mutateFiles(c *ui.Context, scope fileScope, commands []protocol.Command, onSuccess func()) {
	if p.locked() || !p.fileCurrent(scope) || len(commands) == 0 {
		return
	}
	batch, err := newFileMutationBatch(p.drafts, commands, func() bool {
		return !scope.browser.isClosed() && scope.browser.currentRevision() == scope.revision
	})
	if err != nil {
		p.reportError(c, err, "ssh_files_action_failed")
		return
	}
	ref := &profileRef{id: scope.profile.ID, revision: scope.profile.Revision}
	p.executeTask(c, batch, ref, false, func(c *ui.Context) {
		if p.fileCurrent(scope) {
			p.loadBrowser(scope.browser, scope.browser.path, false)
		}
	}, func(_ *ui.Context, out protocol.Output) {
		if outcome, ok := decodeSshOutcome(out); ok && outcome.Kind == "files_changed" && onSuccess != nil {
			onSuccess()
		}
	})
}

func (p *sshPage) uploadDroppedFiles(c *ui.Context, profile protocol.SshProfile, dir string, paths []string) {
	ids, err := p.transfers.enqueueUploads(profile, dir, paths)
	if err != nil {
		p.reportError(c, err, "files_upload_failed")
		return
	}
	for _, id := range ids {
		_ = p.transfers.action(id, "start")
	}
}

func (p *sshPage) previewRemoteFile(c *ui.Context, profile protocol.SshProfile, remotePath string) {
	if err := p.transfers.previewFile(profile, remotePath); err != nil {
		p.reportError(c, err, "ssh_files_action_failed")
	}
}

func (p *sshPage) handleTransferAction(c *ui.Context, id protocol.RequestID, action string) {
	if err := p.transfers.action(id, action); err != nil {
		p.reportError(c, err, "ssh_files_action_failed")
	}
}

// Sidebar callbacks and Shell workspace slots.

func (p *sshPage) focusConnectedProfile(id protocol.SshID) {
	if !p.hasTerminal() {
		if p.browsers[id] != nil {
			p.fileProfile, p.selected = id, id
		}
		return
	}
	for _, info := range p.terminals {
		if info.Status.Kind == "running" && info.Ssh != nil && *info.Ssh == id {
			p.selectTerminal(info.ID, true)
			return
		}
	}
}

func (p *sshPage) disconnectProfile(c *ui.Context, id protocol.SshID) {
	if !p.hasTerminal() {
		p.releaseBrowser(id)
		return
	}
	var ids []protocol.TerminalID
	for _, info := range p.terminals {
		if info.Status.Kind == "running" && info.Ssh != nil && *info.Ssh == id {
			ids = append(ids, info.ID)
		}
	}
	for _, termID := range ids {
		p.closeTerminal(c, termID)
	}
}

func (p *sshPage) importHintDismissed() bool {
	if p.importHintDismissedLocal {
		return true
	}
	if p.services.HintDismissed != nil {
		return p.services.HintDismissed(sshImportHintKey)
	}
	return false
}

func (p *sshPage) dismissImportHint() {
	p.importHintDismissedLocal = true
	if p.services.DismissHint != nil {
		p.services.DismissHint(sshImportHintKey)
	}
}

func (p *sshPage) sidebarCallbacks() sshSidebarCallbacks {
	return sshSidebarCallbacks{
		NewConnection:  func(_ *ui.Context, folder string) { p.openEditor(nil, folder) },
		Open:           func(c *ui.Context, id protocol.SshID) { p.openProfile(c, id) },
		FocusConnected: func(_ *ui.Context, id protocol.SshID) { p.focusConnectedProfile(id) },
		Disconnect:     func(c *ui.Context, id protocol.SshID) { p.disconnectProfile(c, id) },
		Edit: func(_ *ui.Context, id protocol.SshID) {
			if prof, ok := p.findProfile(id); ok {
				p.openEditor(&prof, "")
			}
		},
		Move: func(c *ui.Context, id protocol.SshID, folder string) { p.moveProfile(c, id, folder) },
		MoveSelected: func(c *ui.Context, ids []protocol.SshID, folder string) {
			p.moveProfilesSequentially(c, ids, strings.TrimSpace(folder))
		},
		Check: func(c *ui.Context, id protocol.SshID) {
			if prof, ok := p.findProfile(id); ok {
				p.checkProfile(c, prof)
			}
		},
		Run:               func(_ *ui.Context, id protocol.SshID) { p.openCommandDialog(id) },
		Transfer:          func(_ *ui.Context, id protocol.SshID) { p.openTransferDialog(id) },
		Remove:            func(c *ui.Context, id protocol.SshID) { p.promptRemoveProfile(c, id) },
		RemoveSelected:    p.promptRemoveSelected,
		RenameFolder:      func(c *ui.Context, oldName, newName string) { p.renameFolder(c, oldName, newName) },
		DeleteFolder:      func(c *ui.Context, name string) { p.renameFolder(c, name, "") },
		Import:            func(_ *ui.Context) { p.openImportDialog() },
		DismissImportHint: func() { p.dismissImportHint() },
	}
}

func (p *sshPage) slots() native.WorkspaceSlots {
	slots := native.WorkspaceSlots{
		PreferenceKey:      preferenceKey,
		MinNavigationWidth: 220,
		MinDetailsWidth:    320,
		DetailsLabel:       "ssh_assistant",
		Navigation: func(c *ui.Context) {
			activeID := protocol.SshID{}
			if prof, ok := p.activeProfile(); ok {
				activeID = prof.ID
			}
			p.sidebar.render(c, p.profiles, p.connectedProfileSet(), activeID, p.locked(), p.importHintDismissed(), p.sidebarCallbacks())
		},
		Title: func(c *ui.Context) {
			ui.Text(c.Key("title"), i18n.T(c, "ssh")).FontSize(kit.RowFont).SingleLine().Shrink(1).TextColor(theme.Of(c).Foreground)
		},
		Header: p.renderHeader,
		Close: func(c *ui.Context) {
			if !p.home && p.activeTerminal != (protocol.TerminalID{}) {
				p.closeTerminal(c, p.activeTerminal)
			}
		},
	}
	if !p.hasTerminal() {
		slots.Header = nil
		slots.Close = func(c *ui.Context) { p.disconnectProfile(c, p.fileProfile) }
	} else if len(p.terminals) > 0 {
		slots.Tabs = p.renderTabs
	}
	if prof, ok := p.activeProfile(); ok {
		profileID := prof.ID
		slots.Details = func(c *ui.Context) {
			if mounted, ok := p.views.conversationView(profileID); ok {
				ui.Column(c.Key("ssh-assistant-panel")).Fill().MinWidth(0).MinHeight(0).Children(func() {
					mounted.Render(c)
				})
			}
		}
		slots.DetailsHeader = func(c *ui.Context) {
			if mounted, ok := p.views.conversationView(profileID); ok && mounted.Header != nil {
				mounted.Header(c, i18n.T(c, "ssh_assistant"))
			}
		}
	}
	return slots
}

func (p *sshPage) renderTabs(c *ui.Context) {
	tabs := make([]kit.NavigationTab, 0, len(p.terminals))
	for _, info := range p.terminals {
		label := i18n.T(c, "ssh")
		if info.Ssh != nil {
			if prof, ok := p.findProfile(*info.Ssh); ok && prof.Name != "" {
				label = prof.Name
			}
		}
		tabs = append(tabs, kit.NavigationTab{
			ID:       info.ID.String(),
			Label:    label,
			Icon:     icons.Terminal,
			Closable: true,
		})
	}
	selected := ""
	if !p.home && p.activeTerminal != (protocol.TerminalID{}) {
		selected = p.activeTerminal.String()
	}
	kit.NavigationTabs(c.Key("ssh-tabs"), tabs, kit.NavigationTabsProps{
		Selected:   selected,
		CloseLabel: i18n.T(c, "close"),
		MaxWidth:   180,
		Select: func(idStr string) {
			for _, info := range p.terminals {
				if info.ID.String() == idStr {
					p.selectTerminal(info.ID, true)
					return
				}
			}
		},
		Close: func(idStr string) {
			for _, info := range p.terminals {
				if info.ID.String() == idStr {
					p.closeTerminal(c, info.ID)
					return
				}
			}
		},
	})
}

func (p *sshPage) renderHeader(c *ui.Context) {
	_, hasActive := p.activeTerminalInfo()
	ui.Row(c.Key("header")).Shrink(0).Gap(4).AlignItems(ui.Center).Children(func() {
		kit.IconButton(c.Key("ssh-sftp-toggle"), icons.Folder, i18n.T(c, "ssh_sftp"), 28, p.sftpOpen).
			Shrink(0).Disabled(p.locked() || !hasActive).OnClick(func() {
			if _, ok := p.activeTerminalInfo(); ok && !p.locked() {
				p.sftpOpen = !p.sftpOpen
			}
		})
	})
}

// Main content rendering.

func (p *sshPage) render(c *ui.Context) {
	if p.hasTerminal() && p.services.TerminalLaunch != nil {
		p.lastLaunch = p.services.TerminalLaunch(c)
	}
	pal := theme.Of(c)
	active, hasActive := p.activeTerminalInfo()
	browser := p.activeBrowser()
	opened := p.hasDialogOpen()
	connecting := !opened && p.pending != nil && !p.pending.task.isUnknown() &&
		(p.pending.task.commandKind() == "check_ssh" || p.pending.task.commandKind() == "open_ssh_terminal")

	root := ui.Box(c.Key("ssh-workspace-body")).Fill().MinWidth(0).MinHeight(0)
	root.Children(func() {
		ui.Column(c.Key("ssh-body")).Fill().MinWidth(0).MinHeight(0).Children(func() {
			if p.pending != nil && p.pending.task.isUnknown() && !p.hasModalRecovery() {
				p.renderUnknownRecoveryBar(c)
			}
			ui.Box(c.Key("ssh-content")).Grow(1).FillWidth().MinWidth(0).MinHeight(0).Children(func() {
				switch {
				case !p.loaded || connecting:
					ui.Box(c).Fill()
				case !p.hasTerminal() && browser != nil:
					ui.Column(c.Key("ssh-sftp-drawer")).Fill().MinHeight(0).MinWidth(0).Children(func() { p.renderFilesPanel(c, browser) })
				case hasActive && p.sftpOpen && browser != nil:
					p.renderTerminalWithSFTP(c, active, browser, pal)
				case hasActive:
					p.renderTerminalArea(c, active)
				default:
					p.renderLanding(c)
				}
			})
		})

		if connecting {
			ui.Column(c.Key("ssh-connecting")).Absolute().Top(0).Left(0).Right(0).Bottom(0).
				Background(pal.Background.Alpha(0.55)).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				kit.Loader(c, 28)
			})
		}
	})

	p.renderDialogs(c)
}

func (p *sshPage) renderTerminalArea(c *ui.Context, active protocol.TerminalInfo) {
	if p.closingTerminals[active.ID] {
		ui.Box(c).Fill()
		return
	}
	p.views.renderTerminal(c, active.ID)
}

func (p *sshPage) renderTerminalWithSFTP(c *ui.Context, active protocol.TerminalInfo, browser *sftpBrowser, pal *theme.Palette) {
	container := ui.Box(c.Key("ssh-term-sftp-wrap")).Fill().MinWidth(0).MinHeight(0)
	availH := container.Bounds().H
	if availH <= 0 {
		_, winH := c.Size()
		if winH > 100 {
			availH = winH - 52
		}
	}
	if availH > 0 {
		if p.splitTop <= 0 {
			p.splitTop = max(availH-240, 120)
		} else if p.lastSplitH > 0 && availH != p.lastSplitH {
			p.splitTop += availH - p.lastSplitH
		}
		maxTop := max(availH-140, 120)
		minTop := max(availH-520, 120)
		if minTop > maxTop {
			minTop = maxTop
		}
		p.splitTop = min(max(p.splitTop, minTop), maxTop)
		p.lastSplitH = availH
	}
	container.Children(func() {
		ui.SplitVertical(c.Key("ssh-term-sftp"), &p.splitTop, func() {
			p.renderTerminalArea(c, active)
		}, func() {
			ui.Column(c.Key("ssh-sftp-drawer")).Fill().MinHeight(0).MinWidth(0).
				BorderWidth(1, 0, 0, 0).BorderColor(pal.Border).Children(func() {
				p.renderFilesPanel(c, browser)
			})
		}).Fill()
	})
}

func (p *sshPage) renderLanding(c *ui.Context) {
	ui.Column(c.Key("ssh-landing")).Fill().AlignItems(ui.Center).Justify(ui.Center).Padding(24).Children(func() {
		if p.moduleMissing {
			kit.Result(c, kit.ResultProps{Icon: icons.Terminal, Title: i18n.T(c, "ssh_unavailable")})
			return
		}
		kit.Result(c, kit.ResultProps{
			Icon:  icons.Terminal,
			Title: i18n.T(c, "ssh_workspace_empty"),
			Extra: func() {
				label := i18n.T(c, "ssh_new")
				kit.Primary(c.Key("ssh-new"), label, p.locked()).Children(func() {
					ui.Icon(c, icons.Plus).FontSize(15).Shrink(0)
					ui.Text(c, label).FontSize(kit.RowFont).SingleLine()
				}).OnClick(func() {
					p.openEditor(nil, "")
				})
			},
		})
	})
}
