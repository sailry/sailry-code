package desktop

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// inlineSectionLabels are common brief/report section headings recognized when
// a model writes multiple sections into a single unbroken paragraph.
var inlineSectionLabels = []string{
	"验收标准", "接受标准", "交付要求", "审查范围", "任务范围", "执行范围", "排查范围", "改动范围", "注意事项", "限制条件", "风险与限制", "下一步",
	"Acceptance Criteria", "Next Steps", "Deliverables", "Constraints", "Findings", "Summary", "Background", "Scope", "Goals", "Goal", "Risks", "Output", "Next",
	"交付物", "目标", "背景", "范围", "约束", "要求", "交付", "输出", "标准", "总结", "结论", "结果", "发现", "风险", "问题", "后续", "计划", "做了", "没做", "未做",
}

// parseStructuredTaskSections parses raw task brief or report text into
// dynamic [{title, content}] sections when clearly structured. If the text is
// unstructured, ambiguous, or parsing would drop content, it returns (nil, false)
// so callers render the original text verbatim.
func parseStructuredTaskSections(raw string) ([]service.TaskSection, bool) {
	text := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	if text == "" {
		return nil, false
	}
	if secs, ok := parseJSONTaskSections(text); ok {
		return secs, true
	}
	if secs, ok := parseHeadingTaskSections(text); ok {
		return secs, true
	}
	if secs, ok := parseMultilineLabelSections(text); ok {
		return secs, true
	}
	if secs, ok := parseInlineLabelSections(text); ok {
		return secs, true
	}
	return nil, false
}

func parseJSONTaskSections(text string) ([]service.TaskSection, bool) {
	candidate := text
	if strings.HasPrefix(candidate, "```") && strings.HasSuffix(candidate, "```") {
		if nl := strings.IndexByte(candidate, '\n'); nl > 0 {
			inner := strings.TrimSpace(candidate[nl+1 : len(candidate)-3])
			if strings.HasPrefix(inner, "[") && strings.HasSuffix(inner, "]") {
				candidate = inner
			}
		}
	}
	if !strings.HasPrefix(candidate, "[") || !strings.HasSuffix(candidate, "]") {
		return nil, false
	}
	var items []service.TaskSection
	if err := json.Unmarshal([]byte(candidate), &items); err != nil || len(items) == 0 {
		return nil, false
	}
	out := make([]service.TaskSection, 0, len(items))
	titled := 0
	for _, it := range items {
		title := strings.TrimSpace(it.Title)
		content := strings.TrimSpace(it.Content)
		if content == "" {
			return nil, false
		}
		if title != "" {
			titled++
		}
		out = append(out, service.TaskSection{Title: title, Content: content})
	}
	if titled == 0 {
		return nil, false
	}
	return out, true
}

func parseHeadingTaskSections(text string) ([]service.TaskSection, bool) {
	lines := strings.Split(text, "\n")
	var sections []service.TaskSection
	var curTitle string
	var curLines []string
	titled := 0
	inFence := false

	flush := func() bool {
		body := strings.TrimSpace(strings.Join(curLines, "\n"))
		if curTitle != "" && body == "" {
			return false
		}
		if curTitle != "" || body != "" {
			sections = append(sections, service.TaskSection{Title: curTitle, Content: body})
		}
		curTitle = ""
		curLines = nil
		return true
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inFence = !inFence
			curLines = append(curLines, line)
			continue
		}
		if !inFence {
			if heading, ok := extractStandaloneHeading(trimmed); ok {
				if len(curLines) > 0 || curTitle != "" {
					if !flush() {
						return nil, false
					}
				}
				curTitle = heading
				titled++
				continue
			}
		}
		curLines = append(curLines, line)
	}
	if len(curLines) > 0 || curTitle != "" {
		if !flush() {
			return nil, false
		}
	}
	if titled < 2 && !(titled == 1 && len(sections) >= 2) {
		return nil, false
	}
	return sections, true
}

