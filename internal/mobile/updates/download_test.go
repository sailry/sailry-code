package updates

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sailry/sailry-code/internal/product"
)

func apkFixture(body string) asset {
	return asset{Name: "Sailry-android-arm64.apk", Label: "Android build 67", State: "uploaded", Size: int64(len(body)), URL: releaseList + "/download/v0.6.1/Sailry-android-arm64.apk", Digest: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(body)))}
}

func TestAndroidDownloadRejectsBadFiles(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		change     func(*asset)
	}{
		{"truncated", "tes", nil}, {"extra bytes", "test1", nil}, {"incorrect digest", "tEst", nil},
		{"missing digest", "test", func(a *asset) { a.Digest = "" }}, {"invalid digest", "test", func(a *asset) { a.Digest = "sha256:" + strings.Repeat("x", 64) }},
		{"oversize", "test", func(a *asset) { a.Size = 1 << 30 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := apkFixture("test")
			if tc.change != nil {
				tc.change(&a)
			}
			dir := t.TempDir()
			calls := 0
			err := download(t.Context(), transportFunc(func(r *http.Request) (*http.Response, error) { calls++; return response(200, tc.body), nil }), dir, a, true, func(progress) {})
			if !errors.Is(err, errVerification) || calls > 1 || tc.change != nil && calls != 0 {
				t.Fatalf("%v after %d calls", err, calls)
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) > 0 {
				t.Fatalf("unverified files: %v, %v", files, err)
			}
		})
	}
}

func TestAndroidMirrorsFallBackAndRestrictRedirects(t *testing.T) {
	a := apkFixture("test")
	dir := t.TempDir()
	mirrors := strings.Fields(product.Desktop().Release.GitHubMirrors)
	calls := 0
	var last progress
	err := download(t.Context(), transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls <= len(mirrors) {
			if r.URL.String() != "https://"+mirrors[calls-1]+"/"+a.URL {
				t.Fatalf("unexpected mirror %s", r.URL)
			}
			return response(302, ""), nil
		}
		if r.URL.String() == a.URL {
			res := response(302, "")
			res.Header.Set("Location", "https://release-assets.githubusercontent.com/test")
			return res, nil
		}
		if r.URL.Host != "release-assets.githubusercontent.com" {
			t.Fatalf("unexpected redirect %s", r.URL)
		}
		return response(200, "test"), nil
	}), dir, a, true, func(p progress) { last = p })
	if err != nil || !last.fallback || last.bytes != 4 || calls != len(mirrors)+2 {
		t.Fatalf("%v %+v calls=%d", err, last, calls)
	}
}

func TestCancelAndroidDownloadCleansTempFile(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	dir := t.TempDir()
	body := strings.Repeat("a", 128<<10)
	a := apkFixture(body)
	err := download(ctx, transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != a.URL {
			t.Error("unexpected mirror")
		}
		return response(200, body), nil
	}), dir, a, false, func(p progress) {
		if p.bytes > 0 {
			cancel()
		}
	})
	files, readErr := os.ReadDir(dir)
	if !errors.Is(err, context.Canceled) || readErr != nil || len(files) > 0 {
		t.Fatalf("%v %v %v", err, readErr, files)
	}
}

type fakeInstaller struct {
	dir   string
	calls int
}

func (f *fakeInstaller) cache(context.Context) (string, error) { return f.dir, nil }
func (f *fakeInstaller) install(_ context.Context, name string, build int) (bool, error) {
	if _, err := os.Stat(filepath.Join(f.dir, name)); err != nil || build != 67 {
		return false, errVerification
	}
	f.calls++
	return f.calls == 1, nil
}

