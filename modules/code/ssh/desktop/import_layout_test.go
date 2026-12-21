package desktop

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
)

func TestSSHImportLongKeyLayout(t *testing.T) {
	cat := i18n.New(Locales)
	p := newSSHPage(t.Context(), view.Services{}, newTransferStore(), newSSHSidebar())
	defer p.close()
	dlg := &sshImportDialog{}
	for _, alias := range []string{"production-web", "production-db"} {
		name := strings.Repeat("shared-deployment-", 8) + alias + "_ed25519"
		key := sshImportKey{Name: name, Path: "/keys/" + name, Encrypted: true}
		dlg.keys = append(dlg.keys, key)
		dlg.entries = append(dlg.entries, sshImportEntry{
			host:    sshImportHost{Alias: alias, Username: "deploy", Host: alias + ".example.test", Port: 2222, UnsupportedProxy: true},
			keyName: key.Name, keyPath: key.Path, encrypted: true, selected: true,
		})
	}
	p.importDlg = dlg
	target := func(e sshImportEntry) string {
		return fmt.Sprintf("%s@%s:%d", e.host.Username, e.host.Host, e.host.Port)
	}
	// Measure the same text without the dialog's width or clipping constraints.
	reference := ui.NewTester(func() {
		c := ui.Current()
		theme.Apply(c, "", theme.Light)
		ui.Column().Style(style.Align(style.Start)).Children(func() {
			for _, e := range dlg.entries {
				ui.Text(e.host.Alias).Style(style.FontSize(kit.RowFont), style.SingleLine(true))
				ui.Text(target(e)).Style(style.FontSize(kit.CaptionFont), style.SingleLine(true))
			}
		})
	}, 800, 720)
	defer reference.Close()
	reference.SetLocale("en")
	reference.Frame()
	tester := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		p.renderDialogs(c)
	}, 800, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	defer tester.Close()
	defer checkSSHSignals(t, tester)
	tester.SetLocale("en")
	tester.Frame()
	visible := func(role ui.AccessRole, name string) ui.Rect {
		t.Helper()
		n, ok := tester.AccessByRole(role, name)
		if !ok || n.Offscreen || n.Bounds.W <= 0 || n.Bounds.H <= 0 {
			t.Fatalf("%q (role %v) is not visible: %+v", name, role, n.Bounds)
		}
		return n.Bounds
	}
	overlaps := func(a, b ui.Rect) bool {
		return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
	}
	for _, e := range dlg.entries {
		alias := e.host.Alias
		var rects []ui.Rect
		for _, text := range []string{alias, target(e)} {
			r := visible(ui.RoleText, text)
			want, ok := reference.Find(text)
			if !ok || r.W+1 < want.W || r.H+1 < want.H {
				t.Fatalf("%q is clipped: visible %+v, unconstrained %+v", text, r, want)
			}
			rects = append(rects, r)
		}
		rects = append(rects, visible(ui.RoleCheckBox, alias), visible(ui.RoleButton, alias), visible(ui.RoleText, e.keyName))
		for i, a := range rects {
			for _, b := range rects[i+1:] {
				if overlaps(a, b) {
					t.Fatalf("%s: overlapping header content: %+v, %+v", alias, a, b)
				}
			}
		}
	}

	click := func(role ui.AccessRole, name string) {
		t.Helper()
		r := visible(role, name)
		tester.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
		tester.Frame()
	}
	second := &dlg.entries[1]
	click(ui.RoleCheckBox, second.host.Alias)
	if second.selected || !dlg.entries[0].selected {
		t.Fatal("click did not toggle only the second host")
	}
	click(ui.RoleButton, second.host.Alias)
	if !second.expanded || dlg.entries[0].expanded {
		t.Fatal("click did not expand only the second host")
	}
	click(ui.RoleMenuButton, cat.In("en", "ssh_key_path"))
	visible(ui.RoleMenuItemCheckBox, dlg.keys[1].Name)
	click(ui.RoleMenuItem, dlg.keys[0].Name)
	if second.keyName != dlg.keys[0].Name || second.keyPath != dlg.keys[0].Path {
		t.Fatal("selecting a long filename did not retain its full name and path")
	}
}