func extractStandaloneHeading(trimmed string) (string, bool) {
	if trimmed == "" {
		return "", false
	}
	if strings.HasPrefix(trimmed, "#") {
		hashes := 0
		for hashes < len(trimmed) && trimmed[hashes] == '#' {
			hashes++
		}
		if hashes >= 1 && hashes <= 4 && hashes < len(trimmed) && trimmed[hashes] == ' ' {
			title := strings.TrimSpace(strings.TrimRight(trimmed[hashes+1:], "#:： "))
			if isCleanSectionTitle(title) {
				return title, true
			}
		}
		return "", false
	}
	if len(trimmed) > 4 && strings.HasPrefix(trimmed, "**") && strings.HasSuffix(trimmed, "**") && !strings.Contains(trimmed[2:len(trimmed)-2], "**") {
		title := strings.TrimSpace(strings.TrimRight(trimmed[2:len(trimmed)-2], ":： "))
		if isCleanSectionTitle(title) {
			return title, true
		}
	}
	return "", false
}

func isCleanSectionTitle(title string) bool {
	if title == "" {
		return false
	}
	n := utf8.RuneCountInString(title)
	if n == 0 || n > 32 {
		return false
	}
	if strings.ContainsAny(title, "。！？!?;\n`") {
		return false
	}
	return true
}

func parseMultilineLabelSections(text string) ([]service.TaskSection, bool) {
	lines := strings.Split(text, "\n")
	var sections []service.TaskSection
	var curTitle string
	var curLines []string
	labeled := 0
	inFence := false

	flush := func() bool {
		body := strings.TrimSpace(strings.Join(curLines, "\n"))
		if curTitle != "" && body == "" {
			return false
		}
		if curTitle != "" || body != "" {
			sections = append(sections, service.TaskSection{Title: curTitle, Content: body})
		}
		curTitle = ""
		curLines = nil
		return true
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inFence = !inFence
			curLines = append(curLines, line)
			continue
		}
		if !inFence {
			if label, rest, ok := splitLeadingLineLabel(trimmed); ok {
				if len(curLines) > 0 || curTitle != "" {
					if !flush() {
						return nil, false
					}
				}
				curTitle = label
				labeled++
				if rest != "" {
					curLines = append(curLines, rest)
				}
				continue
			}
		}
		curLines = append(curLines, line)
	}
	if len(curLines) > 0 || curTitle != "" {
		if !flush() {
			return nil, false
		}
	}
	if labeled < 2 {
		return nil, false
	}
	return sections, true
}

func splitLeadingLineLabel(trimmed string) (label, rest string, ok bool) {
	if trimmed == "" || strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, ">") {
		return "", "", false
	}
	clean := trimmed
	if strings.HasPrefix(clean, "**") {
		if end := strings.Index(clean[2:], "**"); end > 0 {
			inner := clean[2 : 2+end]
			after := strings.TrimSpace(clean[4+end:])
			if strings.HasSuffix(inner, "：") || strings.HasSuffix(inner, ":") {
				lbl := strings.TrimSpace(strings.TrimRight(inner, ":："))
				if isShortLabel(lbl) {
					return lbl, after, true
				}
			}
			if strings.HasPrefix(after, "：") || strings.HasPrefix(after, ":") {
				lbl := strings.TrimSpace(inner)
				if isShortLabel(lbl) {
					return lbl, strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(after, "："), ":")), true
				}
			}
		}
	}
	sepIdx := -1
	sepLen := 0
	for i, r := range clean {
		if r == '：' || r == ':' {
			sepIdx = i
			sepLen = utf8.RuneLen(r)
			break
		}
	}
	if sepIdx <= 0 {
		return "", "", false
	}
	candidate := strings.TrimSpace(clean[:sepIdx])
	after := clean[sepIdx+sepLen:]
	// Reject URLs (http://) or timestamps (12:30).
	if strings.HasPrefix(after, "//") || (len(after) > 0 && after[0] >= '0' && after[0] <= '9' && clean[sepIdx] == ':') {
		return "", "", false
	}
	if !isShortLabel(candidate) {
		return "", "", false
	}
	return candidate, strings.TrimSpace(after), true
}

func isShortLabel(s string) bool {
	if s == "" {
		return false
	}
	n := utf8.RuneCountInString(s)
	if n == 0 || n > 14 {
		return false
	}
	if strings.ContainsAny(s, "。，,.;；！？!?/\\()`[]{}<>=") {
		return false
	}
	for _, r := range s {
		if unicode.IsDigit(r) && n <= 2 {
			return false
		}
	}
	return true
}

