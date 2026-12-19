package resources

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func sampleDiff() object {
	return object{"path": "README.md", "scope": "unstaged", "text": "@@ -1,7 +1,7 @@\n # Harbor API\n \n-Use Node 20 or Go 1.26.\n+Use Node 22 or Go 1.27.\n \n ## Run tests\n \n     go test ./..."}
}

func (v *View) exampleDiff()                  { v.showDiff(sampleDiff()) }
func (v *View) samplePath(name string) string { return "files/" + v.project + "/" + name }

func (v *View) projectFiles() []object {
	title, command := "Harbor API", "go test ./..."
	switch v.project {
	case "lumen":
		title, command = "Lumen Web", "pnpm test"
	case "mobile":
		title, command = "Mobile UI", "pnpm test"
	case "go":
		title = "sailry-go"
	}
	readme := "# " + title + "\n\nA compact service for managing reservations and availability.\n\n## Requirements\n\nUse `Node 22` or `Go 1.27`.\n\n## Run tests\n\n```sh\n" + command + "\n```\n\n## Local development\n\nStart the API with the local configuration.\n\n    make dev\n\n## Checks\n\n- Verify the database connection\n- Run the test suite before merging\n"
	items := []object{
		{"name": ".gitignore", "text": ".env.local\ncoverage/\ndist/\n.cache/\n"},
		{"name": "go.mod", "text": "module harbor/api\n\ngo 1.27\n"},
		{"name": "Makefile", "text": ".PHONY: test\ntest:\n\t" + command + "\n"},
		{"name": "README.md", "text": readme},
		{"name": "server.yml", "text": "server:\n  port: 8080\n  log_level: info\n"},
		{"name": "cmd/main.go", "text": "package main\n\nimport \"harbor/api/internal\"\n\nfunc main() {\n    internal.Serve()\n}\n"},
		{"name": "internal/server.go", "text": "package internal\n\nimport \"net/http\"\n\nfunc Serve() {\n    http.ListenAndServe(\":8080\", nil)\n}\n"},
		{"name": "internal/auth/login.go", "text": loginSource},
		{"name": "internal/auth/login_test.go", "text": loginTest},
		{"name": "scripts/check.sh", "text": "#!/bin/sh\nset -e\n" + command + "\n"},
	}
	if len(v.art) > 0 {
		items = append(items, object{"name": "public.svg", "text": string(v.art), "binary": true})
	}
	active := items[:0]
	for _, f := range items {
		key := v.samplePath(wire.String(f, "name"))
		if v.sample["trash/"+key] == true {
			continue
		}
		if text, ok := v.sample[key].(string); ok {
			f["text"] = text
		}
		active = append(active, f)
	}
	return active
}

func (v *View) searchExample(query string) object {
	var matches []object
	for _, f := range v.projectFiles() {
		if f["binary"] == true {
			continue
		}
		for i, line := range strings.Split(wire.String(f, "text"), "\n") {
			if strings.Contains(strings.ToLower(line), strings.ToLower(query)) {
				matches = append(matches, object{"path": f["name"], "line": line, "line_number": i + 1})
			}
		}
	}
	return object{"matches": matches}
}

func (v *View) openExample(name string) { v.openExampleAt(name, 0) }

func (v *View) openExampleAt(name string, line int64) {
	for _, item := range v.projectFiles() {
		if item["name"] == name {
			v.file = object{"path": name, "text": item["text"], "binary": item["binary"] == true}
			if item["binary"] == true {
				v.vector, _ = ui.ParseSVG(v.art)
			}
			v.path = name
			v.draft = item["text"].(string)
			v.readAt(line)
			return
		}
	}
	v.issue = i18n.T("file_not_found")
}

func (v *View) example() {
	switch v.section {
	case "files":
		var dirs, files []object
		known := map[string]bool{}
		prefix := ""
		if v.folder != "" {
			prefix = v.folder + "/"
		}
		for _, f := range v.projectFiles() {
			name, ok := strings.CutPrefix(wire.String(f, "name"), prefix)
			if !ok {
				continue
			}
			if dir, _, found := strings.Cut(name, "/"); found {
				if !known[dir] {
					dirs = append(dirs, object{"kind": "directory", "name": dir})
					known[dir] = true
				}
				continue
			}
			files = append(files, object{"kind": "file", "name": name, "size": len(wire.String(f, "text"))})
		}
		v.rowsRevision++
		v.listing = object{"entries": append(dirs, files...)}
	case "git":
		v.exampleGit()
	case "ports":
		v.mappings = []mapping{{remote: 3000, local: 51828}}
	}
}

const loginSource = `package auth

import (
    "context"
    "errors"
)

func Login(ctx context.Context, email string) error {
    if email == "" {
        return errors.New("missing email")
    }
    user, err := Load(ctx, email)
    if err != nil {
        return err
    }

    return user.Validate()
}
`

const loginTest = `package auth

import (
    "context"
    "errors"
    "testing"
)

func TestBlankEmail(t *testing.T) {
    err := Login(t.Context(), "")
    if err == nil {
        t.Fatal("missing email was accepted")
    }
    if err.Error() != "missing email" {
        t.Fatalf("unexpected error: %v", err)
    }
}

func TestCancelledLogin(t *testing.T) {
    ctx, cancel := context.WithCancel(t.Context())
    cancel()

    err := Login(ctx, "user@example.org")
    if !errors.Is(err, context.Canceled) {
        t.Fatalf("expected cancellation, got %v", err)
    }
}
`
