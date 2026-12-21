package desktop

import (
	"maps"
	"reflect"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// Only changes to the presence of slots have to reach the shell. Everything
// else has a reader in the mounted page, including selection and file jobs.
type slotShape struct{ tabs, details bool }
type contentState struct {
	loaded, missing, connecting, drawer, closing bool
	terminal                                     protocol.TerminalID
	browser                                      *sftpBrowser
}
type dialogState struct {
	editor                            *connectionEditor
	picking                           bool
	importing                         *sshImportDialog
	scanning, pickingDir, saving      bool
	scanErr, scanDir                  string
	confirmation                      *confirmationDialog
	file                              *fileEditDialog
	transfer                          *transferDialogState
	command, locked, unknown, running bool
	outcome                           *protocol.SshOutcome
}
type recoveryState struct{ visible, running, cancelable bool }
type fileState struct {
	browser       *sftpBrowser
	path, err     string
	revision      int64
	busy, editing bool
}
type workspaceSignals struct {
	shape                 slotShape
	profile               *ui.Signal[protocol.SshID]
	profiles              *ui.Signal[[]protocol.SshProfile]
	connected             *ui.Signal[map[protocol.SshID]bool]
	tabs                  *ui.Signal[[]protocol.TerminalID]
	locked, hintDismissed *ui.Signal[bool]
	content               *ui.Signal[contentState]
	recovery              *ui.Signal[recoveryState]
	dialog                *ui.Signal[dialogState]
	projects              *ui.Signal[[]protocol.Project]
	worktrees             *ui.Signal[[]protocol.Worktree]
	files                 *ui.Signal[fileState]
	jobs                  *ui.Signal[[]transferSnapshot]
}

func sameRecords[T any](a, b []T) bool { return reflect.DeepEqual(a, b) }

func (p *sshPage) bindings() *workspaceSignals {
	if p.signals == nil {
		p.signals = &workspaceSignals{
			profile:       ui.NewSignal(protocol.SshID{}),
			profiles:      ui.NewSignalFunc(nil, sameRecords[protocol.SshProfile]),
			connected:     ui.NewSignalFunc(nil, maps.Equal[map[protocol.SshID]bool, map[protocol.SshID]bool]),
			tabs:          ui.NewSignalFunc(nil, slices.Equal[[]protocol.TerminalID]),
			locked:        ui.NewSignal(p.locked()),
			hintDismissed: ui.NewSignal(p.importHintDismissed()),
			content:       ui.NewSignal(contentState{}),
			recovery:      ui.NewSignal(recoveryState{}),
			dialog:        ui.NewSignal(dialogState{locked: p.locked()}),
			projects:      ui.NewSignalFunc(nil, sameRecords[protocol.Project]),
			worktrees:     ui.NewSignalFunc(nil, sameRecords[protocol.Worktree]),
			files:         ui.NewSignal(fileState{}),
			jobs:          ui.NewSignalFunc(nil, slices.Equal[[]transferSnapshot]),
		}
	}
	return p.signals
}

// The command model is also used without a view. Publish on the UI thread
// after a gesture or posted result, never from the transfer or I/O worker.
func (p *sshPage) publish() {
	s := p.signals
	if s == nil {
		return
	}
	active, hasActive := p.activeTerminalInfo()
	profile, hasProfile := p.activeProfile()
	browser := p.activeBrowser()
	unknown := p.pending != nil && p.pending.task.isUnknown()
	running := unknown && p.pending.task.isRunning()
	connecting := !p.hasDialogOpen() && p.pending != nil && !unknown && (p.pending.task.commandKind() == "check_ssh" || p.pending.task.commandKind() == "open_ssh_terminal")
	content := contentState{loaded: p.loaded, missing: p.moduleMissing, connecting: connecting, drawer: p.sftpOpen, browser: browser}
	if hasActive {
		content.terminal = active.ID
		content.closing = p.closingTerminals[active.ID]
	}
	s.content.Set(content)
	s.recovery.Set(recoveryState{unknown && !p.hasModalRecovery(), running, p.canCancelPending()})
	s.locked.Set(p.locked())
	s.profile.Set(profile.ID)
	s.hintDismissed.Set(p.importHintDismissed())
	s.profiles.Set(p.profiles)
	s.connected.Set(p.connectedProfileSet())
	tabs := make([]protocol.TerminalID, len(p.terminals))
	for i, t := range p.terminals {
		tabs[i] = t.ID
	}
	s.tabs.Set(tabs)
	s.projects.Set(p.projects)
	s.worktrees.Set(p.worktrees)
	s.jobs.Set(p.jobs)
	files := fileState{browser: browser}
	if browser != nil {
		files.path, files.err, files.revision, files.busy, files.editing = browser.path, browser.errorKey, browser.currentRevision(), browser.pending, browser.editing
	}
	s.files.Set(files)
	dlg := dialogState{editor: p.editor, importing: p.importDlg, confirmation: p.confirmation, file: p.fileEdit, transfer: p.transfer, command: p.commandOpen, locked: p.locked(), unknown: unknown, running: running, outcome: p.outcome}
	if p.editor != nil {
		dlg.picking = p.editor.pickingKey
	}
	if d := p.importDlg; d != nil {
		dlg.scanning, dlg.pickingDir, dlg.saving, dlg.scanErr, dlg.scanDir = d.scanning, d.pickingDir, d.importing, d.scanErr, d.scanDir
	}
	s.dialog.Set(dlg)
	// The shell snapshots slot presence during Sync, not while rendering.
	shape := slotShape{p.hasTerminal() && len(p.terminals) > 0, hasProfile}
	if s.shape != shape {
		s.shape = shape
		if p.notifySlots != nil && p.shown {
			p.notifySlots()
		}
	}
}
