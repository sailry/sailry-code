package codehost_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sailry/sailry-code/internal/assembly/codehost"
	"github.com/sailry/sailry-code/internal/features"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	"github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/node/api"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestAssemblyOwnsDevelopmentModules(t *testing.T) {
	base := node.HarnessAssembly()
	development := map[string]bool{"projects": false, "tasks": false, "git": false, "worktrees": false, "databases": false, "ssh": false, "terminal": false}
	for _, module := range base.Modules {
		if _, ok := development[module.ID()]; ok {
			t.Fatalf("Harness assembly includes Code module %q", module.ID())
		}
	}

	if !features.Terminal {
		delete(development, "terminal")
	}
	assembly := codehost.Assembly()
	if assembly.HasModule("creative-space") {
		t.Fatal("Code must not register the canvas service")
	}
	if assembly.BundledDefaults == nil || len(assembly.BundledDefaults) != 0 {
		t.Fatalf("Code must explicitly select no default plugins: %#v", assembly.BundledDefaults)
	}
	if !assembly.ReplacesPlugin("git") {
		t.Fatal("Code assembly does not replace the legacy Git plugin")
	}
	expected := len(base.Modules) + len(development)
	for _, id := range []string{"ai-decision", "ai-knowledge"} {
		if base.HasModule(id) {
			expected--
		}
		if assembly.HasModule(id) {
			t.Errorf("unexpected Code module %q", id)
		}
	}
	if len(assembly.Modules) != expected {
		t.Fatalf("Code assembly has %d modules, want %d", len(assembly.Modules), expected)
	}
	seen := make(map[string]bool, len(assembly.Modules))
	var hasGit, hasWorktrees, database, ssh, terminal bool
	for _, module := range assembly.Modules {
		id := module.ID()
		if provider, ok := module.(api.AICapabilityProvider); ok {
			for _, kind := range provider.AICapabilities() {
				switch kind {
				case api.AIDecision, api.AIEmbedding, api.AIRerank:
					t.Errorf("%s exposed excluded capability %s", id, kind)
				}
			}
		}
		if seen[id] {
			t.Fatalf("Code assembly repeats module %q", id)
		}
		seen[id] = true
		if _, ok := development[id]; ok {
			development[id] = true
		}
		if _, ok := module.(node.WorkspaceExtension); ok {
			if id == "git" {
				hasGit = true
			}
			if id == "worktrees" {
				hasWorktrees = true
			}
		}
		hasDatabase, hasSSH, hasTerminal := false, false, false
		if handler, ok := module.(node.CommandHandler); ok {
			cmds := handler.RegisteredCommands()
			_, hasDatabase = cmds["query_database"]
			_, hasSSH = cmds["check_ssh"]
			if id == "ssh" {
				if _, ok := cmds["open_ssh_terminal"]; ok != features.Terminal {
					t.Fatal("unexpected SSH terminal support")
				}
				for _, name := range []string{"browse_ssh_directory", "run_ssh", "transfer_ssh", "download_ssh_file", "finish_ssh_upload"} {
					if _, ok := cmds[name]; !ok {
						t.Errorf("SSH missing %s", name)
					}
				}
			}
			_, hasTerminal = cmds["create_terminal"]
		}
		database, ssh, terminal = database || hasDatabase, ssh || hasSSH, terminal || hasTerminal
	}
	if !hasGit || !hasWorktrees || !database || !ssh || terminal != features.Terminal {
		t.Fatal("Code modules did not provide all development services")
	}
	for id, present := range development {
		if !present {
			t.Errorf("Code assembly omitted module %q", id)
		}
	}
	for _, module := range base.Modules {
		if module.ID() != "ai-decision" && module.ID() != "ai-knowledge" && !seen[module.ID()] {
			t.Errorf("Code assembly omitted Harness module %q", module.ID())
		}
	}
}

func TestCodeSystemPromptReachesModel(t *testing.T) {
	assembly := codehost.Assembly()
	productPrompt := strings.TrimSpace(assembly.SystemPrompt)
	if !strings.HasPrefix(productPrompt, "Start with the named file, symbol, or failing behavior.") {
		t.Fatal("Code assembly is missing its task-focused product prompt")
	}
	script := &agentToolScript{}
	script.reset(func(int, map[string]string) [][3]string { return nil })
	owner := nodetest.Start(t, filepath.Join(t.TempDir(), "profile"), script, node.Options{Assembly: assembly})
	t.Cleanup(func() {
		if err := owner.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	config := nodetest.SessionConfig(t, owner, 200000, protocol.PermissionAsk)
	session := nodetest.Do[protocol.Session](t, owner, protocol.Command{Kind: "create_session", Data: protocol.CommandCreateSessionPayload{Config: &config}})
	nodetest.Turn(t, owner, session, "Explain a binary search.", nodetest.Wait, nil)
	script.mu.Lock()
	defer script.mu.Unlock()
	if len(script.systemPrompts) != 1 || strings.Count(script.systemPrompts[0], productPrompt) != 1 {
		t.Fatal("expected the product prompt once in the model's system message")
	}
	for _, phrase := range []string{
		"Batch independent", "reuse unchanged results", "Preserve returned paths, cursors and revisions",
		"For an authorized change", "make the smallest useful edit now", "could change your next action",
		"affected entry point", "preserve callers and stored data",
	} {
		if strings.Count(script.systemPrompts[0], phrase) != 1 {
			t.Errorf("expected %q once across Code and Harness instructions", phrase)
		}
	}
	if strings.Contains(script.systemPrompts[0], "You are Sailry") {
		t.Fatal("the model's system message still declares a product identity")
	}
}
