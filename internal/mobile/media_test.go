package mobile

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func TestAttachmentDemoFlow(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	ch := a.overview.Chats[4]
	a.openThread(ch)
	th := a.thread
	v := ui.NewTester(a.view, 390, 844)
	v.SetInsets(48, 0, 34, 0)
	tap(t, v, "More actions")
	tap(t, v, "File")
	if len(th.files) != 1 || th.issue != "" || a.client != nil || th.attaching {
		t.Fatal("file selection must complete locally")
	}
	f := th.files[0]
	tap(t, v, "Preview "+f.Name())
	if a.reader == nil || a.reader.attachment == nil || a.reader.saving || !v.HasText("Mobile") || !v.HasText(attachmentSize(f)) || !v.HasText("Save attachment") {
		t.Fatal("incomplete file preview", v.Texts())
	}
	p := a.reader
	tap(t, v, "Close")
	if a.reader != nil || p.ctx.Err() == nil || len(th.files) != 1 {
		t.Fatal("closing a preview should only cancel the sheet")
	}
	tap(t, v, "Send")
	if len(th.files) != 0 || len(th.items[len(th.items)-2].Files) != 1 {
		t.Fatal("the attachment did not move into its message")
	}
	tap(t, v, "Preview "+f.Name())
	a.back()
	v.Frame()
	v.Advance(300 * time.Millisecond)
	if th.menu != "" || a.thread != th || a.reader != nil {
		t.Fatal("back left the chat instead of the preview")
	}
	tap(t, v, "More actions")
	tap(t, v, "Camera")
	photo := th.files[0]
	tap(t, v, "Remove "+photo.Name())
	if len(th.files) != 0 || th.issue != "" {
		t.Fatal("remove must only discard the draft attachment")
	}
	tap(t, v, "More actions")
	tap(t, v, "Photos")
	tap(t, v, "Send")
	tap(t, v, "Preview "+photo.Name())
	if a.reader == nil || a.reader.attachment == nil || a.reader.saving || !v.HasText(photo.Name()) || !v.HasText(attachmentSize(photo)) {
		t.Fatal("missing image header", v.Texts())
	}
	if asset := a.mediaAsset(time.Now(), *a.reader.attachment, true); asset == nil || asset.bitmap == nil || !bytes.HasPrefix(asset.data, []byte("\x89PNG")) {
		t.Fatal("image has no local preview")
	}
	tap(t, v, "Close")
	a.back()
	a.openThread(ch)
	if files := a.thread.items[len(a.thread.items)-2].Files; len(files) != 1 || files[0].Name() != photo.Name() {
		t.Fatal("reopening chat lost its image")
	}
}

func TestAttachmentOfflineAndCache(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	a.openThread(a.overview.Chats[4])
	th := a.thread
	a.demo = nil
	f := inbox.Attachment{Item: wire.Object{"id": "a", "spec": wire.Object{"name": "design.png", "size": 12288, "media_type": "image/png"}}}
	th.items = []inbox.Message{{ID: "m", Files: []inbox.Attachment{f}}}
	v := ui.NewTester(a.view, 320, 640)
	tap(t, v, "Preview design.png")
	if !v.HasText("Not available offline") || !v.HasText("12 KB") || th.media.loading != 0 {
		t.Fatal(v.Texts())
	}
	live := inbox.Attachment{Item: wire.Object{"id": "a", "spec": wire.Object{"name": "design.png", "media_type": "image/png", "size": 12288, "revision": "r"}}}
	th.items[0].Files[0] = live
	th.ready = true
	asset := &mediaAsset{id: "a", revision: "r", bitmap: signInPreview().bitmap}
	th.media.recent = []*mediaAsset{asset}
	v.Frame()
	if v.HasText("Not available offline") || attachmentRevision(*a.reader.attachment) != "r" || a.mediaAsset(time.Now(), live, true) != asset {
		t.Fatal("live data did not replace the public placeholder")
	}
	a.closeThread()
	if th.media.recent != nil || a.reader != nil {
		t.Fatal("chat retained media")
	}
}

type attachmentClient struct {
	wire.Client
	data    []byte
	calls   int
	failure error
}

func (*attachmentClient) Upload(context.Context, string, string) (wire.Object, error) {
	panic("unexpected upload")
}
func (c *attachmentClient) Attachment(_ context.Context, _ string, _, _ wire.Object, thumb bool, out io.Writer) error {
	if thumb {
		panic("cannot save a thumbnail")
	}
	c.calls++
	_, err := out.Write(c.data)
	if c.failure != nil {
		return c.failure
	}
	return err
}

