package mobile

// Hold a snapshot, not a list index: older messages can arrive or a reply can
// keep streaming while the user adjusts the selection.
func (th *thread) selectMessage(text string) {
	if th.menu == "" && th.statusPanel == "" {
		th.messageText, th.menu = &text, "message"
	}
}
