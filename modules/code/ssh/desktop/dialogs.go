package desktop

import (
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	ungroupedFolderOption = "__none__"

	sshAuthPassword   = protocol.SshAuthenticationPassword
	sshAuthPrivateKey = protocol.SshAuthentication("private_key")
	sshAuthKeyPath    = protocol.SshAuthentication("key_path")
	sshAuthAgent      = protocol.SshAuthentication("agent")
)

type connectionEditor struct {
	original       protocol.SshProfile
	name           string
	notes          string
	folder         string
	host           string
	port           string
	username       string
	authentication protocol.SshAuthentication
	password       string
	showPassword   bool
	privateKey     string
	passphrase     string
	showPassphrase bool
	keyFileName    string
	keyFileBytes   []byte
	pickingKey     bool
	sharingScope   string // "private" | "global" | "projects"
	projects       []protocol.ProjectID
}

func newConnectionEditor(profile *protocol.SshProfile, defaultFolder string) *connectionEditor {
	orig := protocol.SshProfile{
		ID:             protocol.NewSshID(),
		Port:           22,
		Folder:         strings.TrimSpace(defaultFolder),
		Authentication: protocol.SshAuthenticationPassword,
	}
	if profile != nil {
		orig = *profile
	}
	folder := strings.TrimSpace(orig.Folder)
	if folder == "" {
		folder = strings.TrimSpace(defaultFolder)
	}
	scope := "private"
	var projects []protocol.ProjectID
	if orig.Sharing != nil {
		switch orig.Sharing.Kind {
		case "global":
			scope = "global"
		case "projects":
			scope = "projects"
			if ids, ok := protocol.DataAs[[]protocol.ProjectID](orig.Sharing.Data); ok {
				projects = slices.Clone(ids)
			}
		}
	}
	auth := orig.Authentication
	if auth == "" {
		auth = protocol.SshAuthenticationPassword
	}
	return &connectionEditor{
		original:       orig,
		name:           orig.Name,
		notes:          orig.Notes,
		folder:         folder,
		host:           orig.Host,
		port:           strconv.FormatUint(uint64(orig.Port), 10),
		username:       orig.Username,
		authentication: auth,
		sharingScope:   scope,
		projects:       projects,
	}
}

func (e *connectionEditor) clearSecrets() {
	if e == nil {
		return
	}
	e.password = ""
	e.privateKey = ""
	e.passphrase = ""
	clear(e.keyFileBytes)
	e.keyFileBytes = nil
	e.keyFileName = ""
}

