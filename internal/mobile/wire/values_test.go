package wire

import (
	"encoding/json"
	"math"
	"testing"
)

func TestIntegerKeepsExactRevision(t *testing.T) {
	const large = 9007199254740993
	for _, raw := range []any{json.Number("9007199254740993"), int64(large)} {
		if n, ok := Integer(raw); !ok || n != large {
			t.Fatalf("bad revision: %v %t", n, ok)
		}
	}
	for _, raw := range []any{nil, "1", 1.5, math.NaN(), math.Inf(1), json.Number("9223372036854775808"), json.Number("0.5")} {
		if n, ok := Integer(raw); ok || n != 0 {
			t.Fatalf("invalid number %v became %v %t", raw, n, ok)
		}
	}
}

func TestEffortLabel(t *testing.T) {
	for _, tc := range []struct {
		value any
		want  string
	}{
		{"default", "default"}, {"none", "none"}, {"high", "high"}, {"persistent", ""},
		{nil, ""}, {Object{}, ""}, {Object{"budget": 1.5}, ""}, {Object{"budget": int64(1) << 32}, ""},
		{Object{"budget": json.Number("4096")}, "4096"}, {Object{"budget": -1}, "-1"},
	} {
		if got := EffortLabel(tc.value); got != tc.want {
			t.Errorf("EffortLabel(%v) = %q, want %q", tc.value, got, tc.want)
		}
	}
}
