package desktop

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func parseTaskToken(raw string) (uint64, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimLeft(s, "#")
	if len(s) >= 2 && (s[0] == 'T' || s[0] == 't') && s[1] == '-' {
		s = s[2:]
	}
	if s == "" {
		return 0, false
	}
	id, err := strconv.ParseUint(s, 10, 64)
	if err != nil || id == 0 {
		return 0, false
	}
	return id, true
}

func extractTaskSchemeCandidate(rawURL string) (string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(parsed.Scheme, "sailry-task") {
		return "", false
	}
	candidate := strings.Trim(parsed.Host, "/")
	if candidate == "" {
		candidate = strings.Trim(parsed.Opaque, "/")
	}
	if candidate == "" {
		candidate = strings.Trim(parsed.Path, "/")
	}
	if candidate == "" {
		candidate = strings.TrimSpace(parsed.Fragment)
	}
	if slash := strings.IndexByte(candidate, '/'); slash >= 0 {
		candidate = candidate[:slash]
	}
	candidate = strings.TrimSpace(candidate)
	if candidate == "" {
		return "", false
	}
	return candidate, true
}

// parseTaskSchemeID parses sailry-task://<id> or sailry-task://T-<id>.
func parseTaskSchemeID(rawURL string) (uint64, bool) {
	candidate, ok := extractTaskSchemeCandidate(rawURL)
	if !ok {
		return 0, false
	}
	return parseTaskToken(candidate)
}

// parseTaskSchemeUUID parses sailry-task://<work-uuid> or sailry-task://#T-<work-uuid>.
func parseTaskSchemeUUID(rawURL string) (string, bool) {
	candidate, ok := extractTaskSchemeCandidate(rawURL)
	if !ok {
		return "", false
	}
	candidate = strings.TrimLeft(candidate, "#")
	if len(candidate) >= 2 && (candidate[0] == 'T' || candidate[0] == 't') && candidate[1] == '-' {
		candidate = candidate[2:]
	}
	var id protocol.RequestID
	if err := id.UnmarshalText([]byte(strings.TrimSpace(candidate))); err != nil || id == (protocol.RequestID{}) {
		return "", false
	}
	return id.String(), true
}

func resolveTaskSchemeItem(wb *workbench, node protocol.NodeID, rawURL string) (uint64, *service.Item, bool) {
	if id, ok := parseTaskSchemeID(rawURL); ok {
		if wb != nil {
			for i := range wb.items {
				item := &wb.items[i]
				if item.ID == id && (node == (protocol.NodeID{}) || item.Node == node) {
					return id, item, true
				}
			}
		}
		return id, nil, true
	}
	if uuidStr, ok := parseTaskSchemeUUID(rawURL); ok && wb != nil {
		for i := range wb.items {
			item := &wb.items[i]
			if node != (protocol.NodeID{}) && item.Node != node {
				continue
			}
			if (item.WorkID != (protocol.RequestID{}) && item.WorkID.String() == uuidStr) ||
				(item.Assignment != (protocol.SessionID{}) && item.Assignment.String() == uuidStr) {
				return item.ID, item, true
			}
		}
	}
	return 0, nil, false
}

// parseInboxSchemeID parses sailry-inbox://<id>, sailry-inbox://I-<id>, or sailry-inbox://#<id>.
func parseInboxSchemeID(rawURL string) (uint64, bool) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(parsed.Scheme, "sailry-inbox") {
		return 0, false
	}
	candidate := strings.Trim(parsed.Host, "/")
	if candidate == "" {
		candidate = strings.Trim(parsed.Opaque, "/")
	}
	if candidate == "" {
		candidate = strings.Trim(parsed.Path, "/")
	}
	if candidate == "" {
		candidate = strings.TrimSpace(parsed.Fragment)
	}
	if slash := strings.IndexByte(candidate, '/'); slash >= 0 {
		candidate = candidate[:slash]
	}
	candidate = strings.TrimLeft(strings.TrimSpace(candidate), "#")
	if len(candidate) >= 2 && (candidate[0] == 'I' || candidate[0] == 'i') && candidate[1] == '-' {
		candidate = candidate[2:]
	}
	if candidate == "" {
		return 0, false
	}
	id, err := strconv.ParseUint(candidate, 10, 64)
	if err != nil || id == 0 {
		return 0, false
	}
	return id, true
}

