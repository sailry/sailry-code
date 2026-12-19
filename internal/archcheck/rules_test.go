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
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	mygoi18n "github.com/egoist/mygo/i18n"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	"github.com/sailry/sailry-code/internal/mobile/identity"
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
	for _, top := range []string{"cmd", "internal", "modules", "apps/mobile"} {
		base := filepath.Join(root, top)
		if _, err := os.Stat(base); os.IsNotExist(err) {
			continue
		}
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if skipDirs[d.Name()] || top == "apps/mobile" && (d.Name() == "build" || d.Name() == ".mygo" || d.Name() == "dist") {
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
		if !isTest && (strings.HasPrefix(rel, "internal/mobile/") || strings.HasPrefix(rel, "apps/mobile/")) {
			for _, imp := range imps {
				if strings.HasPrefix(imp, "github.com/sailry/sailry-harness/") && imp != "github.com/sailry/sailry-harness/sdk/mobile" && imp != "github.com/sailry/sailry-harness/sdk/native/protocol" ||
					strings.HasPrefix(imp, "github.com/sailry/sailry-code/") && !strings.HasPrefix(imp, "github.com/sailry/sailry-code/internal/mobile") && imp != "github.com/sailry/sailry-code/internal/product" && imp != "github.com/sailry/sailry-code/internal/reportblock" {
					t.Errorf("%s embeds a host or desktop dependency %q", rel, imp)
				}
			}
		}
		m := modLayerRe.FindStringSubmatch(rel)
		if m == nil {
			return
		}
		layer := m[2]
		for _, imp := range imps {
			switch layer {
			case "service":
				if !isTest && (imp == "github.com/sailry/sailry-harness/sdk/native/node" ||
					strings.HasPrefix(imp, "github.com/sailry/sailry-harness/sdk/native/node/") && imp != "github.com/sailry/sailry-harness/sdk/native/node/api") {
					t.Errorf("%s imports the Node implementation %q; use sdk/native/node/api for service contracts", rel, imp)
				}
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

	var mobile struct {
		Version, Identifier, Slug string
		Android                   struct {
			Identifier  string
			VersionCode int
			ABIs        []string
		}
		IOS struct{ BuildNumber string }
	}
	raw, err = os.ReadFile(filepath.Join(root, "apps/mobile/mygo.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &mobile); err != nil {
		t.Fatal(err)
	}
	if mobile.Version != product.Version || mobile.Android.VersionCode != identity.Build || mobile.IOS.BuildNumber != strconv.Itoa(identity.Build) {
		t.Errorf("mobile version mismatch: expected %s build %d, got %+v", product.Version, identity.Build, mobile)
	}
	if mobile.Slug != "sailry-code-mobile" || mobile.Identifier != "com.sailry.sailryMobile" || mobile.Android.Identifier != "com.sailry.sailry_mobile" ||
		len(mobile.Android.ABIs) != 1 || mobile.Android.ABIs[0] != "arm64" {
		t.Error("mobile app identities and ABI must match the distribution packages")
	}

	if defaults := codehost.Assembly().BundledDefaults; len(defaults) != 0 {
		t.Errorf("Sailry Code must ship zero preinstalled default plugins, got %d", len(defaults))
	}
}

func chainContainsIcon(expr ast.Expr) bool {
	// Follow only the receiver, never icons nested in arguments or children.
	for {
		call, ok := expr.(*ast.CallExpr)
		if !ok {
			return false
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		if id, ok := sel.X.(*ast.Ident); ok {
			return id.Name == "ui" && sel.Sel.Name == "Icon"
		}
		expr = sel.X
	}
}

// Only direct attributes of the icon's Style call size its glyph.
func iconSizes(root ast.Node) map[ast.Expr]bool {
	sizes := make(map[ast.Expr]bool)
	ast.Inspect(root, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Style" && chainContainsIcon(sel.X) {
				for _, arg := range call.Args {
					sizes[arg] = true
				}
			}
		}
		return true
	})
	return sizes
}

func TestIconStyleScope(t *testing.T) {
	for code, want := range map[string]bool{
		`ui.Icon(mark).Key("mark").Style(s.FontSize(16))`:                         true,
		`ui.Text(label).Style(s.FontSize(16))`:                                    false,
		`ui.Text(labelFor(ui.Icon(mark))).Style(s.FontSize(16))`:                  false,
		`ui.Icon(mark).Style(s.Dynamic(func() s.Attr { return s.FontSize(16) }))`: false,
	} {
		expr, err := parser.ParseExpr(code)
		if err != nil {
			t.Fatal(err)
		}
		sizes := iconSizes(expr)
		ast.Inspect(expr, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "FontSize" && sizes[call] != want {
					t.Errorf("%s: icon attribute = %v, want %v", code, sizes[call], want)
				}
			}
			return true
		})
	}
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
		glyphSizes := iconSizes(f)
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
						if !glyphSizes[call] && !chainContainsIcon(sel.X) {
							t.Errorf("%s: hardcoded text FontSize(%s) is forbidden; use kit.CaptionFont/RowFont/DialogTitleFont/PageTitleFont", fset.Position(call.Pos()), lit.Value)
						}
					}
				}
			}
			return true
		})
	})
}

