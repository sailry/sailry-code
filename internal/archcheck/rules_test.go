package archcheck_test

import (
	"bufio"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/sailry/sailry-code/internal/assembly/codehost"
	"github.com/sailry/sailry-code/internal/product"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("expected go.mod at %s: %v", root, err)
	}
	return root
}

func walkGoFiles(t *testing.T, root string, fn func(rel string, abs string, isTest bool)) {
	t.Helper()
	skipDirs := map[string]bool{
		".git":     true,
		".runtime": true,
		".sailry":  true,
		".claude":  true,
		"testdata": true,
	}
	for _, top := range []string{"cmd", "internal", "modules"} {
		base := filepath.Join(root, top)
		if _, err := os.Stat(base); os.IsNotExist(err) {
			continue
		}
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if skipDirs[d.Name()] {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".go") {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			fn(rel, path, strings.HasSuffix(d.Name(), "_test.go"))
			return nil
		})
		if err != nil {
			t.Fatalf("walk Go files under %s: %v", top, err)
		}
	}
}

func fileImports(t *testing.T, path string) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
	if err != nil {
		t.Fatalf("parse imports of %s: %v", path, err)
	}
	out := make([]string, 0, len(f.Imports))
	for _, spec := range f.Imports {
		v, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		out = append(out, v)
	}
	return out
}

func TestHarnessBoundaryAndManifests(t *testing.T) {
	root := repoRoot(t)
	walkGoFiles(t, root, func(rel, abs string, _ bool) {
		for _, imp := range fileImports(t, abs) {
			if strings.HasPrefix(imp, "github.com/sailry/sailry-harness/internal/") ||
				strings.HasPrefix(imp, "github.com/sailry/sailry-harness/modules/") {
				t.Errorf("%s imports forbidden Harness package %q (must use sdk/* only)", rel, imp)
			}
		}
	})

	goModBytes, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	replaceRe := regexp.MustCompile(`(?m)^\s*replace\s+github\.com/sailry/sailry-harness\b`)
	if replaceRe.Match(goModBytes) {
		t.Errorf("go.mod must not contain a replace directive for github.com/sailry/sailry-harness (use gitignored go.work)")
	}

	if _, err := os.Stat(filepath.Join(root, "apps/mobile/pubspec_overrides.yaml")); err == nil {
		t.Errorf("apps/mobile/pubspec_overrides.yaml must not exist in repository")
	}
}

func TestIntraModuleImportDAG(t *testing.T) {
	root := repoRoot(t)
	modLayerRe := regexp.MustCompile(`^modules/code/([^/]+)/(service|node|desktop)/`)
	walkGoFiles(t, root, func(rel, abs string, isTest bool) {
		imps := fileImports(t, abs)
		if strings.HasPrefix(rel, "internal/product/") {
			for _, imp := range imps {
				if strings.HasPrefix(imp, "github.com/sailry/sailry-code/modules/code/") ||
					strings.HasPrefix(imp, "github.com/sailry/sailry-code/internal/assembly/") {
					t.Errorf("%s violates internal/product isolation: imports %q", rel, imp)
				}
			}
			return
		}
		m := modLayerRe.FindStringSubmatch(rel)
		if m == nil {
			return
		}
		layer := m[2]
		for _, imp := range imps {
			switch layer {
			case "service":
				if (strings.HasPrefix(imp, "github.com/sailry/sailry-code/modules/code/") &&
					(strings.Contains(imp, "/node") || strings.Contains(imp, "/desktop"))) ||
					strings.HasPrefix(imp, "github.com/sailry/sailry-harness/sdk/desktop") {
					t.Errorf("%s violates service layer DAG: imports %q", rel, imp)
				}
			case "node":
				if (strings.HasPrefix(imp, "github.com/sailry/sailry-code/modules/code/") &&
					strings.Contains(imp, "/desktop")) ||
					strings.HasPrefix(imp, "github.com/sailry/sailry-harness/sdk/desktop") {
					t.Errorf("%s violates node layer DAG: imports %q", rel, imp)
				}
			case "desktop":
				if !isTest && ((strings.HasPrefix(imp, "github.com/sailry/sailry-code/modules/code/") &&
					strings.Contains(imp, "/node")) ||
					strings.HasPrefix(imp, "github.com/sailry/sailry-harness/sdk/native/node")) {
					t.Errorf("%s violates desktop production DAG: imports %q", rel, imp)
				}
			}
		}
	})
}