type inlineLabelHit struct {
	start     int
	bodyStart int
	label     string
}

func parseInlineLabelSections(text string) ([]service.TaskSection, bool) {
	if strings.Contains(text, "```") {
		return nil, false
	}
	var hits []inlineLabelHit
	for i := 0; i < len(text); {
		if i == 0 || isInlineLabelBoundary(text, i) {
			j := i
			for j < len(text) && (text[j] == ' ' || text[j] == '\t' || text[j] == '\n') {
				j++
			}
			if hit, matched := matchInlineSectionLabel(text, j); matched {
				hits = append(hits, hit)
				i = hit.bodyStart
				continue
			}
		}
		_, sz := utf8.DecodeRuneInString(text[i:])
		if sz <= 0 {
			break
		}
		i += sz
	}
	if len(hits) < 2 {
		return nil, false
	}
	var out []service.TaskSection
	if lead := strings.TrimSpace(text[:hits[0].start]); lead != "" {
		out = append(out, service.TaskSection{Content: lead})
	}
	for idx, h := range hits {
		end := len(text)
		if idx+1 < len(hits) {
			end = hits[idx+1].start
		}
		body := strings.TrimSpace(text[h.bodyStart:end])
		if body == "" {
			return nil, false
		}
		out = append(out, service.TaskSection{Title: h.label, Content: body})
	}
	return out, len(out) >= 2
}

func isInlineLabelBoundary(text string, idx int) bool {
	if idx <= 0 || idx >= len(text) {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(text[:idx])
	switch r {
	case '。', '.', '！', '!', '？', '?', '；', ';', '\n':
		return true
	default:
		return false
	}
}

func matchInlineSectionLabel(text string, start int) (inlineLabelHit, bool) {
	if start >= len(text) {
		return inlineLabelHit{}, false
	}
	rest := text[start:]
	for _, lbl := range inlineSectionLabels {
		if !strings.HasPrefix(rest, lbl) {
			continue
		}
		after := rest[len(lbl):]
		colonLen := 0
		if strings.HasPrefix(after, "：") {
			colonLen = len("：")
		} else if strings.HasPrefix(after, ":") && !strings.HasPrefix(after, "://") {
			colonLen = 1
		}
		if colonLen == 0 {
			continue
		}
		return inlineLabelHit{
			start:     start,
			bodyStart: start + len(lbl) + colonLen,
			label:     lbl,
		}, true
	}
	return inlineLabelHit{}, false
}

// formatSectionContentForDisplay breaks long single-line semicolon-delimited
// Chinese clauses into clean bullet points while preserving every clause verbatim.
func formatSectionContentForDisplay(content string) string {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" || strings.Contains(trimmed, "\n") || strings.Contains(trimmed, "```") || len(trimmed) < 72 {
		return trimmed
	}
	if strings.Count(trimmed, "；") < 1 {
		return trimmed
	}
	rawParts := strings.Split(trimmed, "；")
	parts := make([]string, 0, len(rawParts))
	for _, part := range rawParts {
		if p := strings.TrimSpace(part); p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) < 2 {
		return trimmed
	}
	var b strings.Builder
	for i, p := range parts {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("- ")
		b.WriteString(p)
	}
	return b.String()
}

func sectionPlainPreview(md string) string {
	lines := strings.Split(strings.TrimSpace(md), "\n")
	parts := make([]string, 0, len(lines))
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "```") {
			continue
		}
		// Skip markdown table separator rows like "| --- | --- |".
		if strings.HasPrefix(line, "|") && strings.Trim(line, "|-: \t") == "" {
			continue
		}
		if strings.HasPrefix(line, "|") && strings.HasSuffix(line, "|") {
			cells := strings.Split(strings.Trim(line, "|"), "|")
			cleanCells := make([]string, 0, len(cells))
			for _, cell := range cells {
				if c := strings.TrimSpace(cell); c != "" {
					cleanCells = append(cleanCells, c)
				}
			}
			line = strings.Join(cleanCells, " · ")
		}
		line = strings.TrimLeft(line, "#>* ")
		line = strings.ReplaceAll(line, "**", "")
		line = strings.ReplaceAll(line, "`", "")
		if line != "" {
			parts = append(parts, line)
		}
	}
	return strings.Join(parts, "\n")
}

