package document

import (
	"bytes"
	"context"
	"errors"
	"html"
	"image"
	"image/png"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type obj = wire.Object
type testClient struct {
	wire.Client
	command   func(context.Context, obj) (obj, error)
	body      []byte
	downloads int
}

func (c *testClient) Command(ctx context.Context, request obj) (obj, error) {
	return c.command(ctx, request)
}
func (c *testClient) Download(_ context.Context, _ obj, dst io.Writer) error {
	c.downloads++
	_, err := dst.Write(c.body)
	return err
}

func TestPublishedFileVersionsAndPreviewLimits(t *testing.T) {
	const stamp = "source-version"
	rev := strings.Repeat("a", 64)
	cancels, opens := 0, 0
	c := &testClient{}
	c.command = func(_ context.Context, req obj) (obj, error) {
		data := req["data"].(obj)
		if req["kind"] == "cancel_file_transfer" && data["stream"] == "stream" {
			cancels++
			return nil, nil
		}
		if req["kind"] != "download_file" || data["worktree"] != "tree" {
			t.Fatalf("unexpected request %v", req)
		}
		opens++
		return obj{"kind": "file_download", "data": obj{"worktree": "tree", "path": data["path"], "stamp": stamp, "revision": rev, "stream": "stream", "size": len(c.body)}}, nil
	}
	src := Source{Path: "readme.md", Worktree: "tree", FileRevision: stamp}
	c.body = []byte("# Guide")
	for _, v := range []string{stamp, rev, ""} {
		src.FileRevision = v
		got, err := Read(t.Context(), c, src)
		if err != nil || got.Format != Markdown || got.Text != "# Guide" || got.FileRevision != rev {
			t.Fatalf("revision %q: %+v %v", v, got, err)
		}
	}
	src.FileRevision = "older"
	if _, err := Read(t.Context(), c, src); !errors.Is(err, wire.ErrFileChanged) || cancels != 1 || c.downloads != 3 {
		t.Errorf("stale transfer: %v cancels=%d downloads=%d", err, cancels, c.downloads)
	}
	src.FileRevision = ""
	c.body = make([]byte, MaxText+1)
	if _, err := Read(t.Context(), c, src); !errors.Is(err, ErrUnavailable) || cancels != 2 || c.downloads != 3 {
		t.Fatal("oversize file should release its stream before downloading")
	}
	src.Size = MaxText + 1
	if _, err := Read(t.Context(), c, src); !errors.Is(err, ErrUnavailable) || opens != 5 {
		t.Fatal("requested a known oversize file")
	}
	src.Size = 0
	c.body = []byte("abc\x00def")
	if _, err := Read(t.Context(), c, src); !errors.Is(err, ErrUnavailable) {
		t.Error("binary text rendered")
	}
	src.Path = "index.HTML"
	c.body = []byte("<b>Hello</b>")
	if got, err := Read(t.Context(), c, src); err != nil || got.Format != HTML || got.Text != string(c.body) {
		t.Errorf("html: %+v %v", got, err)
	}
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	src.Path = "photo.png"
	c.body = img.Bytes()
	if got, err := Read(t.Context(), c, src); err != nil || got.Bitmap == nil || got.Format != Image {
		t.Errorf("image: %+v %v", got, err)
	}
	before := opens
	load := (Links{Client: c, Origin: Origin{Worktree: "tree", Path: "docs/index.md"}}).loader(t.Context())
	for _, raw := range []string{"https://example.com/p.png", "notes.md", "../../outside.png"} {
		if _, err := load(raw); err == nil || opens != before {
			t.Errorf("implicit fetch for %q", raw)
		}
	}
	if pic, err := load("../photo.png"); err != nil || pic == nil {
		t.Fatalf("inline image: %v", err)
	}
	links := Links{Client: c, Origin: Origin{Session: "chat", Turn: "versioned", Worktree: "tree", Root: "/workspace", Path: "docs/guide.md"}, Published: []Source{
		{Session: "chat", Worktree: "tree", Path: "/workspace/photo.png", FileRevision: "stale"},
		{Session: "other", Worktree: "tree", Path: "photo.png", FileRevision: stamp},
		{Session: "chat", Worktree: "other", Path: "photo.png", FileRevision: stamp},
	}}
	before = c.downloads
	if _, err := links.loader(t.Context())("../photo.png"); !errors.Is(err, wire.ErrFileChanged) || c.downloads != before {
		t.Fatalf("inline image used a newer file: %v", err)
	}
	if file, ok := links.Resolve("../photo.png"); !ok || file.File.FileRevision != "stale" || file.File.Path != "photo.png" {
		t.Fatalf("tap lost captured path or version: %+v", file)
	}
	c.body = []byte("<svg viewBox='0 0 24 24'><circle cx='12' cy='12' r='4'/></svg>")
	if v, err := links.loader(t.Context())("mark.svg"); err != nil || v == nil {
		t.Fatalf("inline vector: %v", err)
	}
}

func TestReadOnlyArtifactAndCursor(t *testing.T) {
	item := func(id, session string, rev int) obj {
		return obj{"session": session, "turn": "turn", "id": id, "revision": rev, "title": "Example"}
	}
	after := "next"
	actual := item("a", "session", 2)
	body := "<div>Report</div>"
	requests := 0
	c := &testClient{}
	c.command = func(ctx context.Context, req obj) (obj, error) {
		requests++
		d := req["data"].(obj)
		if d["session"] != "session" {
			t.Fatalf("missing session: %v", req)
		}
		switch req["kind"] {
		case "list_artifacts":
			page := obj{"items": []obj{item("a", "session", 1)}, "next_after": "next"}
			if d["after"] != nil {
				if d["after"] != "next" {
					t.Fatal("wrong cursor")
				}
				page = obj{"items": []obj{actual, item("b", "session", 1)}}
				if after != "" {
					page["next_after"] = after
				}
			}
			return obj{"kind": "artifacts", "data": page}, nil
		case "read_artifact":
			if d["id"] != "a" || d["revision"] != uint32(2) {
				t.Fatalf("request lost its version: %v", req)
			}
			return obj{"kind": "artifact", "data": obj{"artifact": actual, "html": body}}, nil
		}
		t.Fatalf("unexpected command: %v", req)
		return nil, nil
	}
	if _, err := Artifacts(t.Context(), c, "session"); !errors.Is(err, ErrUnavailable) || requests != 2 {
		t.Fatalf("repeated cursor: %v requests=%d", err, requests)
	}
	after = ""
	list, err := Artifacts(t.Context(), c, "session")
	if err != nil || len(list) != 2 || list[0].Revision != 2 || list[1].ArtifactID != "b" {
		t.Fatalf("cursor merge: %+v %v", list, err)
	}
	if d, err := LookupArtifact(t.Context(), c, "session", "a"); err != nil || d != list[0] {
		t.Fatalf("lookup across pages: %+v %v", d, err)
	}
	if _, err := LookupArtifact(t.Context(), c, "session", "missing"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unknown ID: %v", err)
	}
	doc, err := Read(t.Context(), c, list[0])
	if err != nil || doc.Text != body || doc.Format != HTML {
		t.Fatalf("read artifact: %+v %v", doc, err)
	}
	for key, v := range map[string]any{"session": "other", "turn": "other", "revision": 3, "id": "b"} {
		old := actual[key]
		actual[key] = v
		if _, err := Read(t.Context(), c, list[0]); !errors.Is(err, ErrUnavailable) {
			t.Errorf("used mismatching %s", key)
		}
		actual[key] = old
	}
	for _, body = range []string{strings.Repeat("x", MaxHTML+1), " ", "invalid\x00html", "\xff"} {
		if _, err := Read(t.Context(), c, list[0]); !errors.Is(err, ErrUnavailable) {
			t.Error("loaded an invalid document")
		}
	}
	before := requests
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = Read(ctx, c, list[0]); !errors.Is(err, context.Canceled) || requests != before {
		t.Error("sent a cancelled request")
	}
}

func TestHTMLRemainsInOpaqueFrame(t *testing.T) {
	const source = "<h1>Doc</h1></iframe><script>test()</script>"
	for _, tint := range []*ui.Theme{ui.LightTheme(), ui.DarkTheme()} {
		page := htmlPage(source, htmlStyle(tint))
		for _, rule := range []string{"script-src 'unsafe-inline' 'unsafe-eval' data: blob:", "worker-src blob:"} {
			if strings.Count(html.UnescapeString(page), rule) != 2 {
				t.Fatalf("missing preview rule: %s", rule)
			}
		}
		if strings.Contains(page, source) || !strings.Contains(page, html.EscapeString(source)) || strings.Count(page, "<iframe ") != 1 || !strings.Contains(page, "sandbox=\"allow-scripts\"") || strings.Contains(page, "allow-same-origin") || strings.Count(html.UnescapeString(page), "connect-src 'none'") != 2 {
			t.Fatal("unexpected frame privileges")
		}
	}
}

func TestSaveCopyReleasesTemporaryFiles(t *testing.T) {
	var path string
	write := func(w io.Writer) error {
		path = w.(*os.File).Name()
		_, err := io.WriteString(w, "complete")
		return err
	}
	save := func(local, name string) (string, error) {
		data, err := os.ReadFile(local)
		if err != nil || string(data) != "complete" || name != "sample.html" {
			t.Fatal("incomplete picker input")
		}
		return "saved", nil
	}
	target, err := SaveCopy(t.Context(), "docs/sample.html", write, save)
	if target != "saved" || err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Error("temporary file retained")
	}
	failure := errors.New("picker refused copy")
	if _, err := SaveCopy(t.Context(), "sample.html", write, func(string, string) (string, error) {
		return "", failure
	}); !errors.Is(err, failure) {
		t.Fatalf("copy error lost: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Error("failed copy retained its temporary file")
	}
	ctx, cancel := context.WithCancel(t.Context())
	if _, err = SaveCopy(ctx, "sample.html", func(w io.Writer) error { cancel(); return write(w) }, save); !errors.Is(err, context.Canceled) {
		t.Fatal("saved after cancellation")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Error("cancelled temporary file retained")
	}
}
