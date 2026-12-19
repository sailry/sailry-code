package desktop

import (
	"slices"
	"strconv"
	"strings"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type editorDraft struct {
	original      protocol.DatabaseProfile
	engine        string // "sqlite" | "mysql" | "postgres"
	method        string // "tcp" | "socket" | "ssh"
	tls           string // "disable" | "prefer" | "require"
	sshID         string
	folder        string
	name          string
	notes         string
	path          string
	host          string
	port          string
	database      string
	username      string
	password      string
	passwordShown bool
	readOnly      bool
	sharingScope  string // "private" | "global" | "projects"
	projects      []protocol.ProjectID
}

func newEditorDraft(profile *protocol.DatabaseProfile, defaultFolder string) *editorDraft {
	var orig protocol.DatabaseProfile
	if profile != nil {
		orig = cloneProfile(*profile)
	} else {
		orig = protocol.DatabaseProfile{
			ID:         protocol.NewDatabaseID(),
			Revision:   0,
			Name:       "",
			Folder:     defaultFolder,
			Connection: protocol.DatabaseConnection{Kind: "sqlite", Data: protocol.DatabaseConnectionSqlitePayload{}},
			ReadOnly:   true,
		}
	}
	ed := &editorDraft{
		original:     orig,
		engine:       profileEngine(orig),
		method:       "tcp",
		tls:          string(protocol.DatabaseTlsDisable),
		folder:       orig.Folder,
		name:         orig.Name,
		notes:        orig.Notes,
		port:         "3306",
		readOnly:     orig.ReadOnly,
		sharingScope: "private",
	}
	if ed.engine == "" {
		ed.engine = string(protocol.DatabaseEngineSqlite)
	}
	if ed.folder == "" {
		ed.folder = defaultFolder
	}
	switch orig.Connection.Kind {
	case "sqlite":
		if p, ok := protocol.DataAs[protocol.DatabaseConnectionSqlitePayload](orig.Connection.Data); ok {
			ed.path = p.Path
		}
	case "socket":
		ed.method = "socket"
		if p, ok := protocol.DataAs[protocol.DatabaseConnectionSocketPayload](orig.Connection.Data); ok {
			ed.path = p.Path
			ed.port = strconv.Itoa(int(p.Port))
			ed.database = p.Database
			ed.username = p.Username
		}
	case "ssh":
		ed.method = "ssh"
		if p, ok := protocol.DataAs[protocol.DatabaseConnectionSshPayload](orig.Connection.Data); ok {
			ed.host = p.Host
			ed.port = strconv.Itoa(int(p.Port))
			ed.database = p.Database
			ed.username = p.Username
			if p.Tls != "" {
				ed.tls = string(p.Tls)
			}
			if p.Ssh != (protocol.SshID{}) {
				ed.sshID = p.Ssh.String()
			}
		}
	case "network":
		ed.method = "tcp"
		if p, ok := protocol.DataAs[protocol.DatabaseConnectionNetworkPayload](orig.Connection.Data); ok {
			ed.host = p.Host
			ed.port = strconv.Itoa(int(p.Port))
			ed.database = p.Database
			ed.username = p.Username
			if p.Tls != "" {
				ed.tls = string(p.Tls)
			}
		}
	}
	if orig.Sharing != nil {
		switch orig.Sharing.Kind {
		case "global":
			ed.sharingScope = "global"
		case "projects":
			ed.sharingScope = "projects"
			if list, ok := protocol.DataAs[[]protocol.ProjectID](orig.Sharing.Data); ok {
				ed.projects = slices.Clone(list)
			}
		}
	}
	return ed
}

func (ed *editorDraft) switchEngine(next string) {
	if next != ed.engine && next != string(protocol.DatabaseEngineSqlite) {
		if ed.port == "" || ed.port == "3306" || ed.port == "5432" {
			if next == string(protocol.DatabaseEnginePostgres) {
				ed.port = "5432"
			} else {
				ed.port = "3306"
			}
		}
	}
	ed.engine = next
}

func (ed *editorDraft) buildProfile(sshChoices []sshChoice) (protocol.DatabaseProfile, error) {
	var sharing *protocol.ConnectionSharing
	switch ed.sharingScope {
	case "private", "":
		sharing = nil
	case "global":
		sharing = &protocol.ConnectionSharing{Kind: "global"}
	case "projects":
		if len(ed.projects) == 0 || len(ed.projects) > 128 {
			return protocol.DatabaseProfile{}, invalid("invalid sharing")
		}
		seen := make(map[protocol.ProjectID]struct{}, len(ed.projects))
		for _, id := range ed.projects {
			if _, dup := seen[id]; dup {
				return protocol.DatabaseProfile{}, invalid("invalid sharing")
			}
			seen[id] = struct{}{}
		}
		sharing = &protocol.ConnectionSharing{Kind: "projects", Data: slices.Clone(ed.projects)}
	default:
		return protocol.DatabaseProfile{}, invalid("invalid sharing")
	}

	var conn protocol.DatabaseConnection
	if ed.engine == string(protocol.DatabaseEngineSqlite) {
		conn = protocol.DatabaseConnection{
			Kind: "sqlite",
			Data: protocol.DatabaseConnectionSqlitePayload{Path: ed.path},
		}
	} else {
		var port uint16
		if ed.method == "socket" && ed.engine == string(protocol.DatabaseEngineMysql) {
			port = 3306
		} else {
			portText := strings.TrimSpace(ed.port)
			parsed, err := strconv.Atoi(portText)
			if err != nil || parsed < 0 || parsed > 65535 || portText == "" {
				return protocol.DatabaseProfile{}, invalid("invalid port")
			}
			port = uint16(parsed)
		}
		engine := protocol.DatabaseEngine(ed.engine)
		tlsMode := protocol.DatabaseTls(ed.tls)
		switch ed.method {
		case "socket":
			conn = protocol.DatabaseConnection{
				Kind: "socket",
				Data: protocol.DatabaseConnectionSocketPayload{
					Engine:   engine,
					Path:     strings.TrimSpace(ed.path),
					Port:     port,
					Database: ed.database,
					Username: ed.username,
				},
			}
		case "ssh":
			var matched protocol.SshID
			found := false
			for _, choice := range sshChoices {
				if choice.ID.String() == ed.sshID {
					matched = choice.ID
					found = true
					break
				}
			}
			if !found {
				return protocol.DatabaseProfile{}, invalid("SSH connection unavailable")
			}
			conn = protocol.DatabaseConnection{
				Kind: "ssh",
				Data: protocol.DatabaseConnectionSshPayload{
					Engine:   engine,
					Host:     strings.TrimSpace(ed.host),
					Port:     port,
					Database: ed.database,
					Username: ed.username,
					Tls:      tlsMode,
					Ssh:      matched,
				},
			}
		default:
			conn = protocol.DatabaseConnection{
				Kind: "network",
				Data: protocol.DatabaseConnectionNetworkPayload{
					Engine:   engine,
					Host:     strings.TrimSpace(ed.host),
					Port:     port,
					Database: ed.database,
					Username: ed.username,
					Tls:      tlsMode,
				},
			}
		}
	}

	out := cloneProfile(ed.original)
	out.Name = ed.name
	out.Notes = strings.TrimSpace(ed.notes)
	out.Folder = strings.TrimSpace(ed.folder)
	out.Connection = conn
	out.ReadOnly = ed.readOnly
	out.Sharing = sharing
	return out, nil
}