func TestAttachmentExplicitSave(t *testing.T) {
	client := &attachmentClient{data: []byte("original")}
	f := sampleAttachment("files")
	data := f.Item["sample"].(*mediaAsset).data
	var temp string
	save := func(path, name string) (string, error) {
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, data) || name != f.Name() {
			t.Fatalf("bad saved content %q %v", got, err)
		}
		temp = path
		return "target", nil
	}
	if target, err := saveAttachment(t.Context(), client, "", f, data, save); target != "target" || err != nil || client.calls != 0 {
		t.Fatalf("failed local save: %q %v", target, err)
	}
	if _, err := os.Stat(temp); !os.IsNotExist(err) {
		t.Fatal("temporary document retained")
	}
	data = client.data
	client.failure = io.ErrUnexpectedEOF
	wrong := func(string, string) (string, error) { t.Fatal("offered a partial file"); return "", nil }
	if _, err := saveAttachment(t.Context(), client, "", f, nil, wrong); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	client.failure = nil
	if _, err := saveAttachment(t.Context(), client, "", f, nil, save); err != nil || client.calls != 2 {
		t.Fatal("explicit retry failed", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := saveAttachment(ctx, client, "", f, nil, wrong); !errors.Is(err, context.Canceled) || client.calls != 2 {
		t.Fatal("closed sheet started a transfer", err)
	}
}

func TestAttachmentLimits(t *testing.T) {
	for _, n := range []int{480, 481} {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, n, 10))); err != nil {
			t.Fatal(err)
		}
		if (document.Thumbnail(b.Bytes()) != nil) != (n == 480) {
			t.Fatal("unexpected thumbnail bound", n)
		}
	}
	now := time.Now()
	var m mediaState
	for range 16 {
		m.recent = append(m.recent, &mediaAsset{shown: now})
	}
	if m.reserve(now, false) || !m.reserve(now, true) || len(m.recent) != 15 {
		t.Fatal("cache churned visible entries or blocked explicit preview")
	}
	m.loading = 2
	if m.reserve(now, true) {
		t.Fatal("too many transfers")
	}
	for _, size := range []int64{-1, 0, 64 << 10, 64<<10 + 1, wire.MaxAttachmentBytes + 1} {
		f := inbox.Attachment{Item: wire.Object{"spec": wire.Object{"name": "file.md", "size": size}}}
		if textPreview(f) != (size >= 0 && size <= 64<<10) {
			t.Fatal("unbounded document preview", size)
		}
	}
}

type previewProbe struct {
	attachmentClient
	thumb chan bool
	done  chan struct{}
}

func (c *previewProbe) Attachment(ctx context.Context, _ string, _, _ wire.Object, thumbnail bool, _ io.Writer) error {
	c.thumb <- thumbnail
	<-ctx.Done()
	close(c.done)
	return ctx.Err()
}

func TestAttachmentRetryUsesOnlyThumbnail(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	a.openThread(a.overview.Chats[4])
	th := a.thread
	probe := &previewProbe{thumb: make(chan bool, 2), done: make(chan struct{})}
	a.client, a.demo, a.overview.Connected = probe, nil, true
	th.ready = true
	f := inbox.Attachment{Item: wire.Object{"id": "selected", "spec": wire.Object{"name": "large.png", "media_type": "image/png", "size": 40 << 20, "revision": "r"}}}
	th.items = []inbox.Message{{ID: "m", Files: []inbox.Attachment{f}}}
	th.media = mediaState{recent: []*mediaAsset{{id: "selected", revision: "r", failed: true}}}
	v := ui.NewTester(a.view, 390, 844)
	tap(t, v, "Preview large.png")
	if th.media.loading != 0 || !v.HasText("Retry preview") {
		t.Fatal("failed preview retried without an explicit tap", v.Texts())
	}
	tap(t, v, "Retry preview")
	select {
	case thumb := <-probe.thumb:
		if !thumb || th.media.loading != 1 {
			t.Fatal("preview retry downloaded an original or started multiple transfers")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("preview did not retry")
	}
	a.reset()
	select {
	case <-probe.done:
	case <-time.After(3 * time.Second):
		t.Fatal("closing chat left a transfer running")
	}
}
