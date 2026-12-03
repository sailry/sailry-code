package desktop

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestAssistantLocalesKeyParity(t *testing.T) {
	readKeys := func(path string) []string {
		raw, err := Locales.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		var keys []string
		for _, line := range strings.Split(string(raw), "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			key, _, ok := strings.Cut(trimmed, ":")
			if !ok {
				t.Fatalf("malformed locale line in %s: %q", path, line)
			}
			keys = append(keys, strings.TrimSpace(key))
		}
		return keys
	}
	enKeys := readKeys("locales/en.yml")
	zhKeys := readKeys("locales/zh-CN.yml")
	enSet := make(map[string]bool, len(enKeys))
	for _, k := range enKeys {
		enSet[k] = true
	}
	zhSet := make(map[string]bool, len(zhKeys))
	for _, k := range zhKeys {
		zhSet[k] = true
	}
	slices.Sort(enKeys)
	slices.Sort(zhKeys)
	if !slices.Equal(enKeys, zhKeys) {
		for _, k := range enKeys {
			if !zhSet[k] {
				t.Errorf("key %q missing in locales/zh-CN.yml", k)
			}
		}
		for _, k := range zhKeys {
			if !enSet[k] {
				t.Errorf("key %q missing in locales/en.yml", k)
			}
		}
	}

	goFiles, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob *.go: %v", err)
	}
	fset := token.NewFileSet()
	for _, file := range goFiles {
		parsed, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", file, err)
		}
		ast.Inspect(parsed, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			val, err := strconv.Unquote(lit.Value)
			if err != nil || !strings.HasPrefix(val, "assistant_") {
				return true
			}
			// Dynamic prefixes ("assistant_channel_driver_" + id) and format
			// templates ("assistant_weekday_%d") are expanded at call sites.
			if strings.HasSuffix(val, "_") || strings.Contains(val, "%") {
				return true
			}
			for _, r := range val {
				if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' {
					return true
				}
			}
			pos := fset.Position(lit.Pos())
			if !enSet[val] {
				t.Errorf("%s:%d references missing locale key %q", file, pos.Line, val)
			}
			if file == "prompts.go" && !strings.HasSuffix(val, "_text") && !enSet[val+"_text"] {
				t.Errorf("%s:%d references prompt key %q without %q in locales/en.yml", file, pos.Line, val, val+"_text")
			}
			return true
		})
	}
}
