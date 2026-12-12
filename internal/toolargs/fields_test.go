package toolargs

import (
	"encoding/json"
	"math"
	"testing"
)

func TestSafeInt(t *testing.T) {
	for _, tc := range []struct {
		value any
		want  int64
	}{
		{json.Number("9007199254740991"), 9007199254740991},
		{json.Number("-9007199254740991.0"), -9007199254740991},
		{json.Number("1.5e2"), 150},
		{float64(0), 0},
	} {
		if got, ok := SafeInt(tc.value); !ok || got != tc.want {
			t.Errorf("SafeInt(%v) = %d, %v", tc.value, got, ok)
		}
	}
	for _, v := range []any{
		json.Number("9007199254740992"), json.Number("-9007199254740992"),
		json.Number("9007199254740990.9"), json.Number("1.0000000000000001"),
		json.Number("1e-400"), json.Number("1e400"), json.Number("3/1"),
		math.NaN(), math.Inf(1), math.Inf(-1), float64(1 << 53), 0.5, "10", nil,
	} {
		if got, ok := SafeInt(v); ok {
			t.Errorf("SafeInt(%v) unexpectedly accepted %d", v, got)
		}
	}
}

func TestNonEmptyText(t *testing.T) {
	if !NonEmptyText(" value ") || NonEmptyText("  \t\n") || NonEmptyText(1) || NonEmptyText(nil) {
		t.Fatal("expected non-blank strings only")
	}
}