func TestAndroidUpdateControls(t *testing.T) {
	replies := make(chan func(), 32)
	v := New(t.Context(), false, func(f func()) { replies <- f }, func() {})
	defer v.Close()
	v.app = installed{os: "android", arch: "arm64", version: "0.5.5", build: 66}
	v.open = func(string) error { t.Fatal("Android opened a browser"); return nil }
	f := &fakeInstaller{dir: t.TempDir()}
	v.installer = f
	body := strings.Repeat("x", 128<<10)
	a := apkFixture(body)
	flag := false
	data, _ := json.Marshal(release{Tag: "v0.6.1", Draft: &flag, Preview: &flag, Page: releasePage("v0.6.1"), Assets: []asset{a}})
	v.transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == source {
			return response(200, string(data)), nil
		}
		if r.URL.String() != "https://"+strings.Fields(product.Desktop().Release.GitHubMirrors)[0]+"/"+a.URL {
			t.Error("unexpected download URL")
		}
		return response(200, body), nil
	})
	screen := newScreen(t, v, 375, 820)
	click := func(name string) {
		t.Helper()
		if err := screen.Click(name); err != nil {
			t.Fatalf("%v %v", err, screen.Texts())
		}
	}
	apply := func() {
		t.Helper()
		select {
		case fn := <-replies:
			fn()
			screen.Frame()
		case <-time.After(2 * time.Second):
			t.Fatal("missing update reply")
		}
	}
	click("Check for updates")
	apply()
	if screen.HasText("View releases on GitHub") {
		t.Fatal(screen.Texts())
	}
	click("GitHub mirror")
	click("Download update")
	apply()
	apply()
	if !screen.HasText("50%   0.1 / 0.1 MiB") || !screen.HasText("Cancel") {
		t.Fatal(screen.Texts())
	}
	apply()
	apply()
	if f.calls != 0 || !screen.HasText("Install update") {
		t.Fatal(screen.Texts())
	}
	click("Install update")
	if !screen.HasText("Opening installer") || screen.HasText("Check for updates") {
		t.Fatal(screen.Texts())
	}
	apply()
	if v.message != "update_permission" || !v.ready || !screen.HasText("Allow installs from Sailry in Settings, then tap Install update again") {
		t.Fatal(screen.Texts())
	}
	click("Install update")
	apply()
	if f.calls != 2 || v.message != "" || screen.HasText("Allow installs from Sailry in Settings, then tap Install update again") {
		t.Fatal(screen.Texts())
	}
	v.app.preview = true
	screen.Frame()
	click("Check for updates")
	apply()
	v.visit()
	if screen.HasText("Install update") || screen.HasText("Download update") || screen.HasText("View releases on GitHub") {
		t.Fatal(screen.Texts())
	}
}

func TestDownloadRetryIgnoresCancelledResult(t *testing.T) {
	replies := make(chan func(), 16)
	v := New(t.Context(), false, func(f func()) { replies <- f }, func() {})
	defer v.Close()
	v.app = installed{os: "android", arch: "arm64", version: "0.5.5", build: 66}
	v.apk, v.state = apkFixture("test"), available
	v.installer = &fakeInstaller{dir: t.TempDir()}
	started := make(chan struct{})
	v.transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		close(started)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	v.startDownload()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("missing download")
	}
	v.cancelDownload()
	next := func() func() {
		t.Helper()
		select {
		case f := <-replies:
			return f
		case <-time.After(time.Second):
			t.Fatal("missing callback")
			return nil
		}
	}
	progress, finish := next(), next()
	v.transport = transportFunc(func(*http.Request) (*http.Response, error) { return response(503, ""), nil })
	v.startDownload()
	progress()
	finish()
	if v.stop == nil || v.message != "" || v.ready {
		t.Fatal("cancelled result replaced retry")
	}
	next()()
	next()()
	if v.message != "update_download_failed" || v.stop != nil || v.ready {
		t.Fatal("download failure did not allow retry")
	}
	v.transport = transportFunc(func(*http.Request) (*http.Response, error) { return response(200, "test"), nil })
	v.startDownload()
	next()()
	next()()
	next()()
	if !v.ready || v.message != "" {
		t.Fatal("verified retry not ready")
	}
}