func taskCardStatus(c *ui.Context, item service.Item) (string, view.CardTone) {
	if itemNeedsOwnerAction(item) {
		return i18n.T(c, "assistant_contact_awaiting"), view.CardToneWarning
	}
	label := statusLabel(c, item.Status)
	switch item.Status {
	case service.InProgress, service.InReview:
		return label, view.CardToneInfo
	case service.Done:
		return label, view.CardToneSuccess
	default:
		return label, view.CardToneNeutral
	}
}

func taskDotColor(pal *theme.Palette, item service.Item) ui.Color {
	if pal != nil {
		switch {
		case item.NeedsOwnerAction():
			return pal.Warning
		case item.Status == service.InProgress, item.Status == service.InReview:
			return pal.Primary
		case item.Status == service.Done:
			return pal.Success
		default:
			return pal.MutedForeground
		}
	}
	switch {
	case item.NeedsOwnerAction():
		return theme.Tints[3][0]
	case item.Status == service.InProgress, item.Status == service.InReview:
		return theme.Tints[0][0]
	case item.Status == service.Done:
		return theme.Tints[2][0]
	default:
		return theme.Tints[0][0].Alpha(0.45)
	}
}

func taskPriorityRank(item service.Item) int {
	if item.NeedsOwnerAction() {
		return 0
	}
	switch item.Status {
	case service.InProgress:
		return 1
	case service.InReview:
		return 2
	case service.Todo:
		return 3
	case service.Done:
		return 4
	case service.Cancelled:
		return 5
	default:
		return 6
	}
}

func taskStatusBrief(item service.Item) string {
	if item.NeedsOwnerAction() {
		return "Needs reply"
	}
	switch item.Status {
	case service.Todo:
		return "To do"
	case service.InProgress:
		return "In progress"
	case service.InReview:
		return "In review"
	case service.Done:
		return "Done"
	case service.Cancelled:
		return "Cancelled"
	default:
		return string(item.Status)
	}
}

func compactTaskTitle(title string) string {
	title = strings.Join(strings.Fields(title), " ")
	runes := []rune(title)
	if len(runes) > 40 {
		return string(runes[:39]) + "…"
	}
	return title
}

func taskEntityReferenceItems(items []service.Item, node protocol.NodeID, projectName func(protocol.ProjectID) string, palettes ...*theme.Palette) []native.EntityReferenceItem {
	var pal *theme.Palette
	if len(palettes) > 0 {
		pal = palettes[0]
	}
	var matching []service.Item
	for _, item := range items {
		if item.ID == 0 || (node != (protocol.NodeID{}) && item.Node != node) {
			continue
		}
		matching = append(matching, item)
	}
	if len(matching) == 0 {
		return nil
	}
	slices.SortStableFunc(matching, func(a, b service.Item) int {
		if r := cmp.Compare(taskPriorityRank(a), taskPriorityRank(b)); r != 0 {
			return r
		}
		if r := cmp.Compare(b.UpdatedAt, a.UpdatedAt); r != 0 {
			return r
		}
		return cmp.Compare(b.ID, a.ID)
	})
	out := make([]native.EntityReferenceItem, 0, len(matching))
	for _, item := range matching {
		projName := ""
		if projectName != nil {
			projName = projectName(item.Project)
		}
		status := taskStatusBrief(item)
		summary := fmt.Sprintf("task=#T-%d status=%s", item.ID, status)
		if projName != "" {
			summary += " project=" + projName
		}
		if item.Owner != "" {
			summary += " owner=" + item.Owner
		}
		summary += " title=" + compactTaskTitle(item.Title)
		if runes := []rune(summary); len(runes) > 480 {
			summary = string(runes[:480])
		}
		out = append(out, native.EntityReferenceItem{
			Type:        "task",
			ID:          strconv.FormatUint(item.ID, 10),
			Project:     item.Project.String(),
			Label:       fmt.Sprintf("#T-%d %s", item.ID, compactTaskTitle(item.Title)),
			Description: status,
			Badge:       projName,
			Summary:     summary,
			Alias:       fmt.Sprintf("T-%d #T-%d %s", item.ID, item.ID, projName),
			DotColor:    taskDotColor(pal, item),
		})
	}
	return out
}

