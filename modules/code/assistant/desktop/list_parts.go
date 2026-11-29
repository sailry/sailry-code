package desktop

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// clockStamp is a row's time within its day heading.
func clockStamp(ms int64) string {
	t := time.UnixMilli(ms)
	return fmt.Sprintf("%02d:%02d", t.Hour(), t.Minute())
}

// inboxKindTone is an inbox kind's color.
func inboxKindTone(p *theme.Palette, kind service.InboxKind) ui.Color {
	switch kind {
	case service.InboxDecision:
		return p.Primary
	case service.InboxBlocked:
		return p.Danger
	case service.InboxReview:
		return p.Success
	case service.InboxApproval:
		return p.Warning
	}
	return p.MutedForeground
}
