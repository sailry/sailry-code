package desktop

import (
	"slices"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// Catalog order is not stable across refreshes. Keep each name component
// separate so punctuation in a database, schema or table cannot alias a row.
type catalogKey struct {
	kind, database, schema, table string
}

func databaseKey(name string) catalogKey {
	return catalogKey{kind: "database", database: name}
}

func tableKey(db string, t protocol.DatabaseTable) catalogKey {
	return catalogKey{kind: "table", database: db, schema: t.Schema, table: t.Name}
}

type dbCatalog struct {
	profile  protocol.DatabaseProfile
	names    []string
	tables   map[string][]protocol.DatabaseTable
	expanded map[string]*bool
	loading  map[string]bool
	failed   map[string]bool
	database *string
	current  catalogKey
}

func newDBCatalog(profile protocol.DatabaseProfile) *dbCatalog {
	return &dbCatalog{
		profile:  profile,
		tables:   map[string][]protocol.DatabaseTable{},
		expanded: map[string]*bool{},
		loading:  map[string]bool{},
		failed:   map[string]bool{},
	}
}

func (cat *dbCatalog) isLoading() bool {
	return len(cat.loading) > 0
}

func (cat *dbCatalog) expandState(name string) *bool {
	if b, ok := cat.expanded[name]; ok {
		return b
	}
	v := false
	cat.expanded[name] = &v
	return &v
}

func (cat *dbCatalog) isExpanded(name string) bool {
	b, ok := cat.expanded[name]
	return ok && *b
}

func (cat *dbCatalog) setExpanded(name string, open bool) {
	b := cat.expandState(name)
	*b = open
}

func (cat *dbCatalog) expandedNames() []string {
	var out []string
	for _, name := range cat.names {
		if cat.isExpanded(name) {
			out = append(out, name)
		}
	}
	for name, b := range cat.expanded {
		if b != nil && *b && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

func (cat *dbCatalog) applyCatalog(data protocol.DatabaseCatalog, reset bool) {
	if reset {
		cat.tables = map[string][]protocol.DatabaseTable{}
		cat.names = nil
		cat.expanded = map[string]*bool{}
		cat.current = catalogKey{}
	}
	if data.Kind == "databases" {
		if list, ok := protocol.DataAs[[]string](data.Data); ok {
			cat.names = slices.Clone(list)
			if !slices.Contains(list, cat.current.database) {
				cat.current = catalogKey{}
			}
		}
		return
	}
	if payload, ok := protocol.DataAs[protocol.DatabaseCatalogTablesPayload](data.Data); ok {
		cat.tables[payload.Database] = slices.Clone(payload.Tables)
		if key := cat.current; key.kind == "table" && key.database == payload.Database && !slices.ContainsFunc(payload.Tables, func(t protocol.DatabaseTable) bool {
			return tableKey(payload.Database, t) == key
		}) {
			cat.current = catalogKey{}
		}
		if !slices.Contains(cat.names, payload.Database) {
			cat.names = append(cat.names, payload.Database)
		}
	}
}

func tableDisplayLabel(dbName string, table protocol.DatabaseTable) string {
	if table.Schema == "main" || table.Schema == dbName || table.Schema == "" {
		return table.Name
	}
	return table.Schema + "." + table.Name
}