// liveTaskRows are task rows showing each card's current state on node.
func liveTaskRows(c *ui.Context, router *assistantLinkRouter, node protocol.NodeID, ids []uint64) []view.CardRow {
	wb := router.workbenchFor(node)
	byID := make(map[uint64]service.Item)
	if wb != nil {
		for _, item := range wb.items {
			if node == (protocol.NodeID{}) || item.Node == node {
				byID[item.ID] = item
			}
		}
	}
	rows := make([]view.CardRow, 0, len(ids))
	for _, id := range ids {
		codeLabel := "#T-" + strconv.FormatUint(id, 10)
		item, ok := byID[id]
		if !ok {
			rows = append(rows, view.CardRow{
				ID:    strconv.FormatUint(id, 10),
				Code:  codeLabel,
				Title: i18n.T(c, "unavailable"),
			})
			continue
		}
		status, tone := taskCardStatus(c, item)
		row := view.CardRow{
			ID:         strconv.FormatUint(item.ID, 10),
			Code:       codeLabel,
			Title:      item.Title,
			Badge:      wb.projectNameFor(item.Project),
			Status:     status,
			StatusTone: tone,
			Open:       func() { router.openTaskItem(node, item.ID, item.Project.String()) },
		}
		ownerKey := cmp.Or(item.ContactExecutor(), strings.TrimSpace(item.SourceGroup))
		if rec, hasRec := wb.data.recipient(ownerKey); hasRec {
			ownerRow := rec.recipientRow
			row.Avatar = func(ac *ui.Context, size float32) { renderAvatarAt(ac, ownerRow, size) }
		}
		rows = append(rows, row)
	}
	return rows
}

func taskLinkDecoration(c *ui.Context, router *assistantLinkRouter, node protocol.NodeID, dest string) (native.LinkDecoration, bool) {
	wb := router.workbenchFor(node)
	id, matched, ok := resolveTaskSchemeItem(wb, node, dest)
	if !ok || id == 0 {
		return native.LinkDecoration{}, false
	}
	p := theme.Of(c)
	codeLabel := "#T-" + strconv.FormatUint(id, 10)
	dec := native.LinkDecoration{
		Icon:    icons.Tasks,
		Color:   p.LinkInk(),
		Tooltip: codeLabel,
	}
	if wb == nil || matched == nil {
		return dec, true
	}
	item := *matched
	status, _ := taskCardStatus(c, item)
	switch {
	case item.Status == service.Done:
		dec.Icon, dec.Color = icons.CircleCheck, p.Success
	case itemNeedsOwnerAction(item):
		dec.Icon, dec.Color = icons.TriangleAlert, p.Warning
	case item.Status == service.InReview:
		dec.Icon, dec.Color = icons.Clock, p.LinkInk()
	default:
		dec.Icon, dec.Color = icons.Tasks, p.LinkInk()
	}
	title := compactTaskTitle(item.Title)
	if title != "" && status != "" {
		dec.Tooltip = fmt.Sprintf("%s %s · %s", codeLabel, title, status)
	} else if title != "" {
		dec.Tooltip = fmt.Sprintf("%s %s", codeLabel, title)
	} else if status != "" {
		dec.Tooltip = fmt.Sprintf("%s · %s", codeLabel, status)
	}
	return dec, true
}

