package desktop

import (
	"slices"
	"strings"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// Connected mirrors a saved row. Keep their positions distinct for Shift ranges.
type dbSidebarRowKey struct {
	id        protocol.DatabaseID
	connected bool
}

func (s *dbSidebar) allFolders(extra string) []string {
	seen := map[string]bool{}
	var folders []string
	add := func(raw string) {
		if f := strings.TrimSpace(raw); f != "" && !seen[f] {
			seen[f] = true
			folders = append(folders, f)
		}
	}
	for _, f := range s.customFolders {
		add(f)
	}
	for _, p := range s.owner.profiles {
		add(p.Folder)
	}
	add(extra)
	slices.Sort(folders)
	return folders
}

func (s *dbSidebar) forgetMissingProfiles(profiles []protocol.DatabaseProfile) {
	current := make(map[protocol.DatabaseID]struct{}, len(profiles))
	for _, p := range profiles {
		current[p.ID] = struct{}{}
	}
	for _, p := range s.owner.profiles {
		if _, exists := current[p.ID]; !exists {
			s.selection.Remove(dbSidebarRowKey{id: p.ID})
			s.selection.Remove(dbSidebarRowKey{id: p.ID, connected: true})
		}
	}
}

func dbEngineTag(engine string) string {
	switch strings.ToLower(engine) {
	case "postgres":
		return "PG"
	case "mysql":
		return "MySQL"
	case "sqlite":
		return "SQLite"
	default:
		return engine
	}
}

func matchesDBSearch(profile protocol.DatabaseProfile, query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	if strings.Contains(strings.ToLower(profile.Name), q) ||
		strings.Contains(strings.ToLower(profile.Notes), q) {
		return true
	}
	switch profile.Connection.Kind {
	case "sqlite":
		if p, ok := protocol.DataAs[protocol.DatabaseConnectionSqlitePayload](profile.Connection.Data); ok {
			return strings.Contains(strings.ToLower(p.Path), q)
		}
	case "socket":
		if p, ok := protocol.DataAs[protocol.DatabaseConnectionSocketPayload](profile.Connection.Data); ok {
			return strings.Contains(strings.ToLower(p.Path), q) ||
				strings.Contains(strings.ToLower(p.Database), q)
		}
	case "network":
		if p, ok := protocol.DataAs[protocol.DatabaseConnectionNetworkPayload](profile.Connection.Data); ok {
			return strings.Contains(strings.ToLower(p.Host), q) ||
				strings.Contains(strings.ToLower(p.Database), q)
		}
	case "ssh":
		if p, ok := protocol.DataAs[protocol.DatabaseConnectionSshPayload](profile.Connection.Data); ok {
			return strings.Contains(strings.ToLower(p.Host), q) ||
				strings.Contains(strings.ToLower(p.Database), q)
		}
	}
	return false
}