func TestVersionIdentityAndZeroDefaultPlugins(t *testing.T) {
	root := repoRoot(t)

	var mygo struct {
		Version string `json:"version"`
	}
	raw, err := os.ReadFile(filepath.Join(root, "cmd/sailry-code-desktop/mygo.json"))
	if err != nil {
		t.Fatalf("read mygo.json: %v", err)
	}
	if err := json.Unmarshal(raw, &mygo); err != nil {
		t.Fatalf("parse mygo.json: %v", err)
	}
	if mygo.Version != product.Version {
		t.Errorf("version mismatch: internal/product.Version=%q != cmd/sailry-code-desktop/mygo.json=%q", product.Version, mygo.Version)
	}

	pubspecBytes, err := os.ReadFile(filepath.Join(root, "apps/mobile/pubspec.yaml"))
	if err != nil {
		t.Fatalf("read pubspec.yaml: %v", err)
	}
	pubVerRe := regexp.MustCompile(`(?m)^version:\s*([^\s+]+)`)
	if m := pubVerRe.FindSubmatch(pubspecBytes); len(m) < 2 {
		t.Errorf("could not parse version from apps/mobile/pubspec.yaml")
	} else if got := string(m[1]); got != product.Version {
		t.Errorf("version mismatch: internal/product.Version=%q != apps/mobile/pubspec.yaml=%q", product.Version, got)
	}

	if defaults := codehost.Assembly().BundledDefaults; len(defaults) != 0 {
		t.Errorf("Sailry Code must ship zero preinstalled default plugins, got %d", len(defaults))
	}
}

func chainContainsIcon(expr ast.Expr) bool {
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "ui" && sel.Sel.Name == "Icon" {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func TestDesktopUIStyleTokensAndSafety(t *testing.T) {
	root := repoRoot(t)
	fset := token.NewFileSet()
	walkGoFiles(t, root, func(rel, abs string, isTest bool) {
		inCodeDesktop := strings.HasPrefix(rel, "modules/code/") && strings.Contains(rel, "/desktop/")
		inAssemblyDesktop := strings.HasPrefix(rel, "internal/assembly/codedesktop/")
		if !inCodeDesktop && !inAssemblyDesktop {
			return
		}
		f, err := parser.ParseFile(fset, abs, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", rel, err)
		}

		if isTest {
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				usesTester := false
				var parallelPos token.Pos
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if sel, ok := n.(*ast.SelectorExpr); ok {
						if id, ok := sel.X.(*ast.Ident); ok && id.Name == "ui" && (sel.Sel.Name == "NewTester" || sel.Sel.Name == "Tester") {
							usesTester = true
						}
					}
					if call, ok := n.(*ast.CallExpr); ok {
						if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Parallel" && len(call.Args) == 0 {
							parallelPos = call.Pos()
						}
					}
					return true
				})
				if usesTester && parallelPos.IsValid() {
					t.Errorf("%s: do not call t.Parallel() inside headless MyGo ui.Tester test %s", fset.Position(parallelPos), fn.Name.Name)
				}
			}
			return
		}

		if !inCodeDesktop {
			return
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if assign, ok := n.(*ast.AssignStmt); ok && len(assign.Lhs) == 1 && len(assign.Rhs) == 1 {
				if id, ok := assign.Lhs[0].(*ast.Ident); ok && id.Name == "_" {
					if call, ok := assign.Rhs[0].(*ast.CallExpr); ok {
						if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "WriteClipboard" {
							t.Errorf("%s: do not discard WriteClipboard error with '_ ='; handle or surface copy failures", fset.Position(assign.Pos()))
						}
					}
				}
			}
			if goStmt, ok := n.(*ast.GoStmt); ok {
				ast.Inspect(goStmt.Call, func(inner ast.Node) bool {
					call, ok := inner.(*ast.CallExpr)
					if !ok {
						return true
					}
					if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
						if id, ok := sel.X.(*ast.Ident); ok && id.Name == "i18n" && sel.Sel.Name == "T" {
							t.Errorf("%s: pre-resolve i18n.T(...) before spawning goroutine", fset.Position(call.Pos()))
						}
					}
					return true
				})
			}

			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "ui" {
				switch sel.Sel.Name {
				case "RGB", "RGBA", "Hex":
					t.Errorf("%s: hardcoded color ui.%s is forbidden; use theme.Palette tokens", fset.Position(call.Pos()), sel.Sel.Name)
				}
			}
			switch sel.Sel.Name {
			case "FontWeight":
				t.Errorf("%s: FontWeight is forbidden on desktop UI chrome", fset.Position(call.Pos()))
			case "FontSize":
				if len(call.Args) == 1 {
					if lit, ok := call.Args[0].(*ast.BasicLit); ok && (lit.Kind == token.INT || lit.Kind == token.FLOAT) {
						if !chainContainsIcon(sel.X) {
							t.Errorf("%s: hardcoded text FontSize(%s) is forbidden; use kit.CaptionFont/RowFont/DialogTitleFont/PageTitleFont", fset.Position(call.Pos()), lit.Value)
						}
					}
				}
			}
			return true
		})
	})
}

