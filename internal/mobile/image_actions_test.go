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
	"testing/synctest"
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
		if failure != nil {
			if _, err := os.Stat(filepath.Dir(shared)); !os.IsNotExist(err) {
				t.Fatal("failed handoff left its directory", err)
			}
			continue
		}
		now := time.Now()
		expireImageShares(root, "", now.Add(imageShareLifetime/2))
		if _, err := os.Stat(shared); err != nil {
			t.Fatal("startup reclaimed an active share", err)
		}
		expireImageShares(root, "", now.Add(2*imageShareLifetime))
		if _, err := os.Stat(filepath.Dir(shared)); !os.IsNotExist(err) {
			t.Fatal("startup retained an expired handoff", err)
		}
	}
}

func TestImageShareTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		base := t.TempDir()
		newShare := func() string {
			t.Helper()
			path := filepath.Join(base, "export")
			if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			file, err := shareImage(path, "image.png", func(mygo.ShareOptions) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			return file
		}
		first := newShare()
		// Both mtimes lie past the cutoff: simulate a rounded directory
		// timestamp and a wall-clock rollback after the marker was written.
		start := time.Now()
		for path, stamp := range map[string]time.Time{
			first:               start,
			filepath.Dir(first): start.Add(time.Second),
			filepath.Join(filepath.Dir(first), imageShareMarker): start.Add(2 * imageShareLifetime),
		} {
			if err := os.Chtimes(path, stamp, stamp); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(imageShareLifetime / 2)
		second := newShare()
		if _, err := os.Stat(first); err != nil {
			t.Fatal("timer removed an active handoff", err)
		}
		time.Sleep(imageShareLifetime / 2)
		synctest.Wait()
		if _, err := os.Stat(filepath.Dir(first)); !os.IsNotExist(err) {
			t.Fatal("wall clock prevented timer cleanup", err)
		}
		if _, err := os.Stat(second); err != nil {
			t.Fatal("first timer reclaimed a different handoff", err)
		}
	})
}

func TestImageShareLinkedBase(t *testing.T) {
	private := t.TempDir()
	base := filepath.Join(t.TempDir(), "tmp")
	if err := os.Symlink(private, base); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for _, mode := range []string{"timer", "startup"} {
		t.Run(mode, func(t *testing.T) {
			path := filepath.Join(base, "export")
			if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			file, err := shareImage(path, "image.png", func(mygo.ShareOptions) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Dir(file)
			if mode == "timer" {
				expireImageShares(base, filepath.Base(dir), time.Time{})
			} else {
				now := time.Now()
				for _, recent := range []string{dir, filepath.Join(dir, imageShareMarker)} {
					original, err := os.Stat(recent)
					if err != nil {
						t.Fatal(err)
					}
					fresh := now.Add(2 * imageShareLifetime)
					if err := os.Chtimes(recent, fresh, fresh); err != nil {
						t.Fatal(err)
					}
					expireImageShares(base, "", fresh)
					if _, err := os.Stat(file); err != nil {
						t.Fatal("startup ignored a recent timestamp", recent, err)
					}
					if err := os.Chtimes(recent, original.ModTime(), original.ModTime()); err != nil {
						t.Fatal(err)
					}
				}
				expireImageShares(base, "", now.Add(2*imageShareLifetime))
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatal("expired share retained under linked base", err)
			}
		})
	}
}

func TestImageShareCleanupBoundaries(t *testing.T) {
	root := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	newShare := func() string {
		t.Helper()
		path := filepath.Join(root, "export")
		must(os.WriteFile(path, []byte("image"), 0600))
		file, err := shareImage(path, "picture.png", func(mygo.ShareOptions) error { return nil })
		must(err)
		return file
	}
	legacy := filepath.Join(root, "sailry-image-share-123")
	must(os.Mkdir(legacy, 0700))
	unmarked := newShare()
	must(os.Remove(filepath.Join(filepath.Dir(unmarked), imageShareMarker)))
	extra := newShare()
	other := filepath.Join(filepath.Dir(extra), "unrelated")
	must(os.WriteFile(other, []byte("other"), 0600))
	changed := newShare()
	later := time.Now().Add(time.Minute)
	must(os.Chtimes(changed, later, later))
	wrongMarker := newShare()
	must(os.WriteFile(filepath.Join(filepath.Dir(wrongMarker), imageShareMarker), []byte("someone-else/picture.png"), 0600))
	for _, file := range []string{unmarked, extra, changed, wrongMarker} {
		expireImageShares(root, filepath.Base(filepath.Dir(file)), time.Time{})
	}
	expired := newShare()
	expireImageShares(root, "", time.Now().Add(2*imageShareLifetime))
	if _, err := os.Stat(expired); !os.IsNotExist(err) {
		t.Fatal("valid expired handoff was skipped", err)
	}
	for _, path := range []string{legacy, unmarked, extra, other, changed, wrongMarker} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("unexpected deletion of %q: %v", path, err)
		}
	}
}

func TestImageShareCleanupSkipsLinks(t *testing.T) {
	for _, kind := range []string{"cache", "directory", "marker", "image"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "export")
			if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			file, err := shareImage(path, "photo.jpg", func(mygo.ShareOptions) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			link := file
			switch kind {
			case "cache":
				link = filepath.Join(root, imageShareCache)
			case "directory":
				link = filepath.Dir(file)
			case "marker":
				link = filepath.Join(filepath.Dir(file), imageShareMarker)
			}
			target := filepath.Join(root, "unrelated")
			if err := os.Rename(link, target); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			expireImageShares(root, filepath.Base(filepath.Dir(file)), time.Time{})
			expireImageShares(root, "", time.Now().Add(2*imageShareLifetime))
			if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Fatal("cleanup removed a link", err)
			}
			if data, err := os.ReadFile(file); err != nil || string(data) != "original" {
				t.Fatal("cleanup followed a link", err)
			}
		})
	}
}