func inboxLinkDecoration(c *ui.Context, router *assistantLinkRouter, node protocol.NodeID, dest string) (native.LinkDecoration, bool) {
	id, ok := parseInboxSchemeID(dest)
	if !ok {
		return native.LinkDecoration{}, false
	}
	p := theme.Of(c)
	dec := native.LinkDecoration{
		Icon:    icons.Inbox,
		Color:   p.LinkInk(),
		Tooltip: "#" + strconv.FormatUint(id, 10),
	}
	wb := router.workbenchFor(node)
	if wb == nil || (node != (protocol.NodeID{}) && wb.currentNode() != node) {
		return dec, true
	}
	for _, item := range wb.triage {
		if item.ID != id {
			continue
		}
		key := strings.TrimSpace(item.Ref.Key)
		title := compactTaskTitle(item.Title)
		switch {
		case key != "" && title != "" && key != title:
			dec.Tooltip = fmt.Sprintf("%s · %s", key, title)
		case key != "":
			dec.Tooltip = key
		case title != "":
			dec.Tooltip = fmt.Sprintf("#%d %s", item.ID, title)
		}
		switch item.Status {
		case service.TriagePromoted:
			dec.Icon, dec.Color = icons.Tasks, p.Success
		case service.TriageDismissed:
			dec.Color = p.MutedForeground
		}
		return dec, true
	}
	for _, inb := range wb.inbox {
		if inb.ID != id {
			continue
		}
		if title := compactTaskTitle(inb.Title); title != "" {
			dec.Tooltip = fmt.Sprintf("#%d %s", inb.ID, title)
		}
		switch {
		case inb.State == service.InboxResolved:
			dec.Icon, dec.Color = icons.CircleCheck, p.Success
		case inb.State == service.InboxDismissed:
			dec.Color = p.MutedForeground
		case inb.Kind == service.InboxApproval || inb.Kind == service.InboxBlocked || inb.Kind == service.InboxDecision:
			dec.Color = p.Warning
		}
		return dec, true
	}
	return dec, true
}

// Contact links name the directory in the authority and its ID in the path.
func parseBotSchemeKey(rawURL string) (string, bool) {
	trimmed := strings.TrimSpace(rawURL)
	scheme, rest, ok := strings.Cut(trimmed, ":")
	if !ok || !strings.EqualFold(scheme, "sailry-bot") {
		return "", false
	}
	candidate := strings.TrimLeft(rest, "/")
	if q := strings.IndexAny(candidate, "?#"); q >= 0 {
		candidate = candidate[:q]
	}
	candidate = strings.TrimSpace(candidate)
	if kind, rawID, found := strings.Cut(candidate, "/"); found {
		if kind != "role" && kind != "team" {
			return "", false
		}
		var id protocol.RoleID
		if err := id.UnmarshalText([]byte(rawID)); err != nil || id == (protocol.RoleID{}) {
			return "", false
		}
		return kind + ":" + id.String(), true
	}
	if candidate == "" || candidate == "role" || candidate == "team" {
		return "", false
	}
	if candidate == sailry || candidate == service.LeadBot {
		return sailry, true
	}
	if strings.HasPrefix(candidate, "role:") || strings.HasPrefix(candidate, "team:") {
		if strings.TrimSpace(candidate[5:]) == "" {
			return "", false
		}
		return candidate, true
	}
	return candidate, true
}

func resolveBotSchemeRecipient(wb *workbench, key string) (string, recipient, bool) {
	if wb == nil || key == "" {
		return "", recipient{}, false
	}
	if rec, ok := wb.data.recipient(key); ok {
		return key, rec, true
	}
	if !strings.HasPrefix(key, "role:") && !strings.HasPrefix(key, "team:") {
		if rec, ok := wb.data.recipient("role:" + key); ok {
			return "role:" + key, rec, true
		}
		if rec, ok := wb.data.recipient("team:" + key); ok {
			return "team:" + key, rec, true
		}
	}
	return "", recipient{}, false
}

func botLinkDecoration(c *ui.Context, router *assistantLinkRouter, node protocol.NodeID, dest string) (native.LinkDecoration, bool) {
	key, ok := parseBotSchemeKey(dest)
	if !ok {
		return native.LinkDecoration{}, false
	}
	p := theme.Of(c)
	icon := icons.Bot
	if strings.HasPrefix(key, "team:") {
		icon = icons.Users
	}
	dec := native.LinkDecoration{
		Icon:  icon,
		Color: p.LinkInk(),
	}
	wb := router.workbenchFor(node)
	if _, rec, found := resolveBotSchemeRecipient(wb, key); found {
		dec.Tooltip = rec.displayName(c)
	}
	return dec, true
}

