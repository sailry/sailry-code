package desktop

import (
	"context"
	"errors"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const importKeyNoneOption = "__password__"

type sshImportEntry struct {
	host       sshImportHost
	selected   bool
	expanded   bool
	exists     bool
	notes      string
	keyPath    string
	keyName    string
	encrypted  bool
	passphrase string
	showPass   bool
	password   string
	showPwd    bool
	status     string // "" | "imported" | "failed"
	errMsg     string
}

type sshImportDialog struct {
	notifyEntry   func(int)
	scanDir       string
	pickingDir    bool
	scanning      bool
	scanErr       string
	keys          []sshImportKey
	entries       []sshImportEntry
	folder        string
	importing     bool
	importedCount int
	failedCount   int
}

func (d *sshImportDialog) clearSecrets() {
	if d == nil {
		return
	}
	for i := range d.entries {
		d.entries[i].passphrase = ""
		d.entries[i].password = ""
	}
}

func (d *sshImportDialog) selectedCount() int {
	n := 0
	for i := range d.entries {
		if d.entries[i].selected && d.entries[i].status != "imported" {
			n++
		}
	}
	return n
}

func (p *sshPage) openImportDialog() {
	defer p.publish()
	if p.locked() {
		return
	}
	p.closeDialog()
	dir := ""
	if d, _, _, err := defaultSSHDir(); err == nil {
		dir = d
	}
	dlg := &sshImportDialog{scanDir: dir, scanning: true}
	p.importDlg = dlg
	p.startSSHImportScan(dlg)
}

func (p *sshPage) pickImportDir(c *ui.Context, dlg *sshImportDialog) {
	defer p.publish()
	if p.importDlg != dlg || p.services.PickFolder == nil || dlg.pickingDir || dlg.importing || dlg.scanning || p.locked() {
		return
	}
	dlg.pickingDir = true
	p.goAsync(func() {
		dir, err := p.services.PickFolder(p.ctx)
		p.post(func(c *ui.Context) {
			dlg.pickingDir = false
			if p.importDlg != dlg {
				return
			}
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					dlg.scanErr = err.Error()
				}
				return
			}
			if trimmed := strings.TrimSpace(dir); trimmed != "" {
				dlg.scanDir = trimmed
				p.startSSHImportScan(dlg)
			}
		})
	})
}

func (p *sshPage) startSSHImportScan(dlg *sshImportDialog) {
	defer p.publish()
	if dlg == nil {
		return
	}
	dlg.scanning = true
	dlg.scanErr = ""
	dlg.entries = nil
	dlg.keys = nil
	dlg.importedCount = 0
	dlg.failedCount = 0
	targetDir := strings.TrimSpace(dlg.scanDir)
	scanner := p.scanSSH
	if scanner == nil {
		if targetDir != "" {
			scanner = func() (sshScanResult, error) {
				return scanCustomSSHDir(targetDir)
			}
		} else {
			scanner = scanDefaultLocalSSH
		}
	}
	p.goAsync(func() {
		res, err := scanner()
		p.post(func(c *ui.Context) {
			if p.importDlg != dlg {
				return
			}
			dlg.scanning = false
			if err != nil {
				dlg.scanErr = err.Error()
				return
			}
			if res.Dir != "" {
				dlg.scanDir = res.Dir
			}
			dlg.keys = res.Keys
			entries := make([]sshImportEntry, 0, len(res.Hosts))
			for _, host := range res.Hosts {
				exists := p.importHostExists(host)
				entries = append(entries, sshImportEntry{
					host:      host,
					selected:  !exists,
					exists:    exists,
					notes:     host.Notes,
					keyPath:   host.KeyPath,
					keyName:   host.KeyName,
					encrypted: host.KeyEncrypted,
				})
			}
			dlg.entries = entries
		})
	})
}

func (p *sshPage) importHostExists(host sshImportHost) bool {
	for _, existing := range p.profiles {
		if strings.EqualFold(existing.Name, host.Alias) {
			return true
		}
		if strings.EqualFold(existing.Host, host.Host) &&
			existing.Port == host.Port &&
			existing.Username == host.Username {
			return true
		}
	}
	return false
}

