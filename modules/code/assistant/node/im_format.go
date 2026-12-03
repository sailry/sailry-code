package assistantnode

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
)

var (
	imInternalLinkRe = regexp.MustCompile(`\[([^\]]+)\]\((sailry(?:-[a-z0-9]+)?:[^)\s]+)\)`)
	imHTTPLinkRe     = regexp.MustCompile(`\[([^\]]+)\]\((https?://[^)\s]+)\)`)
	imBoldRe         = regexp.MustCompile(`\*\*([^*\n]+)\*\*`)
	imHeadingRe      = regexp.MustCompile(`(?m)^#{1,6}\s+`)
	imMultiBlankRe   = regexp.MustCompile(`\n{3,}`)
)

// formatIMPlainText converts Desktop-oriented Markdown replies (such as
// [#T-2](sailry-task://2), ```tasks blocks, and ```card JSON blocks) into clean
// plain text suitable for external IM channels (WeChat, Feishu, DingTalk,
// WeCom, Telegram, Slack, Discord).
func formatIMPlainText(text string, lookupTask func(uint64) (assistant.Item, bool)) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	text = replaceIMFencedBlocks(text, lookupTask)
	text = imInternalLinkRe.ReplaceAllString(text, "$1")
	text = imHTTPLinkRe.ReplaceAllStringFunc(text, func(match string) string {
		parts := imHTTPLinkRe.FindStringSubmatch(match)
		if len(parts) != 3 {
			return match
		}
		label := strings.TrimSpace(parts[1])
		href := strings.TrimSpace(parts[2])
		if label == "" || label == href {
			return href
		}
		return label + " (" + href + ")"
	})
	text = imBoldRe.ReplaceAllString(text, "$1")
	text = imHeadingRe.ReplaceAllString(text, "")
	text = imMultiBlankRe.ReplaceAllString(text, "\n\n")
	return strings.TrimSpace(text)
}

func replaceIMFencedBlocks(text string, lookupTask func(uint64) (assistant.Item, bool)) string {
	lines := strings.Split(text, "\n")
	var out []string
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(trimmed, "```") {
			out = append(out, lines[i])
			continue
		}
		lang := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(trimmed, "```")))
		end := -1
		for j := i + 1; j < len(lines); j++ {
			if strings.HasPrefix(strings.TrimSpace(lines[j]), "```") {
				end = j
				break
			}
		}
		if end < 0 {
			out = append(out, lines[i])
			continue
		}
		body := strings.Join(lines[i+1:end], "\n")
		switch lang {
		case "tasks":
			if rendered := renderIMTasksBlock(body, lookupTask); rendered != "" {
				out = append(out, rendered)
			}
		case "card", assistant.LeadReportBlock:
			if rendered := renderIMCardBlock(body); rendered != "" {
				out = append(out, rendered)
			}
		default:
			out = append(out, lines[i:end+1]...)
		}
		i = end
	}
	return strings.Join(out, "\n")
}

func renderIMTasksBlock(code string, lookupTask func(uint64) (assistant.Item, bool)) string {
	fields := strings.FieldsFunc(code, func(r rune) bool {
		return unicode.IsSpace(r) || r == ',' || r == ';' || r == '|'
	})
	seen := make(map[uint64]bool, len(fields))
	var lines []string
	for _, tok := range fields {
		id, ok := parseIMTaskToken(tok)
		if !ok || seen[id] {
			continue
		}
		seen[id] = true
		if lookupTask != nil {
			if item, found := lookupTask(id); found {
				line := fmt.Sprintf("• #T-%d [%s] %s", item.ID, imTaskStatusLabel(item), compactLine(item.Title, 80))
				lines = append(lines, strings.TrimSpace(line))
				continue
			}
		}
		lines = append(lines, fmt.Sprintf("• #T-%d", id))
	}
	return strings.Join(lines, "\n")
}

func parseIMTaskToken(raw string) (uint64, bool) {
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

func imTaskStatusLabel(item assistant.Item) string {
	if strings.TrimSpace(item.NeedsInput) != "" {
		return "待回复"
	}
	if item.NeedsOwnerReview() {
		return "待验收"
	}
	switch item.Status {
	case assistant.Todo:
		return "待处理"
	case assistant.InProgress:
		return "进行中"
	case assistant.InReview:
		return "审核中"
	case assistant.Done:
		return "已完成"
	case assistant.Cancelled:
		return "已取消"
	default:
		return string(item.Status)
	}
}

func renderIMCardBlock(raw string) string {
	var card struct {
		Title   string `json:"title"`
		Summary string `json:"summary"`
		Detail  string `json:"detail"`
		Rows    []struct {
			Code   string `json:"code"`
			Title  string `json:"title"`
			Status string `json:"status"`
		} `json:"rows"`
		Items []struct {
			Title  string `json:"title"`
			Status string `json:"status"`
		} `json:"items"`
	}
	if json.Unmarshal([]byte(raw), &card) != nil {
		return strings.TrimSpace(raw)
	}
	var lines []string
	if title := strings.TrimSpace(card.Title); title != "" {
		lines = append(lines, title)
	}
	if summary := strings.TrimSpace(card.Summary); summary != "" {
		lines = append(lines, summary)
	} else if detail := strings.TrimSpace(card.Detail); detail != "" {
		lines = append(lines, detail)
	}
	for _, r := range card.Rows {
		parts := []string{}
		if c := strings.TrimSpace(r.Code); c != "" {
			parts = append(parts, c)
		}
		if st := strings.TrimSpace(r.Status); st != "" {
			parts = append(parts, "["+st+"]")
		}
		if t := strings.TrimSpace(r.Title); t != "" {
			parts = append(parts, t)
		}
		if len(parts) > 0 {
			lines = append(lines, "• "+strings.Join(parts, " "))
		}
	}
	for _, it := range card.Items {
		parts := []string{}
		if st := strings.TrimSpace(it.Status); st != "" {
			parts = append(parts, "["+st+"]")
		}
		if t := strings.TrimSpace(it.Title); t != "" {
			parts = append(parts, t)
		}
		if len(parts) > 0 {
			lines = append(lines, "• "+strings.Join(parts, " "))
		}
	}
	return strings.Join(lines, "\n")
}
