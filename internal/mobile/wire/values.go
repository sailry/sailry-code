package wire

import (
	"slices"
	"strconv"

	"github.com/sailry/sailry-harness/sdk/mobile"
)

// Integer delegates revision and size validation to the shared SDK.
func Integer(value any) (int64, bool) { return mobile.Integer(value) }

// EffortLabel uses the same vocabulary in model settings, chat and contacts.
// Keep the original union value for commands, including numeric budgets.
func EffortLabel(value any) string {
	switch v := value.(type) {
	case string:
		switch v {
		case "default", "none", "minimal", "low", "medium", "high", "xhigh", "max":
			return v
		}
	case Object:
		if n, ok := Integer(v["budget"]); ok && int64(int32(n)) == n {
			return strconv.FormatInt(n, 10)
		}
	}
	return ""
}

type Effort struct {
	Label string
	Value any
}

// Efforts filters the host default and duplicate levels from a picker.
func Efforts(model Object) []Effort {
	values, _ := model["efforts"].([]any)
	var result []Effort
	for _, value := range values {
		name := EffortLabel(value)
		if name == "" || name == "default" || slices.ContainsFunc(result, func(e Effort) bool { return e.Label == name }) {
			continue
		}
		result = append(result, Effort{name, value})
	}
	return result
}
