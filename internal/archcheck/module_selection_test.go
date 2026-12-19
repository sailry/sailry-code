package archcheck_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func codeBuildTags(t *testing.T) string {
	t.Helper()
	root := repoRoot(t)
	tags, err := os.ReadFile(filepath.Join(root, "cmd", "code.tags"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(tags))
}

func TestCodeDistributionModules(t *testing.T) {
	root := repoRoot(t)
	cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", "-tags="+codeBuildTags(t), "./cmd/sailry-code-desktop", "./cmd/sailry-code-host")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("list distribution dependencies: %v\n%s", err, out)
	}
	for _, path := range strings.Fields(string(out)) {
		rel, ok := strings.CutPrefix(path, "github.com/sailry/sailry-harness/")
		if !ok || rel == "internal/node/knowledge/contract" {
			continue
		}
		if strings.HasPrefix(rel+"/", "modules/creative-space/") || rel == "sdk/desktop/creativespace" || rel == "sdk/native/creativespace" ||
			strings.HasPrefix(rel, "modules/decision/") || strings.HasPrefix(rel, "modules/knowledge/") ||
			strings.HasPrefix(rel+"/", "internal/node/knowledge/") || rel == "internal/localmodels/decision" || rel == "internal/localmodels/embedding" {
			t.Errorf("Code distribution retained %s", rel)
		}
	}
}

// Inspect both production entry points. A settings menu disappearing at runtime
// does not prove that an omitted implementation left the linked product.
func TestProductModuleSelection(t *testing.T) {
	const code = "github.com/sailry/sailry-code/modules/code/"
	const harness = "github.com/sailry/sailry-harness/modules/"
	for _, tc := range []struct {
		tag             string
		absent, present []string
	}{
		{"tasks", []string{code + "tasks/"}, []string{harness + "bot/desktop", harness + "bot/node"}},
		{"bot", []string{harness + "bot/", code + "tasks/"}, []string{harness + "projects/desktop"}},
		{"projects", []string{harness + "projects/", harness + "creative-space/", code + "tasks/"}, []string{harness + "bot/desktop"}},
		{"databases", []string{code + "databases/"}, []string{code + "ssh/desktop"}},
		{"files", []string{code + "files/", harness + "files/", harness + "creative-space/"}, []string{code + "git/desktop", harness + "projects/desktop", harness + "projects/node"}},
		{"git", []string{code + "git/", code + "worktrees/"}, []string{code + "files/desktop"}},
		{"worktrees", []string{code + "worktrees/"}, []string{code + "git/node"}},
		{"welcome", []string{code + "welcome/"}, []string{harness + "projects/desktop"}},
		{"ssh", []string{code + "ssh/desktop", code + "ssh/node"}, []string{code + "databases/node", code + "terminal/desktop"}},
		{"speech", []string{harness + "speech/"}, []string{code + "terminal/desktop"}},
		{"knowledge", []string{harness + "knowledge/"}, []string{harness + "memory/desktop"}},
		{"memory", []string{harness + "memory/"}, []string{harness + "projects/desktop"}},
	} {
		t.Run(tc.tag, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", "-tags="+codeBuildTags(t)+",sailry_no_"+tc.tag, "./cmd/sailry-code-desktop", "./cmd/sailry-code-host")
			cmd.Dir = repoRoot(t)
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("list dependencies: %v\n%s", err, output)
			}
			deps := "\n" + string(output)
			for _, p := range tc.absent {
				if strings.Contains(deps, "\n"+p) {
					t.Errorf("retained %s", p)
				}
			}
			for _, p := range tc.present {
				if !strings.Contains(deps, "\n"+p+"\n") {
					t.Errorf("dropped %s", p)
				}
			}
		})
	}
}