func TestMobileUIStyleTokens(t *testing.T) {
	root := repoRoot(t)
	libDir := filepath.Join(root, "apps/mobile/lib")
	if _, err := os.Stat(libDir); os.IsNotExist(err) {
		return
	}
	badRe := regexp.MustCompile(`Color\s*\(\s*0x[0-9a-fA-F]+|fontSize\s*:\s*[0-9]`)
	err := filepath.WalkDir(libDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !strings.HasSuffix(d.Name(), ".dart") || strings.HasSuffix(d.Name(), ".g.dart") || strings.HasSuffix(d.Name(), ".freezed.dart") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		for i, line := range strings.Split(string(data), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "//") {
				continue
			}
			if m := badRe.FindString(line); m != "" {
				t.Errorf("%s:%d: hardcoded mobile style %q is forbidden; use SailryTheme / TypeScale", filepath.ToSlash(rel), i+1, m)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk mobile dart files: %v", err)
	}
}

var placeholderRe = regexp.MustCompile(`\{([A-Za-z0-9_]+)\}`)

func parseFlatYAML(t *testing.T, path string) map[string]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		idx := strings.IndexByte(line, ':')
		if idx <= 0 {
			continue
		}
		k := strings.TrimSpace(line[:idx])
		v := strings.TrimSpace(line[idx+1:])
		out[k] = v
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan %s: %v", path, err)
	}
	return out
}

func placeholdersOf(val string) string {
	matches := placeholderRe.FindAllStringSubmatch(val, -1)
	if len(matches) == 0 {
		return ""
	}
	seen := map[string]bool{}
	var names []string
	for _, m := range matches {
		if !seen[m[1]] {
			seen[m[1]] = true
			names = append(names, m[1])
		}
	}
	sort.Strings(names)
	return strings.Join(names, ",")
}

