package codehost_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/sailry/sailry-code/internal/assembly/codehost"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestStoredContactPortraitSurvivesRestartAndProfileEdit(t *testing.T) {
	const original = "ow-sailry"
	profile := filepath.Join(t.TempDir(), "profile")
	start := func() *node.Node {
		return nodetest.Start(t, profile, nil, node.Options{Assembly: codehost.Assembly()})
	}
	put := func(host *node.Node, role nativeprotocol.RoleProfile) nativeprotocol.RoleProfile {
		t.Helper()
		return nodetest.Do[nativeprotocol.RoleProfile](t, host, nodetest.DecodeCommand(t, "put_role", map[string]any{
			"role": role, "expected_revision": role.Revision,
		}))
	}

	before := start()
	role := nativeprotocol.DefaultRoleProfile()
	role.ID, role.Key, role.Name = nativeprotocol.NewRoleID(), "reviewer", "Reviewer"
	role.Appearance = &nativeprotocol.ProjectsAppearance{Icon: original, Color: "teal"}
	saved := put(before, role)
	if err := before.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}

	after := start()
	t.Cleanup(func() { _ = after.Stop(context.Background()) })
	roles := nodetest.Do[[]nativeprotocol.RoleProfile](t, after, protocol.Command{Kind: "list_roles"})
	if len(roles) != 1 || roles[0].ID != saved.ID || roles[0].Appearance == nil || roles[0].Appearance.Icon != original {
		t.Fatalf("reopened role list = %+v", roles)
	}
	roles[0].Name = "Design reviewer"
	updated := put(after, roles[0])
	if updated.Revision != saved.Revision+1 || updated.Appearance == nil || updated.Appearance.Icon != original {
		t.Fatalf("edited role = %+v", updated)
	}
}
