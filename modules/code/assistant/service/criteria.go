package assistant

import (
	"encoding/json"
	"errors"
	"strings"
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
