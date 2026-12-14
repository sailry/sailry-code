package archcheck_test

import (
	"os/exec"
	"strings"
	"testing"
)

func TestTerminalBuildSelection(t *testing.T) {
	const prefix = "github.com/sailry/sailry-code/modules/code/"
	for _, target := range []string{"sailry-code-desktop", "sailry-code-host"} {
		t.Run(target, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", "-tags=sailry_no_terminal", "./cmd/"+target)
			cmd.Dir = repoRoot(t)
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("list dependencies: %v\n%s", err, output)
			}
			seen := map[string]bool{}
			for line := range strings.Lines(string(output)) {
				name := strings.TrimSpace(line)
				if strings.HasPrefix(name, prefix+"terminal/") {
					t.Errorf("sailry_no_terminal retained %s", name)
				}
				seen[name] = true
			}
			for _, layer := range []string{"node", "service", "desktop"} {
				if layer == "desktop" && target == "sailry-code-host" {
					continue
				}
				if !seen[prefix+"ssh/"+layer] {
					t.Errorf("sailry_no_terminal dropped SSH %s", layer)
				}
			}
		})
	}
}
