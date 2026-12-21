package desktop

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	cryptossh "golang.org/x/crypto/ssh"
)

func TestSSHImportBannerSVGsSupported(t *testing.T) {
	if u := sshImportBannerDarkSVG.Unsupported(); len(u) > 0 {
		t.Fatalf("sshImportBannerDarkSVG has unsupported features: %v", u)
	}
	if u := sshImportBannerLightSVG.Unsupported(); len(u) > 0 {
		t.Fatalf("sshImportBannerLightSVG has unsupported features: %v", u)
	}
}

func TestSSHImportHintCardRendersTextAndHandlesActions(t *testing.T) {
	cat := i18n.New(Locales)
	var sidebar sshSidebar
	imported := 0
	dismissed := 0
	cb := sshSidebarCallbacks{
		Import: func(*ui.Context) {
			imported++
		},
		DismissImportHint: func() {
			dismissed++
		},
	}

	tester := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		ui.Dynamic(func() { sidebar.renderImportHintCard(c, false, cb) })
	}, 360, 140, ui.TesterOptions{})
	defer tester.Close()
	tester.SetLocale("zh-CN")
	tester.Frame()

	title := cat.In("zh-CN", "ssh_import_card_title")
	desc := cat.In("zh-CN", "ssh_import_card_desc")
	if !tester.HasText(title) {
		t.Fatalf("expected import card title %q in rendered texts %v", title, tester.Texts())
	}
	if !tester.HasText(desc) {
		t.Fatalf("expected import card desc %q in rendered texts %v", desc, tester.Texts())
	}

	cardInfo, ok := tester.AccessByRole(ui.RoleButton, title)
	if !ok {
		t.Fatalf("missing import card button with label %q", title)
	}
	tester.ClickAt(ui.Point{X: cardInfo.Bounds.X + cardInfo.Bounds.W/2, Y: cardInfo.Bounds.Y + cardInfo.Bounds.H/2})
	tester.Frame()
	if imported != 1 {
		t.Fatalf("clicking import card invoked Import %d times, want 1", imported)
	}

	closeLabel := cat.In("zh-CN", "close")
	if closeLabel == "close" {
		closeLabel = i18n.In("zh-CN", "close")
	}
	dismissInfo, ok := tester.AccessByRole(ui.RoleButton, closeLabel)
	if !ok {
		t.Fatalf("missing dismiss button with label %q", closeLabel)
	}
	tester.ClickAt(ui.Point{X: dismissInfo.Bounds.X + dismissInfo.Bounds.W/2, Y: dismissInfo.Bounds.Y + dismissInfo.Bounds.H/2})
	tester.Frame()
	if dismissed != 1 {
		t.Fatalf("clicking dismiss button invoked DismissImportHint %d times, want 1", dismissed)
	}
}

func writeTestEd25519Key(t *testing.T, path string, passphrase string) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519 key: %v", err)
	}
	var block *pem.Block
	if passphrase == "" {
		block, err = cryptossh.MarshalPrivateKey(priv, "")
	} else {
		block, err = cryptossh.MarshalPrivateKeyWithPassphrase(priv, "", []byte(passphrase))
	}
	if err != nil {
		t.Fatalf("marshal private key: %v", err)
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatalf("write private key %s: %v", path, err)
	}
}

func TestScanLocalSSHConfigAndKeys(t *testing.T) {
	home := t.TempDir()
	sshDir := filepath.Join(home, ".ssh")
	confD := filepath.Join(sshDir, "config.d")
	if err := os.MkdirAll(confD, 0o700); err != nil {
		t.Fatal(err)
	}

	plainKey := filepath.Join(sshDir, "id_ed25519")
	encKey := filepath.Join(sshDir, "prod_key")
	writeTestEd25519Key(t, plainKey, "")
	writeTestEd25519Key(t, encKey, "top-secret")
	if err := os.WriteFile(filepath.Join(sshDir, "id_ed25519.pub"), []byte("ssh-ed25519 AAAA test"), 0o644); err != nil {
		t.Fatal(err)
	}

	mainConfig := `
Include config.d/*.conf

# Primary production gateway
Host prod-web
  HostName 10.0.1.10
  Port 2222
  User deploy
  IdentityFile ~/.ssh/prod_key

Host dev-a dev-b
  HostName 10.0.2.20

Host *
  User fallback-user
  Port 2200
`
	if err := os.WriteFile(filepath.Join(sshDir, "config"), []byte(mainConfig), 0o600); err != nil {
		t.Fatal(err)
	}

	includedConfig := `
# Internal jump target
Host internal-db
  HostName 10.0.9.5
  ProxyJump prod-web
`
	if err := os.WriteFile(filepath.Join(confD, "01-internal.conf"), []byte(includedConfig), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := scanLocalSSH(home, "localuser")
	if err != nil {
		t.Fatalf("scanLocalSSH: %v", err)
	}
	if !res.ConfigFound {
		t.Fatal("expected ConfigFound = true")
	}
	if len(res.Keys) != 2 {
		t.Fatalf("len(Keys) = %d, want 2 (%+v)", len(res.Keys), res.Keys)
	}
	if res.Keys[0].Name != "id_ed25519" || res.Keys[0].Encrypted {
		t.Fatalf("first key = %+v, want unencrypted id_ed25519", res.Keys[0])
	}
	if res.Keys[1].Name != "prod_key" || !res.Keys[1].Encrypted {
		t.Fatalf("second key = %+v, want encrypted prod_key", res.Keys[1])
	}

	if len(res.Hosts) != 4 {
		t.Fatalf("len(Hosts) = %d, want 4 (%+v)", len(res.Hosts), res.Hosts)
	}

	byAlias := map[string]sshImportHost{}
	for _, h := range res.Hosts {
		byAlias[h.Alias] = h
	}

	internal := byAlias["internal-db"]
	if internal.Host != "10.0.9.5" || internal.Port != 2200 || internal.Username != "fallback-user" ||
		internal.Notes != "Internal jump target" || !internal.UnsupportedProxy || internal.KeyName != "id_ed25519" || !internal.KeyFromDefault {
		t.Fatalf("unexpected internal-db host: %+v", internal)
	}

	prod := byAlias["prod-web"]
	if prod.Host != "10.0.1.10" || prod.Port != 2222 || prod.Username != "deploy" ||
		prod.Notes != "Primary production gateway" || prod.KeyName != "prod_key" || !prod.KeyEncrypted || prod.KeyFromDefault {
		t.Fatalf("unexpected prod-web host: %+v", prod)
	}

	devA := byAlias["dev-a"]
	if devA.Host != "10.0.2.20" || devA.Port != 2200 || devA.Username != "fallback-user" || devA.KeyName != "id_ed25519" {
		t.Fatalf("unexpected dev-a host: %+v", devA)
	}
}