// parseSessionSchemeID parses sailry-session://<uuid>.
func parseSessionSchemeID(rawURL string) (protocol.SessionID, bool) {
	trimmed := strings.TrimSpace(rawURL)
	scheme, rest, ok := strings.Cut(trimmed, ":")
	if !ok || !strings.EqualFold(scheme, "sailry-session") {
		return protocol.SessionID{}, false
	}
	candidate := strings.TrimLeft(rest, "/")
	if slash := strings.IndexByte(candidate, '/'); slash >= 0 {
		candidate = candidate[:slash]
	}
	if q := strings.IndexAny(candidate, "?#"); q >= 0 {
		candidate = candidate[:q]
	}
	var id protocol.SessionID
	if err := id.UnmarshalText([]byte(strings.TrimSpace(candidate))); err != nil || id == (protocol.SessionID{}) {
		return protocol.SessionID{}, false
	}
	return id, true
}

func sessionLinkDecoration(c *ui.Context, router *assistantLinkRouter, node protocol.NodeID, dest string) (native.LinkDecoration, bool) {
	id, ok := parseSessionSchemeID(dest)
	if !ok {
		return native.LinkDecoration{}, false
	}
	p := theme.Of(c)
	dec := native.LinkDecoration{
		Icon:  icons.Terminal,
		Color: p.LinkInk(),
	}
	wb := router.workbenchFor(node)
	if wb == nil || (node != (protocol.NodeID{}) && wb.currentNode() != node) {
		return dec, true
	}
	if s, found := wb.data.sessions[id]; found {
		if title := compactTaskTitle(s.Activity.Title); title != "" {
			dec.Tooltip = title
		}
	} else if s := wb.data.cardSessions[id]; s != nil {
		if title := compactTaskTitle(s.Activity.Title); title != "" {
			dec.Tooltip = title
		}
	}
	return dec, true
}

func decorateInlineLink(c *ui.Context, router *assistantLinkRouter, node protocol.NodeID, dest string) (*ui.SVG, ui.Color, string, bool) {
	scheme, _, ok := strings.Cut(strings.TrimSpace(dest), ":")
	if !ok || scheme == "" {
		return nil, ui.Color{}, "", false
	}
	var dec native.LinkDecoration
	var found bool
	switch strings.ToLower(scheme) {
	case "sailry-task":
		dec, found = taskLinkDecoration(c, router, node, dest)
	case "sailry-inbox":
		dec, found = inboxLinkDecoration(c, router, node, dest)
	case "sailry-bot":
		dec, found = botLinkDecoration(c, router, node, dest)
	case "sailry-session":
		dec, found = sessionLinkDecoration(c, router, node, dest)
	default:
		return nil, ui.Color{}, "", false
	}
	if !found {
		return nil, ui.Color{}, "", false
	}
	return dec.Icon, dec.Color, dec.Tooltip, true
}

func registerChatTaskExtensions(assembly *native.Assembly, router *assistantLinkRouter) {
	assembly.RegisterLinkDecoration("sailry-task", func(c *ui.Context, node protocol.NodeID, dest string) (native.LinkDecoration, bool) {
		return taskLinkDecoration(c, router, node, dest)
	})
	assembly.RegisterLinkDecoration("sailry-inbox", func(c *ui.Context, node protocol.NodeID, dest string) (native.LinkDecoration, bool) {
		return inboxLinkDecoration(c, router, node, dest)
	})
	assembly.RegisterLinkDecoration("sailry-bot", func(c *ui.Context, node protocol.NodeID, dest string) (native.LinkDecoration, bool) {
		return botLinkDecoration(c, router, node, dest)
	})
	assembly.RegisterLinkDecoration("sailry-session", func(c *ui.Context, node protocol.NodeID, dest string) (native.LinkDecoration, bool) {
		return sessionLinkDecoration(c, router, node, dest)
	})
	assembly.RegisterMarkdownBlock(service.LeadReportBlock, func(c *ui.Context, node protocol.NodeID, code string) bool {
		return renderLeadReport(c, router, node, code)
	})

	assembly.RegisterEntityReferenceProvider(native.EntityReferenceProvider{
		ID:    "tasks",
		Label: "assistant_board_preview",
		Key:   true,
		Icon:  assistantIcon,
		Alias: "task tasks t- 任务",
		Items: func(node protocol.NodeID) []native.EntityReferenceItem {
			wb := router.workbenchFor(node)
			if wb == nil {
				return nil
			}
			return taskEntityReferenceItems(wb.items, node, wb.projectNameFor, wb.lastPalette.Load())
		},
	})
}
