package tasks

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
)

const (
	maxInputOptions    = 6
	maxInputOptionByte = 240
)

// InputOptions is a bounded JSON-array value container for structured
// owner-decision choices that keeps Item a comparable Go value type.
type InputOptions struct {
	n     uint8
	items [maxInputOptions]string
}

func (o InputOptions) IsZero() bool { return o.n == 0 }
func (o InputOptions) Len() int     { return int(o.n) }

// Slice returns a copy of the stored option labels.
func (o InputOptions) Slice() []string {
	if o.n == 0 {
		return nil
	}
	return append([]string(nil), o.items[:o.n]...)
}

// NormalizeInputOptions trims, validates, and case-insensitively deduplicates
// structured question options.
func NormalizeInputOptions(options []string) (InputOptions, error) {
	var out InputOptions
	if len(options) == 0 {
		return out, nil
	}
	seen := make(map[string]struct{}, len(options))
	for _, raw := range options {
		clean := strings.TrimSpace(raw)
		if clean == "" {
			continue
		}
		if len(clean) > maxInputOptionByte {
			return InputOptions{}, fmt.Errorf("option exceeds %d bytes", maxInputOptionByte)
		}
		if strings.IndexFunc(clean, unicode.IsControl) >= 0 {
			return InputOptions{}, fmt.Errorf("option must be single-line text without control characters")
		}
		key := strings.ToLower(clean)
		if _, dup := seen[key]; dup {
			continue
		}
		if int(out.n) >= maxInputOptions {
			return InputOptions{}, fmt.Errorf("too many options (max %d)", maxInputOptions)
		}
		seen[key] = struct{}{}
		out.items[out.n] = clean
		out.n++
	}
	return out, nil
}

func (o InputOptions) MarshalJSON() ([]byte, error) {
	if o.n == 0 {
		return []byte("null"), nil
	}
	return json.Marshal(o.items[:o.n])
}

func (o *InputOptions) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*o = InputOptions{}
		return nil
	}
	var raw []string
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return err
	}
	normalized, err := NormalizeInputOptions(raw)
	if err != nil {
		return err
	}
	*o = normalized
	return nil
}
