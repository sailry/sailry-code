package databasesnode

import native "github.com/sailry/sailry-harness/sdk/native/node"

var _ native.SchemaExtension = (*module)(nil)

const databaseProfilesDDL = `CREATE TABLE IF NOT EXISTS database_profiles (
    id TEXT PRIMARY KEY,
    user TEXT REFERENCES users(id),
    body BLOB NOT NULL,
    password TEXT NOT NULL,
    password_target BLOB
);`

func (*module) SchemaDDL() []string { return []string{databaseProfilesDDL} }
