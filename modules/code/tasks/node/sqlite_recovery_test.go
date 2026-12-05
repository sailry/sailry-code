package tasksnode

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHasMigratedTasksSQLiteDetectsMigratedOrTursoFiles(t *testing.T) {
	t.Parallel()
	empty := t.TempDir()
	if hasMigratedTasksSQLite(empty) {
		t.Fatal("empty profile should not be flagged as migrated")
	}

	migratedDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(migratedDir, "assistant-work-items.json.migrated"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !hasMigratedTasksSQLite(migratedDir) {
		t.Fatal("expected .migrated marker to trigger fail-closed SQLite open")
	}

	tursoDir := t.TempDir()
	modDir := filepath.Join(tursoDir, "storage", "modules")
	if err := os.MkdirAll(modDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modDir, "sailry-code-tasks.turso"), []byte("db"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !hasMigratedTasksSQLite(tursoDir) {
		t.Fatal("expected existing .turso file to trigger fail-closed SQLite open")
	}
}
