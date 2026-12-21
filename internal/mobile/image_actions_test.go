package mobile

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func TestMessageImageActions(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	a.openThread(a.overview.Chats[4])
	photo := sampleAttachment("photos")
	a.thread.items = []inbox.Message{{ID: "image", Files: []inbox.Attachment{photo}}}
	v := newTester(t, a.view, 390, 844)
	v.SetInsets(48, 0, 34, 0)
	r, ok := v.Find(i18n.With("attachment_preview_name", "file", photo.Name()))
	if !ok {
		t.Fatal(v.Texts())
	}
	x, y := r.X+r.W/2, r.Y+r.H/2
	testFingerDown(v, x, y)
	v.Advance(time.Second)
	testFingerUp(v, x, y)
	v.Advance(250 * time.Millisecond)
	if a.reader != nil || !v.HasText(i18n.T("message_quote")) || !v.HasText(i18n.T("image_save_original")) || !v.HasText(i18n.T("image_copy")) || !v.HasText(i18n.T("image_share")) {
		t.Fatal("long press should show only the image menu", v.Texts())
	}
	tap(t, v, i18n.T("message_quote"))
	if a.thread.quote == nil || a.thread.quote.image == nil || a.thread.quote.image.Name() != photo.Name() || a.reader != nil {
		t.Fatal("quote did not select the pressed image")
	}
}

func TestOriginalImageLimits(t *testing.T) {
	client := &attachmentClient{data: []byte("original")}
	spec := wire.Object{"media_type": "image/jpeg", "name": "file.jpg", "size": len(client.data)}
	file := inbox.Attachment{Item: wire.Object{"id": "image", "spec": spec}}
	data, err := originalImage(t.Context(), client, "chat", file)
	if err != nil || !bytes.Equal(data, client.data) || client.calls != 1 {
		t.Fatal("original not returned", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = originalImage(ctx, client, "chat", file); !errors.Is(err, context.Canceled) || client.calls != 1 {
		t.Fatal("cancelled transfer started", err)
	}
	for _, n := range []int64{0, -1, document.Image.Limit() + 1} {
		spec["size"] = n
		if _, err = originalImage(t.Context(), client, "chat", file); err == nil || client.calls != 1 {
			t.Fatal("unbounded transfer started", n)
		}
	}
	spec["size"] = len(client.data) + 1
	if _, err = originalImage(t.Context(), client, "chat", file); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal("short original accepted", err)
	}
	spec["size"] = len(client.data) - 1
	if _, err = originalImage(t.Context(), client, "chat", file); !errors.Is(err, document.ErrUnavailable) {
		t.Fatal("oversized original accepted", err)
	}
}

func TestClipboardPNG(t *testing.T) {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 600, 3)), nil); err != nil {
		t.Fatal(err)
	}
	data, err := clipboardPNG(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	pic, err := png.Decode(bytes.NewReader(data))
	if err != nil || pic.Bounds() != image.Rect(0, 0, 600, 3) {
		t.Fatal("copy should preserve the original resolution", err)
	}
	if _, err := clipboardPNG([]byte("not an image")); err == nil {
		t.Fatal("invalid image accepted")
	}
}

func TestShareImageLifetime(t *testing.T) {
	for _, failure := range []error{nil, errors.New("no share sheet")} {
		root := t.TempDir()
		path := filepath.Join(root, "export")
		if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
		var shared string
		_, err := shareImage(path, "image.jpg", func(options mygo.ShareOptions) error {
			shared = options.Files[0]
			return failure
		})
		if err != failure || filepath.Base(shared) != "image.jpg" {
			t.Fatal("wrong share handoff", shared, err)
		}
		data, err := os.ReadFile(shared)
		if failure == nil && (err != nil || string(data) != "original") || failure != nil && !os.IsNotExist(err) {
			t.Fatal("incorrect lifetime after the share sheet returned", err)
		}
	}
}
