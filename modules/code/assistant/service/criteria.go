package assistant

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode"
)

// Acceptance criteria are a task's checklist: one line a criterion, each
// checked on its own by the pre-review and the owner. They are entered as a
// list, never split out of prose.
const (
	maxCriteria      = 20
	maxCriterionByte = 500
)

// Criteria is a task's acceptance criteria held as one value, a criterion a
// line, so an Item stays comparable. JSON carries it as an array of strings.
type Criteria string

// Each line holds one criterion.
func criteriaOf(items []string) Criteria { return Criteria(strings.Join(items, "\n")) }

// Items are the criteria in their order, nil for none.
func (c Criteria) Items() []string {
	if c == "" {
		return nil
	}
	return strings.Split(string(c), "\n")
}

// Len is how many criteria there are.
func (c Criteria) Len() int {
	if c == "" {
		return 0
	}
	return strings.Count(string(c), "\n") + 1
}

func (c Criteria) IsZero() bool { return c == "" }

func (c Criteria) MarshalJSON() ([]byte, error) {
	items := c.Items()
	if items == nil {
		items = []string{}
	}
	return json.Marshal(items)
}

// Earlier board files stored free-form text. Preserve it across reads and
// subsequent array writes, including lines longer than today's input limit.
func (c *Criteria) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		var legacy string
		if err := json.Unmarshal(data, &legacy); err != nil {
			return err
		}
		*c = Criteria(legacy)
		return nil
	}
	var items []string
	if err := json.Unmarshal(data, &items); err != nil {
		return err
	}
	for _, item := range items {
		if strings.ContainsRune(item, '\n') {
			return errors.New("criterion contains a newline")
		}
	}
	*c = criteriaOf(items)
	return nil
}

// NormalizeCriteria trims each criterion and drops the empty ones. It fails
// for more than maxCriteria, one longer than maxCriterionByte, or one that
// breaks its line or carries control characters.
func NormalizeCriteria(criteria []string) ([]string, error) {
	var out []string
	for _, c := range criteria {
		if c = strings.TrimSpace(c); c != "" {
			out = append(out, c)
		}
	}
	if !validCriteria(out) {
		return nil, errors.New("invalid acceptance criteria")
	}
	return out, nil
}

func validCriteria(criteria []string) bool {
	if len(criteria) > maxCriteria {
		return false
	}
	for _, c := range criteria {
		if len(c) > maxCriterionByte || strings.ContainsFunc(c, unicode.IsControl) {
			return false
		}
	}
	return true
}

// CriteriaText writes criteria as a Markdown list, one line each, for a
// prompt or a message.
func CriteriaText(criteria []string) string {
	var b strings.Builder
	for i, c := range criteria {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("- ")
		b.WriteString(c)
	}
	return b.String()
}
