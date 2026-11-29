package assistantnode

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
)

type sourcePackageEntry struct {
	name    string
	enabled bool
	action  string
}

type sourcePackageFixture struct {
	p3FakeHost
	packages []sourcePackageEntry
}

func (h *sourcePackageFixture) EnabledPackageNamesForAction(_ context.Context, action string) ([]string, error) {
	var out []string
	for _, pkg := range h.packages {
		if pkg.enabled && pkg.action == action {
			out = append(out, pkg.name)
		}
	}
	return out, nil
}

func TestSourcePickerAndBindingRequireAnEnabledSourcePackage(t *testing.T) {
	project := protocol.ProjectID{1}
	h := &sourcePackageFixture{}
	h.projects = map[protocol.ProjectID]string{project: "Project"}
	h.packages = []sourcePackageEntry{
		{"helpdesk", true, "work.sources"},
		{"undeclared", true, "storage.read"},
		{"disabled", false, "work.sources"},
	}
	svc := &BoardService{host: h, store: assistant.NewStore(t.TempDir())}
	h.svc = svc
	ctx := sdktest.WithModuleCallEnvironment(context.Background(), h, "")
	call := func(action string, in map[string]any) (json.RawMessage, error) {
		t.Helper()
		input, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		raw, _, err := svc.CallWithEvents(ctx, protocol.NodeID{}, protocol.RequestID{}, protocol.NativeModuleCall{Module: assistantModuleID, Scope: protocol.NativeModuleScopeProfile, Action: action, Input: input})
		return raw, err
	}
	picker := func() []string {
		t.Helper()
		raw, err := call("source_accounts", nil)
		var out struct {
			Packages []string `json:"packages"`
		}
		if err != nil || json.Unmarshal(raw, &out) != nil || out.Packages == nil {
			t.Fatalf("source picker: %s %v", raw, err)
		}
		return out.Packages
	}
	save := func(pkg string, enabled bool, prev assistant.ProjectSource) (assistant.ProjectSource, error) {
		t.Helper()
		raw, err := call("source_save", map[string]any{"project": project, "id": prev.ID, "expected_revision": prev.Revision, "kind": "plugin", "package_id": pkg, "target": "support", "enabled": enabled})
		var out assistant.ProjectSource
		if err == nil {
			err = json.Unmarshal(raw, &out)
		}
		return out, err
	}
	if got := picker(); !slices.Equal(got, []string{"helpdesk"}) {
		t.Fatalf("picker offered %v", got)
	}
	for _, pkg := range []string{"undeclared", "disabled"} {
		for _, enabled := range []bool{true, false} {
			if _, err := save(pkg, enabled, assistant.ProjectSource{}); err == nil {
				t.Fatalf("created binding for %s, enabled=%t", pkg, enabled)
			}
		}
	}
	source, err := save("helpdesk", true, assistant.ProjectSource{})
	if err != nil {
		t.Fatal(err)
	}
	h.packages[0].enabled = false
	if got := picker(); len(got) != 0 {
		t.Fatalf("removed source package still offered: %v", got)
	}
	source, err = save("helpdesk", false, source)
	if err != nil || source.Enabled {
		t.Fatalf("could not disable existing binding: %+v, %v", source, err)
	}
	if _, err := save("helpdesk", true, source); err == nil {
		t.Fatal("re-enabled binding with its plugin disabled")
	}
	h.packages[0].enabled = true
	h.packages[0].action = "storage.read"
	if _, err := save("helpdesk", true, source); err == nil {
		t.Fatal("re-enabled binding after its plugin dropped the action")
	}
	h.packages[0].action = "work.sources"
	if restored, err := save("helpdesk", true, source); err != nil || !restored.Enabled {
		t.Fatalf("did not restore capable package: %+v, %v", restored, err)
	}
}
