//go:build mygo1

package desktop_test

import (
	"testing"

	"github.com/egoist/mygo/ui"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	databases "github.com/sailry/sailry-code/modules/code/databases/desktop"
	ssh "github.com/sailry/sailry-code/modules/code/ssh/desktop"
	sshnode "github.com/sailry/sailry-code/modules/code/ssh/node"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/projects"
	"github.com/sailry/sailry-harness/sdk/native/node"
)

func TestSSHComposerMentionFollowsAssembly(t *testing.T) {
	host := node.HarnessAssembly()
	host.Modules = append(host.Modules, sshnode.Module())
	for _, variant := range []struct {
		name               string
		assembly           native.Assembly
		wantDatabases, ssh bool
	}{
		{name: "omitted", assembly: native.Assemble(projects.Register)},
		{name: "ssh only", assembly: native.Assemble(projects.Register, ssh.Register), ssh: true},
		{name: "databases and ssh", assembly: native.Assemble(projects.Register, databases.Register, ssh.Register), wantDatabases: true, ssh: true},
	} {
		t.Run(variant.name, func(t *testing.T) {
			w := support.Open(t, host, variant.assembly)
			project := w.CreateProject("Mentions fixture", t.TempDir())
			w.OpenProjectSession(project.ID)

			w.Await("composer did not take focus", func() bool {
				if w.Tester.Focused(support.Label("composer")) {
					return true
				}
				if composer, ok := w.Tester.AccessByRole(ui.RoleTextField, support.Label("composer")); ok {
					w.Click(composer)
				}
				return false
			})
			w.Tester.Type("@")
			w.Await("the @ mention picker did not open", func() bool {
				_, found := w.Tester.AccessByRole(ui.RoleListItem, support.Label("reference_context"))
				return found
			})

			_, hasDatabases := w.Tester.AccessByRole(ui.RoleListItem, support.Label("reference_databases"))
			_, hasSSH := w.Tester.AccessByRole(ui.RoleListItem, support.Label("reference_ssh"))
			hasConnectionsGroup := w.Tester.HasText(support.Label("reference_group_connections"))
			if hasDatabases != variant.wantDatabases {
				t.Fatalf("databases option = %v, want %v (texts: %q)", hasDatabases, variant.wantDatabases, w.Tester.Texts())
			}
			if hasSSH != variant.ssh {
				t.Fatalf("ssh option = %v, want %v (texts: %q)", hasSSH, variant.ssh, w.Tester.Texts())
			}
			if hasConnectionsGroup != (variant.wantDatabases || variant.ssh) {
				t.Fatalf("connections group heading = %v, want %v (texts: %q)", hasConnectionsGroup, variant.wantDatabases || variant.ssh, w.Tester.Texts())
			}
		})
	}
}
