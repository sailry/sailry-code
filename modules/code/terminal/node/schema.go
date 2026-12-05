package terminalnode

import "github.com/sailry/sailry-harness/sdk/native/node"

var _ node.SchemaExtension = module{}

const (
	terminalsDDL = `CREATE TABLE IF NOT EXISTS terminals (
    id TEXT PRIMARY KEY,
    worktree TEXT REFERENCES worktrees(id) ON DELETE CASCADE,
    owner TEXT REFERENCES users(id),
    body BLOB NOT NULL
);`
	terminalSettingsDDL = `CREATE TABLE IF NOT EXISTS terminal_settings (
    singleton INTEGER PRIMARY KEY CHECK(singleton=1),
    body BLOB NOT NULL
);`
)

func (module) SchemaDDL() []string { return []string{terminalsDDL, terminalSettingsDDL} }