// Every call site names a message. Missing keys and argument mismatches
// must fail here, even when the app can fall back to the source catalog.
func TestMobileLocaleCatalogs(t *testing.T) {
	root := repoRoot(t)
	data, err := os.ReadFile(filepath.Join(root, "internal/mobile/i18n/locales/en.json"))
	if err != nil {
		t.Fatal(err)
	}
	var catalog map[string]string
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatal(err)
	}
	keys := make(map[string][]mygoi18n.Arg, len(catalog))
	for key, value := range catalog {
		msg, err := mygoi18n.ParseMessage(value)
		if err != nil {
			t.Fatalf("invalid message %q: %v", key, err)
		}
		keys[key] = msg.Args()
	}
	used := map[string]bool{}
	// The mobile packager reads these keys directly for native permission
	// prompts. They cannot use ICU arguments or depend on the running app.
	for _, key := range []string{"NSCameraUsageDescription", "NSPhotoLibraryUsageDescription", "NSLocalNetworkUsageDescription"} {
		if args, ok := keys[key]; !ok || len(args) != 0 {
			t.Errorf("expected a static permission message for %q", key)
		}
		used[key] = true
	}
	han := regexp.MustCompile("\\p{Han}")
	walkGoFiles(t, root, func(rel, abs string, isTest bool) {
		if !strings.HasPrefix(rel, "internal/mobile/") && !strings.HasPrefix(rel, "apps/mobile/") {
			return
		}
		data, err := os.ReadFile(abs)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			if han.MatchString(line) {
				t.Errorf("%s:%d: put translated copy in the mobile catalog and use English in tests", rel, i+1)
			}
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, rel, data, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		literal := func(x ast.Expr) string {
			lit, ok := x.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return ""
			}
			s, _ := strconv.Unquote(lit.Value)
			return s
		}
		ast.Inspect(file, func(node ast.Node) bool {
			if lit, ok := node.(*ast.BasicLit); ok && strings.Contains(lit.Value, "\\") {
				if s, _ := strconv.Unquote(lit.Value); han.MatchString(s) {
					t.Errorf("%s: use the mobile catalog for translations", fset.Position(lit.Pos()))
				}
			}
			call, ok := node.(*ast.CallExpr)
			if !ok || isTest || strings.HasPrefix(rel, "internal/mobile/i18n/") {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok || pkg.Name != "i18n" {
				return true
			}
			var want []mygoi18n.Arg
			switch sel.Sel.Name {
			case "Key", "T", "Matches":
			case "With":
				want = []mygoi18n.Arg{{Name: literal(call.Args[1])}}
			case "Count":
				want = []mygoi18n.Arg{{Name: "count", Kind: "plural"}}
			default:
				return true
			}
			key := literal(call.Args[0])
			if args, ok := keys[key]; !ok {
				t.Errorf("%s: use a defined mobile i18n key, got %q", fset.Position(call.Pos()), key)
			} else if !slices.Equal(args, want) {
				t.Errorf("%s: message %q expects %v, got %v", fset.Position(call.Pos()), key, args, want)
			}
			used[key] = true
			return true
		})
	})
	for key := range keys {
		if !used[key] {
			t.Errorf("unused mobile message %q", key)
		}
	}
}

func TestMobileUIStyleTokens(t *testing.T) {
	root := repoRoot(t)
	inlineColor := regexp.MustCompile(`ui\.(Hex|RGB|RGBA)\(\s*["0-9]`)
	style := regexp.MustCompile(`\.(Bold|SemiBold|FontWeight)\(|\.FontSize\(\s*(?:[0-9]|1[0-3])\s*\)`)
	walkGoFiles(t, root, func(rel, abs string, isTest bool) {
		if isTest || !strings.HasPrefix(rel, "internal/mobile/") && !strings.HasPrefix(rel, "apps/mobile/") {
			return
		}
		data, err := os.ReadFile(abs)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "//") {
				continue
			}
			if style.MatchString(line) || rel != "internal/mobile/style.go" && inlineColor.MatchString(line) {
				t.Errorf("%s:%d: use mobile theme colors and regular text at 14 DIP or above", rel, i+1)
			}
		}
	})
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
