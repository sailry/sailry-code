package document

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// SaveCopy hands a complete, closed file to the system picker. Failed or
// cancelled transfers never reach the picker. The picker owns its copy.
func SaveCopy(ctx context.Context, name string, write func(io.Writer) error, save func(string, string) (string, error)) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	base := filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	if !filepath.IsLocal(base) || base == "." || strings.ContainsRune(base, 0) {
		return "", ErrUnavailable
	}
	file, err := os.CreateTemp("", "sailry-export-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	if err = errors.Join(write(file), file.Close(), ctx.Err()); err != nil {
		return "", err
	}
	return save(file.Name(), base)
}
