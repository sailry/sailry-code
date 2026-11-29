package desktop

import (
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
)

// The Work page's own marks, drawn like the SDK icons: a 24 grid, 1.7
// stroke in the current color. The SDK has no inbox kind or source icons.
func workIcon(body string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`))
}

var (
	iconCircleHelp  = workIcon(`<circle cx="12" cy="12" r="9"/><path d="M9.6 9.2a2.5 2.5 0 0 1 4.8.9c0 1.7-2.4 2.3-2.4 3.6"/><path d="M12 17h.01"/>`)
	iconCircleAlert = workIcon(`<circle cx="12" cy="12" r="9"/><path d="M12 7.5v5.5"/><path d="M12 16.5h.01"/>`)
	iconCircleCheck = workIcon(`<circle cx="12" cy="12" r="9"/><path d="m8.5 12.2 2.4 2.4 4.6-5"/>`)
	iconFileText    = workIcon(`<path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5"/><path d="M9 13h6M9 17h4"/>`)
	iconShieldCheck = workIcon(`<path d="M12 3 5 6v5.5c0 4.3 3 8 7 9.5 4-1.5 7-5.2 7-9.5V6z"/><path d="m9 12 2.2 2.2L15.2 10"/>`)
	iconX           = workIcon(`<path d="M6 6l12 12M18 6 6 18"/>`)
	iconBug         = workIcon(`<rect x="8" y="7" width="8" height="12" rx="4"/><path d="M12 7V4M9.5 5.5 8 4M14.5 5.5 16 4M4 12h4M16 12h4M5 18l3-2M19 18l-3-2M5 7l3 2M19 7l-3 2"/>`)
	iconWorkflow    = workIcon(`<rect x="3" y="3" width="7" height="7" rx="1.5"/><rect x="14" y="14" width="7" height="7" rx="1.5"/><path d="M6.5 10v3.5A2.5 2.5 0 0 0 9 16h5"/>`)
	iconGitPull     = workIcon(`<circle cx="6" cy="6" r="2.5"/><circle cx="6" cy="18" r="2.5"/><circle cx="18" cy="18" r="2.5"/><path d="M6 8.5v7M18 15.5V9a2 2 0 0 0-2-2h-4"/><path d="m14 5-2 2 2 2"/>`)
	iconIssue       = workIcon(`<circle cx="12" cy="12" r="9"/><circle cx="12" cy="12" r="1.6"/>`)
	iconReports     = workIcon(`<path d="M4 20V10M10 20V4M16 20v-7M22 20H2"/>`)
	iconExternal    = workIcon(`<path d="M14 4h6v6"/><path d="M20 4 11 13"/><path d="M18 14v4a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h4"/>`)
	iconAt          = workIcon(`<circle cx="12" cy="12" r="4"/><path d="M16 8v5a3 3 0 0 0 6 0v-1a10 10 0 1 0-4 8"/>`)
)

// inboxKindIcon is an inbox item's leading mark.
func inboxKindIcon(kind service.InboxKind) *ui.SVG {
	switch kind {
	case service.InboxDecision:
		return iconCircleHelp
	case service.InboxBlocked:
		return iconCircleAlert
	case service.InboxReview:
		return iconCircleCheck
	case service.InboxBrief:
		return iconFileText
	case service.InboxApproval:
		return iconShieldCheck
	}
	return icons.Inbox
}
