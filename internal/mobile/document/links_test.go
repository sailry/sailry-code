package document

import "testing"

func TestResolveLinksInsideTheirOrigin(t *testing.T) {
	const id = "4c23bedd-7055-4683-9185-ed1cabe74115"
	origin := Origin{Session: id, Turn: "turn", Worktree: "tree", Root: "/work/repo", Path: "docs/index.md"}
	for raw, want := range map[string]string{
		"./page.md#guide": "docs/page.md", "../media/cover%20image.png": "media/cover image.png",
		"/work/repo/picture.jpg": "picture.jpg", "file:///work/repo/index.html": "index.html", "./main.go:37:12": "docs/main.go",
	} {
		got, ok := Resolve(origin, raw)
		if !ok || got.File.Path != want || got.File.Worktree != "tree" || got.File.Session != id || got.File.Turn != "turn" {
			t.Errorf("link %q resolved to %+v", raw, got)
		}
	}
	for _, raw := range []string{"", "//server/path", "file://example.com/host", "../../other.md", "..%2f..%2fother.md", "/work/repo-copy/notes.md", "file:///work/repo/../notes.md", "/etc/hosts", "bad%00path.md", "javascript:alert(1)", "data:text/html,noop", "https://user:pass@example.com", "http://example.com", "sailry-task://0004", "sailry-session://" + id + "/junk", "sailry-image:x/-1", "sailry-image:a%00b/0", "sailry-image:a/0?", "sailry-artifact://invalid"} {
		if got, ok := Resolve(origin, raw); ok {
			t.Errorf("unexpected resolution of %q: %+v", raw, got)
		}
	}
	for raw, want := range map[string]Target{
		"sailry-session://" + id: {Session: id}, "sailry-artifact://" + id: {Artifact: id},
		"sailry-image:job/call/2": {Image: "job/call/2"}, "sailry-image:call%2Did/3": {Image: "call-id/3"}, "sailry-task://T-9": {Task: 9}, "#intro": {Anchor: "intro"},
		"https://example.org/help": {Web: "https://example.org/help"}, "http://127.0.0.1:8080/": {Web: "http://127.0.0.1:8080/"},
	} {
		if got, ok := Resolve(origin, raw); !ok || got != want {
			t.Errorf("link %q resolved to %+v", raw, got)
		}
	}
	origin.Root = "C:\\Projects\\Demo"
	for _, raw := range []string{"file:///C:/Projects/Demo/a.md", "c:\\projects\\demo\\a.md"} {
		if got, ok := Resolve(origin, raw); !ok || got.File.Path != "a.md" {
			t.Errorf("drive link %q resolved to %+v", raw, got)
		}
	}
	if _, ok := Resolve(Origin{}, "index.html"); ok {
		t.Fatal("used a path without a selected worktree")
	}
}