func TestModuleLocaleCatalogs(t *testing.T) {
	root := repoRoot(t)
	enPaths, err := filepath.Glob(filepath.Join(root, "modules/code/*/desktop/locales/en.yml"))
	if err != nil {
		t.Fatalf("glob locale files: %v", err)
	}
	if len(enPaths) == 0 {
		t.Fatal("expected module locale catalogs under modules/code/*/desktop/locales/en.yml")
	}

	shared := i18n.New()
	globalOwner := map[string]string{}
	moduleKeys := map[string]map[string]string{}

	for _, enPath := range enPaths {
		localeDir := filepath.Dir(enPath)
		desktopDir := filepath.Dir(localeDir)
		modName := filepath.Base(filepath.Dir(desktopDir))

		enMap := parseFlatYAML(t, enPath)
		moduleKeys[desktopDir] = enMap

		for k := range enMap {
			if prev, exists := globalOwner[k]; exists {
				t.Errorf("locale key %q collides between modules %q and %q", k, prev, modName)
			}
			globalOwner[k] = modName
		}

		siblings, err := filepath.Glob(filepath.Join(localeDir, "*.yml"))
		if err != nil {
			t.Fatalf("glob %s: %v", localeDir, err)
		}
		for _, sib := range siblings {
			if sib == enPath {
				continue
			}
			sibMap := parseFlatYAML(t, sib)
			relSib, _ := filepath.Rel(root, sib)
			for k, enVal := range enMap {
				sibVal, ok := sibMap[k]
				if !ok {
					t.Errorf("%s missing key %q present in en.yml", filepath.ToSlash(relSib), k)
					continue
				}
				if got, want := placeholdersOf(sibVal), placeholdersOf(enVal); got != want {
					t.Errorf("%s key %q placeholders = [%s], want [%s]", filepath.ToSlash(relSib), k, got, want)
				}
			}
			for k := range sibMap {
				if _, ok := enMap[k]; !ok {
					t.Errorf("%s has extra key %q absent from en.yml", filepath.ToSlash(relSib), k)
				}
			}
		}

		fset := token.NewFileSet()
		err = filepath.WalkDir(desktopDir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
				return err
			}
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) < 2 {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "T" {
					return true
				}
				id, ok := sel.X.(*ast.Ident)
				if !ok || id.Name != "i18n" {
					return true
				}
				lit, ok := call.Args[1].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				key, err := strconv.Unquote(lit.Value)
				if err != nil || key == "" {
					return true
				}
				if _, ok := enMap[key]; ok {
					return true
				}
				if shared.In("en", key) != key {
					return true
				}
				t.Errorf("%s: i18n key %q not found in module %q en.yml or shared Harness catalog", fset.Position(lit.Pos()), key, modName)
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("scan desktop i18n keys in %s: %v", desktopDir, err)
		}
	}
}

func TestNoRawSlogInProductionCode(t *testing.T) {
	root := repoRoot(t)
	fset := token.NewFileSet()
	for _, base := range []string{"modules", "internal"} {
		dir := filepath.Join(root, base)
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
				return err
			}
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				id, ok := sel.X.(*ast.Ident)
				if !ok || id.Name != "slog" {
					return true
				}
				switch sel.Sel.Name {
				case "Debug", "Info", "Warn", "Error", "DebugContext", "InfoContext", "WarnContext", "ErrorContext", "Log", "LogAttrs":
					t.Errorf("%s: direct slog.%s call is forbidden in production code; use github.com/sailry/sailry-harness/sdk/logging", fset.Position(call.Pos()), sel.Sel.Name)
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", base, err)
		}
	}
}

func TestCodedesktopNoDirectTaskStoreAccess(t *testing.T) {
	root := repoRoot(t)
	dirs := []string{filepath.Join(root, "internal/assembly/codedesktop")}
	matches, err := filepath.Glob(filepath.Join(root, "modules/code/*/desktop"))
	if err != nil {
		t.Fatalf("glob desktop modules: %v", err)
	}
	dirs = append(dirs, matches...)
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
				return err
			}
			body, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			text := string(body)
			rel, _ := filepath.Rel(root, path)
			if filepath.ToSlash(rel) == "internal/assembly/codedesktop/demo_seed.go" {
				return nil
			}
			if strings.Contains(text, "NewStore(") || strings.Contains(text, "NewStoreWithDB(") || strings.Contains(text, "*service.Store") {
				t.Errorf("%s: desktop code must not instantiate or hold a direct disk tasks store; use native module RPCs", filepath.ToSlash(rel))
			}
			if strings.Contains(text, "assistant-work-items.json") {
				t.Errorf("%s: desktop code must not reference assistant-work-items.json directly", filepath.ToSlash(rel))
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
}
