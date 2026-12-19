package inbox

import (
	"encoding/json"
	"testing"

	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func TestAttachmentAfterOfflineRestart(t *testing.T) {
	dir := t.TempDir()
	r := openRepo(t, dir)
	file := Attachment{Item: record{"id": "a", "spec": record{
		"name": "chat.md", "size": json.Number("524288"), "media_type": "text/markdown", "revision": "private",
	}}, Image: record{"private": true}}
	r.saveMessages(t.Context(), "s", Timeline{Items: []Message{{Files: []Attachment{file}}}})
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = openRepo(t, dir)
	page, ok := r.cached(t.Context(), "s")
	if !ok || len(page.Items) != 1 || len(page.Items[0].Files) != 1 {
		t.Fatal("offline restart lost the attachment-only message")
	}
	got := page.Items[0].Files[0]
	if wire.AttachmentSize(got.Item) != 524288 || got.Image != nil || got.Item["spec"].(record)["revision"] != nil {
		t.Fatal("unexpected offline attachment metadata", got)
	}
}

func TestAttachmentOfflineFingerprint(t *testing.T) {
	f := Attachment{Item: record{"id": "a", "spec": record{"size": 3, "revision": "1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef", "worktree": "private"}}, Image: record{"id": "private source"}}
	want := wire.AttachmentFingerprint(f.Item, f.Image)
	for range 2 {
		p := offlinePage("s", Timeline{Items: []Message{{Files: []Attachment{f}}}})
		f = p.Items[0].Files[0]
		if len(want) != 64 || f.Image != nil || wire.AttachmentFingerprint(f.Item, nil) != want || f.Item["spec"].(record)["revision"] != nil {
			t.Fatal("public attachment lost its opaque cache key or exposed a source descriptor")
		}
	}
}

func TestAttachmentOfflineMetadata(t *testing.T) {
	for _, size := range []any{nil, -1, 0, 128, "256", float64(1.25), wire.MaxAttachmentBytes, wire.MaxAttachmentBytes + 1, record{"private": "content"}} {
		file := Attachment{Item: record{"id": "item", "spec": record{"name": "chat.png", "media_type": "image/png", "size": size, "worktree": "private", "revision": "private"}}, Image: record{"secret": "private"}}
		page := offlinePage("s", Timeline{Items: []Message{{Files: []Attachment{file}}}})
		cached := page.Items[0].Files[0]
		spec := cached.Item["spec"].(record)
		if cached.Name() != "chat.png" || cached.MediaType() != "image/png" || cached.Image != nil || spec["worktree"] != nil || spec["revision"] != nil {
			t.Fatal("wrong offline attachment", cached)
		}
		if n, ok := size.(int); ok && n >= 0 && n <= wire.MaxAttachmentBytes {
			if spec["size"] != int64(n) {
				t.Fatal("valid attachment size discarded", n, spec)
			}
		} else if _, ok := spec["size"]; ok {
			t.Fatal("invalid metadata retained", size, spec)
		}
	}
}