func (p *sshPage) runSSHImport(c *ui.Context, dlg *sshImportDialog) {
	defer p.publish()
	if p.importDlg != dlg || dlg.importing || dlg.scanning || p.locked() || p.services.Execute == nil || p.services.Prepare == nil {
		return
	}
	type importJob struct {
		index      int
		host       sshImportHost
		notes      string
		folder     string
		keyPath    string
		passphrase string
		password   string
	}
	folder := strings.TrimSpace(dlg.folder)
	var jobs []importJob
	for i := range dlg.entries {
		e := &dlg.entries[i]
		if !e.selected || e.status == "imported" {
			continue
		}
		e.status = ""
		e.errMsg = ""
		jobs = append(jobs, importJob{
			index:      i,
			host:       e.host,
			notes:      strings.TrimSpace(e.notes),
			folder:     folder,
			keyPath:    e.keyPath,
			passphrase: e.passphrase,
			password:   e.password,
		})
	}
	if len(jobs) == 0 {
		return
	}

	dlg.importing = true
	dlg.importedCount = 0
	dlg.failedCount = 0
	keyReadFailedMsg := i18n.T(c, "ssh_key_read_failed")
	importFailedMsg := i18n.T(c, "ssh_import_failed")

	p.goAsync(func() {
		imported, failed := 0, 0
		for _, job := range jobs {
			if p.ctx.Err() != nil {
				break
			}
			profile := protocol.SshProfile{
				ID:       protocol.NewSshID(),
				Name:     job.host.Alias,
				Notes:    job.notes,
				Folder:   job.folder,
				Host:     job.host.Host,
				Port:     job.host.Port,
				Username: job.host.Username,
			}
			var cred *protocol.SshCredential
			var errMsg string
			if job.keyPath != "" {
				keyBytes, err := readSSHPrivateKeyForImport(job.keyPath)
				if err != nil {
					errMsg = keyReadFailedMsg
				} else {
					var pass *protocol.Secret
					if job.passphrase != "" {
						s := protocol.NewSecret(job.passphrase)
						pass = &s
					}
					profile.Authentication = sshAuthPrivateKey
					cred = &protocol.SshCredential{
						Kind: "private_key",
						Data: protocol.SshCredentialPrivateKeyPayload{
							Key:        protocol.NewSecret(string(keyBytes)),
							Passphrase: pass,
						},
					}
					clear(keyBytes)
				}
			} else {
				profile.Authentication = sshAuthPassword
				cred = &protocol.SshCredential{
					Kind: "password",
					Data: protocol.SshCredentialPasswordPayload{
						Password: protocol.NewSecret(job.password),
					},
				}
			}
			job.passphrase = ""
			job.password = ""

			if errMsg == "" {
				cmd := protocol.Command{
					Kind: "save_ssh",
					Data: protocol.CommandSaveSshPayload{
						Profile:          profile,
						ExpectedRevision: 0,
						Credential:       cred,
					},
				}
				if _, err := p.services.Execute(p.ctx, p.services.Prepare(cmd)); err != nil {
					errMsg = err.Error()
					if errMsg == "" {
						errMsg = importFailedMsg
					}
				}
			}

			idx := job.index
			itemErr := errMsg
			if itemErr == "" {
				imported++
			} else {
				failed++
			}
			p.post(func(c *ui.Context) {
				if p.importDlg != dlg || idx < 0 || idx >= len(dlg.entries) {
					return
				}
				if itemErr == "" {
					dlg.entries[idx].status = "imported"
					dlg.entries[idx].selected = false
					dlg.entries[idx].exists = true
					dlg.entries[idx].passphrase = ""
					dlg.entries[idx].password = ""
					dlg.importedCount++
				} else {
					dlg.entries[idx].status = "failed"
					dlg.entries[idx].errMsg = itemErr
					dlg.failedCount++
				}
				if dlg.notifyEntry != nil {
					dlg.notifyEntry(idx)
				}
			})
		}

		finalImported, finalFailed := imported, failed
		p.post(func(c *ui.Context) {
			if p.importDlg != dlg {
				return
			}
			dlg.importing = false
			if finalImported > 0 {
				p.refresh(c)
				p.toast(c, "ssh-import", "info", i18n.T(c, "ssh_import_done", "count", finalImported))
			}
			if finalFailed == 0 && finalImported > 0 {
				p.closeDialog()
			}
		})
	})
}
