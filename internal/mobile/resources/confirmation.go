package resources

func (v *View) documentLocation(name string) string {
	parent := v.projectName
	if tree := v.treeName(); tree != "" && tree != parent {
		if parent != "" {
			parent += " / "
		}
		parent += tree
	}
	if dir := parentFolder(name); dir != "" {
		if parent != "" {
			parent += " / "
		}
		parent += dir
	}
	return parent
}