func sectionShouldFold(body, desc string, collapseDetails bool, idx int) bool {
	if desc != "" && body != "" && desc != body {
		return true
	}
	lines := strings.Count(body, "\n") + 1
	hasHeavyBlock := strings.Contains(body, "```") || strings.Contains(body, "\n|") || strings.HasPrefix(body, "|")
	if hasHeavyBlock || lines > 4 || utf8.RuneCountInString(body) > 150 {
		return true
	}
	return collapseDetails && idx > 0 && (lines > 3 || utf8.RuneCountInString(body) > 110)
}

func renderStructuredTaskSections(c *ui.Context, key string, sections []service.TaskSection, collapseDetails bool) {
	pal := theme.Of(c)
	faint := pal.HeadingInk()
	ui.Column(c.Key(key)).FillWidth().Gap(12).Margin(18, 0, 0, 0).Children(func() {
		for i, sec := range sections {
			title := strings.TrimSpace(sec.Title)
			desc := strings.TrimSpace(sec.Desc)
			body := formatSectionContentForDisplay(sec.Content)
			if body == "" && desc == "" {
				continue
			}
			if body == "" {
				body = desc
				desc = ""
			}
			secKey := fmt.Sprintf("sec-%d", i)
			if title == "" {
				ui.Column(c.Key(secKey)).FillWidth().Children(func() {
					kit.Markdown(c.Key("md"), flattenHeadings(body), kit.MarkdownProps{Variant: kit.MarkdownChat}).FillWidth()
				})
				continue
			}
			foldable := sectionShouldFold(body, desc, collapseDetails, i)
			if !foldable {
				ui.Column(c.Key(secKey)).FillWidth().Padding(10, 12).Gap(6).Radius(10).
					Background(pal.Foreground.Alpha(0.025)).Border(1, pal.Border.Alpha(0.75)).Children(func() {
					ui.Text(c.Key("title"), title).FontSize(14).FontWeight(500).TextColor(faint).SingleLine()
					kit.Markdown(c.Key("body"), flattenHeadings(body), kit.MarkdownProps{Variant: kit.MarkdownChat}).FillWidth()
				})
				continue
			}
			card := ui.Column(c.Key(secKey)).FillWidth().Padding(10, 12).Gap(6).Radius(10).
				Background(pal.Foreground.Alpha(0.025)).Border(1, pal.Border.Alpha(0.75))
			expanded := ui.Local(card, "expanded", func() bool { return false })
			card.Children(func() {
				chevron := icons.ChevronRight
				if *expanded {
					chevron = icons.ChevronDown
				}
				head := ui.ButtonBase(c.Key("head")).Label(title).Expanded(*expanded).FillWidth().MinWidth(0).
					Gap(8).AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer).
					OnClick(func() { *expanded = !*expanded })
				head.Children(func() {
					ui.Text(c.Key("title"), title).FontSize(14).FontWeight(500).TextColor(faint).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
					ui.Icon(c.Key("chevron"), chevron).FontSize(14).TextColor(faint).Shrink(0)
				})
				if *expanded {
					kit.Markdown(c.Key("body"), flattenHeadings(body), kit.MarkdownProps{Variant: kit.MarkdownChat}).FillWidth()
				} else {
					summary := desc
					if summary == "" {
						summary = sectionPlainPreview(body)
					}
					if summary != "" {
						previewBtn := ui.ButtonBase(c.Key("preview-btn")).Label(summary).FillWidth().MinWidth(0).
							Justify(ui.Start).Cursor(ui.CursorPointer).
							OnClick(func() { *expanded = true })
						previewBtn.Children(func() {
							ui.Text(c.Key("preview"), summary).FontSize(14).LineHeight(1.55).TextColor(pal.Foreground.Alpha(0.85)).
								FillWidth().MaxLines(4).Ellipsis("…")
						})
					}
				}
			})
		}
	})
}
