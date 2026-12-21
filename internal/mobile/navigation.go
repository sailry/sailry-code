package mobile

// Only navigation changes the page identity. Live messages, keyboard insets,
// loading indicators and scroll offsets must never replay a transition.
type pageKey struct {
	page  route
	depth int
}

func (a *app) navigationKey() pageKey {
	depth := 0
	switch a.page {
	case devices, themes, archived, composeChat:
		depth = 1
	case pairing:
		if a.handlesBack() && (a.host != nil || len(a.peers) > 0) {
			depth = 2
		}
		if a.code && !a.busy {
			depth++
		}
	case scanning:
		depth = 4
	case contact, project:
		depth = 2
		if a.page == contact && a.thread != nil && a.thread.profile != nil {
			depth = 5
		}
		if a.page == contact && a.groupParent.ID != "" {
			depth++
		}
	case chat:
		depth = 4
		switch a.thread.menu {
		case "", "attach", "members", "quick", "media", "queue", "message":
		case "options", "rename", "archive":
			depth++
		default:
			depth += 2
		}
	case terminal, details:
		depth = 7
		if a.panel != nil {
			depth += 3 * a.panel.depth
			if a.page == terminal {
				if nested, ok := a.panel.subpage.(interface{ NavigationDepth() int }); ok {
					depth += nested.NavigationDepth()
				}
			}
		}
	}
	return pageKey{a.page, depth}
}
