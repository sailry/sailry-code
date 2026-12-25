package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop"
)

func TestRunPreservesProfileSelectionAndSDKArguments(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	override := filepath.Join(home, "isolated-profile")
	failure := errors.New("startup refused")
	for _, fixture := range []struct {
		name string
		args []string
	}{
		{name: "default"},
		{name: "plugin link", args: []string{"sailry-code://plugin-install?id=example-account"}},
		{name: "download page archive", args: []string{"sailry-code://plugin-install?url=https%3a%2f%2fcdn.sailry.dux.plus%2fplugins%2flingfan-compute%2flatest%2flingfan-compute.zip"}},
		{name: "Windows shell archive", args: []string{"sailry-code://plugin-install/?url=https%3a%2f%2fcdn.sailry.dux.plus%2fplugins%2flingfan-compute%2flatest%2flingfan-compute.zip"}},
		{name: "explicit", args: []string{"--data-dir", override}},
		{name: "explicit equals", args: []string{"--data-dir=" + override}},
		{name: "explicit empty", args: []string{"--data-dir="}},
		{name: "preview", args: []string{"--preview"}},
		{name: "demo", args: []string{"--demo"}},
		{name: "demo zh-CN", args: []string{"--demo", "--demo-lang", "zh-CN"}},
		{name: "demo en reset", args: []string{"--demo", "--demo-lang", "en", "--demo-reset"}},
		{name: "acceptance", args: []string{"--acceptance-ui", "--acceptance-dir", override}},
		{name: "help", args: []string{"--help"}},
		{name: "invalid", args: []string{"--unknown"}},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			calls := 0
			err := run(fixture.args, func(args []string, options desktop.Options) error {
				calls++
				if !slices.Equal(args, fixture.args) {
					t.Fatalf("Code rewrote SDK arguments: %q, want %q", args, fixture.args)
				}
				if len(args) == 1 && strings.HasPrefix(args[0], "sailry-code://") {
					data, err := os.ReadFile("mygo.json")
					if err != nil {
						t.Fatal(err)
					}
					var manifest struct {
						URLSchemes []string `json:"urlSchemes"`
					}
					if json.Unmarshal(data, &manifest) != nil || options.PluginInstallScheme != "sailry-code" || !slices.Contains(manifest.URLSchemes, options.PluginInstallScheme) {
						t.Fatal("plugin installation scheme must match the packaged URL handler")
					}
				}
				if !options.LongTasks {
					t.Fatal("Code must enable the long task toggle")
				}
				identity := options.Identity
				if identity.ID != "code" || identity.DefaultProfile != "~/.sailry-code" || identity.LegacyProfile != "~/.sailry" {
					t.Fatalf("desktop profile identity = %+v", identity)
				}
				if got, err := identity.DataDir(""); err != nil || got != filepath.Join(home, ".sailry-code") {
					t.Fatalf("desktop default directory = %q, %v", got, err)
				}
				if options.NativeName != "Sailry Code" || identity.Name != "Sailry" || options.NativeName == identity.Release.Package.Name {
					t.Fatalf("Code shares Harness preferences or its instance name: %q", options.NativeName)
				}
				if len(options.Assembly.ProjectWorkflows) == 0 || !options.Host.HasModule("git") {
					t.Fatal("Code desktop lost its product assembly")
				}
				if options.AssemblyForProfile == nil {
					t.Fatal("Code desktop did not supply AssemblyForProfile for live/demo profiles")
				}
				if options.DemoSeed == nil {
					t.Fatal("Code desktop did not supply DemoSeed for --demo workspaces")
				}
				count := 0
				for _, page := range options.Assembly.WorkspacePages {
					if page.Page == assistant.PageID && page.BindWindow != nil {
						count++
					}
				}
				if count != 1 {
					t.Fatalf("native assistant workspace registration count = %d", count)
				}
				liveAssembly := options.AssemblyForProfile(override)
				liveCount := 0
				for _, page := range liveAssembly.WorkspacePages {
					if page.Page == assistant.PageID && page.BindWindow != nil {
						liveCount++
					}
				}
				if liveCount != 1 {
					t.Fatalf("live profile assistant workspace registration count = %d", liveCount)
				}
				return failure
			})
			if calls != 1 || !errors.Is(err, failure) {
				t.Fatalf("SDK startup calls = %d, error = %v", calls, err)
			}
		})
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("Code touched profiles before SDK option parsing: %v, %v", entries, err)
	}
}
