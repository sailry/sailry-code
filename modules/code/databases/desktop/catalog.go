package desktop

import (
	"slices"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type dbCatalog struct {
	profile  protocol.DatabaseProfile
	names    []string
	tables   map[string][]protocol.DatabaseTable
	expanded map[string]*bool
	loading  map[string]bool
	failed   map[string]bool
	database *string
	current  string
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
		cat.current = ""
	}
	if data.Kind == "databases" {
		if list, ok := protocol.DataAs[[]string](data.Data); ok {
			cat.names = slices.Clone(list)
		}
		return
	}
	if payload, ok := protocol.DataAs[protocol.DatabaseCatalogTablesPayload](data.Data); ok {
		cat.tables[payload.Database] = slices.Clone(payload.Tables)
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
