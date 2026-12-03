package assistant

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxTaskSections         = 12
	maxTaskSectionTitle     = 120
	maxTaskSectionDescRunes = 200
	maxTaskSectionContent   = 8192
)

// TaskSection is one structured display section on a task card (e.g. goal,
// deliverables, findings, risks, next steps) with a dynamic author-chosen title,
// optional short summary (desc, <= 200 runes) shown by default, and full content
// revealed on click or read by downstream agents.
type TaskSection struct {
	Title   string `json:"title"`
	Desc    string `json:"desc,omitempty"`
	Content string `json:"content"`
}

// Sections stores a bounded list of TaskSection entries as canonical JSON so
// Item remains a comparable Go value type.
type Sections string

func SectionsOf(items []TaskSection) Sections {
	if len(items) == 0 {
		return ""
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return ""
	}
	return Sections(raw)
}

func (s Sections) IsZero() bool { return s == "" }

func (s Sections) Items() []TaskSection {
	if s == "" {
		return nil
	}
	var out []TaskSection
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil
	}
	return out
}

func (s Sections) Len() int { return len(s.Items()) }

func (s Sections) MarshalJSON() ([]byte, error) {
	items := s.Items()
	if items == nil {
		items = []TaskSection{}
	}
	return json.Marshal(items)
}

func (s *Sections) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" || trimmed == "[]" {
		*s = ""
		return nil
	}
	var items []TaskSection
	if err := json.Unmarshal(data, &items); err != nil {
		return err
	}
	clean := make([]TaskSection, 0, len(items))
	for _, it := range items {
		title := strings.TrimSpace(it.Title)
		desc := strings.TrimSpace(it.Desc)
		content := strings.TrimSpace(it.Content)
		if content == "" && desc == "" {
			continue
		}
		if content == "" {
			content = desc
			desc = ""
		}
		clean = append(clean, TaskSection{Title: title, Desc: desc, Content: content})
	}
	*s = SectionsOf(clean)
	return nil
}

// NormalizeSections trims and validates structured task sections.
func NormalizeSections(in []TaskSection) ([]TaskSection, error) {
	var out []TaskSection
	for _, sec := range in {
		title := strings.TrimSpace(sec.Title)
		desc := strings.TrimSpace(strings.ReplaceAll(sec.Desc, "\r\n", "\n"))
		content := strings.TrimSpace(strings.ReplaceAll(sec.Content, "\r\n", "\n"))
		if title == "" && desc == "" && content == "" {
			continue
		}
		if content == "" && desc != "" {
			content = desc
			desc = ""
		}
		if content == "" {
			return nil, errors.New("section content is required")
		}
		if len(title) > maxTaskSectionTitle {
			return nil, fmt.Errorf("section title exceeds %d bytes", maxTaskSectionTitle)
		}
		if len(content) > maxTaskSectionContent {
			return nil, fmt.Errorf("section content exceeds %d bytes", maxTaskSectionContent)
		}
		if strings.ContainsFunc(title, func(r rune) bool { return unicode.IsControl(r) }) {
			return nil, errors.New("section title contains control characters")
		}
		if strings.ContainsFunc(desc, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) {
			return nil, errors.New("section desc contains control characters")
		}
		if strings.ContainsFunc(content, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) {
			return nil, errors.New("section content contains control characters")
		}
		if utf8.RuneCountInString(desc) > maxTaskSectionDescRunes {
			runes := []rune(desc)
			desc = strings.TrimSpace(string(runes[:maxTaskSectionDescRunes-1])) + "…"
		}
		out = append(out, TaskSection{Title: title, Desc: desc, Content: content})
		if len(out) > maxTaskSections {
			return nil, fmt.Errorf("sections exceed maximum of %d", maxTaskSections)
		}
	}
	return out, nil
}
