package sshnode

import native "github.com/sailry/sailry-harness/sdk/native/node"

var _ native.SchemaExtension = module{}

const (
	sshProfilesDDL = `CREATE TABLE IF NOT EXISTS ssh_profiles (
    id TEXT PRIMARY KEY,
    user TEXT REFERENCES users(id),
    body BLOB NOT NULL,
    credential TEXT NOT NULL
);`
	sshTerminalsDDL = `CREATE TABLE IF NOT EXISTS terminals (
    id TEXT PRIMARY KEY,
    worktree TEXT REFERENCES worktrees(id) ON DELETE CASCADE,
    owner TEXT REFERENCES users(id),
    body BLOB NOT NULL
);`
)

func (module) SchemaDDL() []string { return []string{sshProfilesDDL, sshTerminalsDDL} }
