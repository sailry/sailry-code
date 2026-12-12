// Command integration selects the tests added by -tags integration for this OS.
// The ordinary suites run separately, including the platform-specific packages.
package main

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "expected one or more integration packages")
		os.Exit(2)
	}
	for _, dir := range os.Args[1:] {
		pattern, err := selector(build.Default, dir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", dir, err)
			os.Exit(1)
		}
		fmt.Printf("Running %s %s\n", dir, pattern)
		// Packages run serially, but compilation can use all four runner cores.
		cmd := exec.Command("go", "test", "-p", "4", "-timeout", "20m", "-count=1", "-tags", "integration", "-run", pattern, dir)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", dir, err)
			os.Exit(1)
		}
	}
}

func selector(ctx build.Context, dir string) (string, error) {
	plain, err := ctx.ImportDir(dir, 0)
	if err != nil {
		return "", err
	}
	ctx.BuildTags = append(slices.Clone(ctx.BuildTags), "integration")
	tagged, err := ctx.ImportDir(dir, 0)
	if err != nil {
		return "", err
	}
	var names []string
	for _, file := range slices.Concat(tagged.TestGoFiles, tagged.XTestGoFiles) {
		if slices.Contains(plain.TestGoFiles, file) || slices.Contains(plain.XTestGoFiles, file) {
			continue
		}
		source, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, file), nil, parser.SkipObjectResolution)
		if err != nil {
			return "", err
		}
		for _, decl := range source.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Name.Name == "TestMain" {
				continue
			}
			for _, prefix := range []string{"Test", "Fuzz", "Example"} {
				if suffix, ok := strings.CutPrefix(fn.Name.Name, prefix); ok {
					// Match the Go test driver's non-lowercase name boundary.
					r, _ := utf8.DecodeRuneInString(suffix)
					if !unicode.IsLower(r) {
						names = append(names, fn.Name.Name)
					}
				}
			}
		}
	}
	if len(names) == 0 {
		return "", fmt.Errorf("no additional integration tests for %s/%s", ctx.GOOS, ctx.GOARCH)
	}
	slices.Sort(names)
	return "^(" + strings.Join(names, "|") + ")$", nil
}
