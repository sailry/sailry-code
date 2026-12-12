// Package toolargs validates scalar fields shared by connection tools.
package toolargs

import (
	"encoding/json"
	"math"
	"math/big"
	"strings"
)

// SafeInt accepts JSON integers in the exactly representable JavaScript range.
func SafeInt(v any) (int64, bool) {
	const maxSafe = (1 << 53) - 1
	switch n := v.(type) {
	case json.Number:
		if i, err := n.Int64(); err == nil && i >= -maxSafe && i <= maxSafe {
			return i, true
		}
		// A float conversion can round a fraction to an integer, including
		// an adjacent revision. Preserve exponent notation without rounding.
		if !json.Valid([]byte(n)) {
			return 0, false
		}
		if exact, ok := new(big.Rat).SetString(string(n)); ok && exact.IsInt() && exact.Num().IsInt64() {
			i := exact.Num().Int64()
			if i >= -maxSafe && i <= maxSafe {
				return i, true
			}
		}
	case float64:
		if !math.IsNaN(n) && !math.IsInf(n, 0) && math.Trunc(n) == n && n >= -maxSafe && n <= maxSafe {
			return int64(n), true
		}
	}
	return 0, false
}

// NonEmptyText reports whether a tool field contains non-whitespace text.
func NonEmptyText(v any) bool {
	s, ok := v.(string)
	return ok && strings.TrimSpace(s) != ""
}