func (e *connectionEditor) buildSavePayload() (protocol.CommandSaveSshPayload, error) {
	portNum, err := strconv.Atoi(strings.TrimSpace(e.port))
	if err != nil || portNum < 0 || portNum > 65535 {
		return protocol.CommandSaveSshPayload{}, invalid("invalid port")
	}
	var sharing *protocol.ConnectionSharing
	switch e.sharingScope {
	case "private", "":
		sharing = nil
	case "global":
		sharing = &protocol.ConnectionSharing{Kind: "global"}
	case "projects":
		if len(e.projects) == 0 {
			return protocol.CommandSaveSshPayload{}, invalid("invalid sharing")
		}
		seen := map[protocol.ProjectID]bool{}
		for _, id := range e.projects {
			if seen[id] {
				return protocol.CommandSaveSshPayload{}, invalid("invalid sharing")
			}
			seen[id] = true
		}
		sharing = &protocol.ConnectionSharing{Kind: "projects", Data: slices.Clone(e.projects)}
	default:
		return protocol.CommandSaveSshPayload{}, invalid("invalid sharing")
	}
	if e.authentication == sshAuthAgent && (e.original.Revision == 0 || e.original.Authentication != sshAuthAgent) {
		return protocol.CommandSaveSshPayload{}, invalid("unsupported authentication")
	}
	hasKeyFile := len(e.keyFileBytes) > 0
	if e.authentication == sshAuthKeyPath && !hasKeyFile &&
		(e.original.Revision == 0 || e.original.Authentication != sshAuthKeyPath) {
		return protocol.CommandSaveSshPayload{}, invalid("key file required")
	}
	changed := false
	switch e.authentication {
	case sshAuthPassword:
		changed = e.password != ""
	case sshAuthPrivateKey:
		changed = e.privateKey != ""
	case sshAuthKeyPath:
		changed = hasKeyFile
	}
	replace := e.original.Revision == 0 || e.original.Authentication != e.authentication || changed
	auth := e.authentication
	if auth == sshAuthKeyPath && hasKeyFile {
		auth = sshAuthPrivateKey
	}

	profile := e.original
	profile.Name = e.name
	profile.Notes = strings.TrimSpace(e.notes)
	profile.Folder = strings.TrimSpace(e.folder)
	profile.Host = e.host
	profile.Port = uint16(portNum)
	profile.Username = e.username
	profile.Authentication = auth
	profile.Sharing = sharing

	var cred *protocol.SshCredential
	if replace {
		switch e.authentication {
		case sshAuthPassword:
			cred = &protocol.SshCredential{
				Kind: "password",
				Data: protocol.SshCredentialPasswordPayload{Password: protocol.NewSecret(e.password)},
			}
		case sshAuthPrivateKey:
			var pass *protocol.Secret
			if e.passphrase != "" {
				s := protocol.NewSecret(e.passphrase)
				pass = &s
			}
			cred = &protocol.SshCredential{
				Kind: "private_key",
				Data: protocol.SshCredentialPrivateKeyPayload{Key: protocol.NewSecret(e.privateKey), Passphrase: pass},
			}
		case sshAuthKeyPath:
			var pass *protocol.Secret
			if e.passphrase != "" {
				s := protocol.NewSecret(e.passphrase)
				pass = &s
			}
			cred = &protocol.SshCredential{
				Kind: "private_key",
				Data: protocol.SshCredentialPrivateKeyPayload{Key: protocol.NewSecret(string(e.keyFileBytes)), Passphrase: pass},
			}
		}
	}

	return protocol.CommandSaveSshPayload{
		Profile:          profile,
		ExpectedRevision: e.original.Revision,
		Credential:       cred,
	}, nil
}

type confirmationDialog struct {
	titleKey   string
	messageKey string
	args       []any
	items      []string
	run        func(c *ui.Context)
}

type fileEditDialog struct {
	scope     fileScope
	action    string // "rename" | "new_file" | "new_directory"
	path      string
	directory string
	value     string
}

type transferDialogState struct {
	profile     protocol.SshProfile
	worktree    protocol.WorktreeID
	projectPath string
	remotePath  string
}

func (p *sshPage) hasDialogOpen() bool {
	return p.hostKeyRequired() != nil || p.confirmation != nil || p.editor != nil ||
		p.fileEdit != nil || p.transfer != nil || p.commandOpen
}

func (p *sshPage) hasModalRecovery() bool {
	if p.hostKeyRequired() != nil {
		return true
	}
	if p.confirmation != nil {
		return false
	}
	if p.editor != nil {
		return true
	}
	if p.fileEdit != nil {
		return false
	}
	return p.transfer != nil || p.commandOpen
}

func (p *sshPage) canCancelPending() bool {
	if p.pending == nil {
		return false
	}
	switch p.pending.task.commandKind() {
	case "run_ssh", "check_ssh", "open_ssh_terminal", "transfer_ssh":
		return true
	default:
		return false
	}
}

func (p *sshPage) hostKeyRequired() *protocol.SshOutcomeHostKeyRequiredPayload {
	if p.outcome == nil || p.outcome.Kind != "host_key_required" {
		return nil
	}
	payload, ok := protocol.DataAs[protocol.SshOutcomeHostKeyRequiredPayload](p.outcome.Data)
	if !ok {
		return nil
	}
	return &payload
}
