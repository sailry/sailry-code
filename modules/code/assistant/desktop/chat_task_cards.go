package desktop

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const maxTasksBlockRows = 20

// parseTaskBlockIDs extracts deduplicated task IDs from a fenced ```tasks block
// accepting tokens such as "T-2", "#T-2", "t-2", or "2".
func parseTaskBlockIDs(code string) []uint64 {
	fields := strings.FieldsFunc(code, func(r rune) bool {
		return unicode.IsSpace(r) || r == ',' || r == ';' || r == '|'
	})
	var ids []uint64
	seen := make(map[uint64]bool, len(fields))
	for _, token := range fields {
		id, ok := parseTaskToken(token)
		if !ok || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
		if len(ids) >= maxTasksBlockRows {
			break
		}
	}
	return ids
}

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

// parseTaskSchemeID parses sailry-task://<id> or sailry-task://T-<id>.
func parseTaskSchemeID(rawURL string) (uint64, bool) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(parsed.Scheme, "sailry-task") {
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
	return parseTaskToken(candidate)
}

func taskCardStatus(c *ui.Context, item service.Item, meta cardMeta) (string, view.CardTone) {
	if meta.WorkState == cardWorkAwaitingApproval || item.NeedsInput != "" {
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

func taskDotColor(item service.Item) ui.Color {
	switch {
	case item.NeedsInput != "":
		return ui.RGB(234, 179, 8)
	case item.Status == service.InProgress, item.Status == service.InReview:
		return ui.RGB(59, 130, 246)
	case item.Status == service.Done:
		return ui.RGB(34, 197, 94)
	default:
		return ui.RGB(148, 163, 184)
	}
}

func taskPriorityRank(item service.Item) int {
	if item.NeedsInput != "" {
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
	if item.NeedsInput != "" {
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

func taskEntityReferenceItems(items []service.Item, node protocol.NodeID, projectName func(protocol.ProjectID) string) []native.EntityReferenceItem {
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
			DotColor:    taskDotColor(item),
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
		meta, hasMeta := wb.projection.CardMeta[item.ID]
		if !hasMeta {
			meta = wb.cardMetadata(item)
		}
		status, tone := taskCardStatus(c, item, meta)
		row := view.CardRow{
			ID:         strconv.FormatUint(item.ID, 10),
			Code:       codeLabel,
			Title:      item.Title,
			Badge:      wb.projectNameFor(item.Project),
			Status:     status,
			StatusTone: tone,
			Open:       func() { router.openTaskItem(node, item.ID, item.Project.String()) },
		}
		if rec, hasRec := wb.data.recipient(item.Owner); hasRec {
			ownerRow := rec.recipientRow
			row.Avatar = func(ac *ui.Context, size float32) { renderAvatarAt(ac, ownerRow, size) }
		}
		rows = append(rows, row)
	}
	return rows
}

func registerChatTaskExtensions(assembly *native.Assembly, router *assistantLinkRouter) {
	assembly.RegisterMarkdownBlock("tasks", func(c *ui.Context, node protocol.NodeID, code string) bool {
		ids := parseTaskBlockIDs(code)
		if len(ids) == 0 {
			return false
		}
		(view.ActionCard{Rows: liveTaskRows(c, router, node, ids)}).Render(c.Key("tasks-strip"))
		return true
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
			return taskEntityReferenceItems(wb.items, node, wb.projectNameFor)
		},
	})
}
