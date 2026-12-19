package desktop

func (pr *repository) gitHasHead() bool {
	if pr.live() {
		return pr.liveState().Head
	}
	return len(pr.Data.Repo.Commits) > 0
}

// GitHistoryState is the history's read: Loading while a page is read, Next
// while the repository has commits after the ones listed, Partial when a
// commit or the references were cut short.
type GitHistoryState struct{ Loading, Next, Partial bool }

func (pr *repository) gitConflicted(path string) bool {
	return pr.live() && pr.liveState().Conflicts[path]
}
func (pr *repository) gitWritable() bool {
	return !pr.live() || pr.liveState().Known && pr.liveState().Kind != "directory"
}
func (pr *repository) gitCanCommit() bool {
	return pr.gitWritable() && len(pr.liveState().Conflicts) == 0 && !pr.gitBusy()
}

// gitBusy reports a Git action under way: the header shows the spinner and
// Commit waits.
func (pr *repository) gitBusy() bool {
	return pr.live() && pr.running > 0
}

// gitVacant reports a live folder whose details show no repository: one
// not read yet, or a plain directory (gitEmpty with details).
func (pr *repository) gitVacant() bool {
	return pr.live() && (!pr.liveState().Known || pr.liveState().Kind == "directory")
}

// Saved turn diffs are independent of the working tree. A plain folder
// can show and review them before (or without) a Git inspection.
func (pr *repository) checkpointOnly() bool {
	return pr.gitVacant() && pr.host.TurnReview != nil && pr.host.TurnReview()
}
