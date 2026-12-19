package desktop

// Repository updates are emitted at the point where an operation is accepted or
// its result is projected. A file patch is independent of the status tree.
type gitUpdate uint16

const (
	gitChanges gitUpdate = 1 << iota
	gitInspector
	gitNavigation
	gitRefs
	gitLog
	gitSelection
	gitOperations
	gitDraft
	gitDialogs
	gitCommitSelection
)

func (p *repository) openPicker(value picker) {
	p.view.picker = value
	p.changed(gitDialogs)
}

func (p *repository) openConfirm(value confirm) {
	p.view.confirm = value
	p.changed(gitDialogs)
}
