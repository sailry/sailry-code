package updates

import (
	"context"

	"errors"
	"io"
	"net/http"

	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

const (
	releaseList = "https://github.com/sailry/sailry-code/releases"
	source      = "https://api.github.com/repos/sailry/sailry-code/releases/latest"
	stable      = `{"tag_name":"v0.6.1","draft":false,"prerelease":false,"html_url":"https://github.com/sailry/sailry-code/releases/tag/v0.6.1","assets":[{"name":"Sailry-android-arm64.apk","browser_download_url":"https://invalid.example/wrong.apk"}]}`
)

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{"Location": {"https://invalid.example/redirect"}}}
}

func TestTrustedReleaseMetadata(t *testing.T) {
	if releasePage("") != releaseList || releasePage("../download/test") != releaseList {
		t.Fatal("untrusted browser target")
	}
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"redirect", 302, stable}, {"draft", 200, strings.Replace(stable, `"draft":false`, `"draft":true`, 1)},
		{"prerelease", 200, strings.Replace(stable, `"prerelease":false`, `"prerelease":true`, 1)},
		{"unexpected tag", 200, strings.ReplaceAll(stable, "v0.6.1", "v0.6.1-rc.1")},
		{"unexpected host", 200, strings.Replace(stable, "github.com", "github.com.example", 1)},
		{"wrong repo", 200, strings.Replace(stable, "/sailry-code/", "/sailry-harness/", 1)},
		{"oversize", 200, stable + strings.Repeat(" ", metadataLimit)},
		{"missing flag", 200, strings.Replace(stable, `"draft":false,`, "", 1)},
		{"trailing data", 200, stable + stable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			tag, err := latest(t.Context(), transportFunc(func(r *http.Request) (*http.Response, error) {
				requests++
				if r.URL.String() != source {
					t.Errorf("unexpected request %s", r.URL)
				}
				return response(tc.status, tc.body), nil
			}))
			if err == nil || tag.Tag != "" || requests != 1 {
				t.Fatalf("accepted release %q after %d requests", tag.Tag, requests)
			}
		})
	}
}

func TestManualCheck(t *testing.T) {
	replies := make(chan func(), 1)
	v := New(t.Context(), false, func(f func()) { replies <- f }, func() {})
	defer v.Close()
	var requests atomic.Int32
	v.transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != source || r.Method != "GET" {
			t.Error("unexpected request")
		}
		if requests.Add(1) == 1 {
			return response(429, ""), nil
		}
		return response(200, stable), nil
	})
	var link string
	v.open = func(url string) error { link = url; return errors.New("no browser") }
	screen := newScreen(t, v, 375, 800)
	if requests.Load() != 0 || v.checking || v.Back() {
		t.Fatal("manual check started on open")
	}
	click := func(name string) {
		t.Helper()
		if err := screen.Click(name); err != nil {
			t.Fatalf("%v %v", err, screen.Texts())
		}
	}
	apply := func() {
		t.Helper()
		select {
		case f := <-replies:
			f()
			screen.Frame()
		case <-time.After(time.Second):
			t.Fatal("no completion")
		}
	}
	click("Check for updates")
	if !screen.HasText("Checking") {
		t.Fatal(screen.Texts())
	}
	v.check()
	apply()
	if requests.Load() != 1 || !v.failed || v.checking {
		t.Fatal("retry unavailable or concurrent checks")
	}
	click("Try again")
	apply()
	if v.failed || !slices.Contains(screen.Texts(), "v0.6.1") {
		t.Fatal(screen.Texts())
	}
	click("View releases on GitHub")
	if link != releaseList+"/tag/v0.6.1" || !v.browserError || !screen.HasText("Could not open the browser") || requests.Load() != 2 {
		t.Fatal("wrong external target or extra network requests", link)
	}
}

func TestDemoIsOffline(t *testing.T) {
	v := New(t.Context(), true, nil, func() {})
	defer v.Close()
	v.open = func(string) error { t.Fatal("browser opened in demo"); return nil }
	v.transport = transportFunc(func(*http.Request) (*http.Response, error) {
		t.Error("network request in demo")
		return nil, errors.New("unexpected")
	})
	v.visit()
	v.check()
	screen := newScreen(t, v, 320, 640)
	if v.checking || !slices.Contains(screen.Texts(), "Connect to check for updates") || slices.Contains(screen.Texts(), "Check for updates") {
		t.Fatal(screen.Texts())
	}
}

func TestCloseStopsInFlightCheck(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	v := New(t.Context(), false, func(func()) { t.Error("late result") }, func() {})
	v.transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		close(started)
		<-r.Context().Done()
		close(stopped)
		return nil, context.Canceled
	})
	v.check()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("request not started")
	}
	v.Close()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("request still running")
	}
}

func TestDistributionEligibility(t *testing.T) {
	android := installed{os: "android", arch: "arm64", version: "0.5.0", build: 61}
	ios := android
	ios.os = "ios"
	preview := android
	preview.preview = true
	emulator := android
	emulator.arch = "amd64"
	apk := asset{Name: "Sailry-android-arm64.apk", Label: "Android build 62", Size: 1000, State: "uploaded"}
	ipa := asset{Name: "Sailry-ios.ipa", Label: "iOS build 62", Size: 1000, State: "uploaded"}
	for _, tc := range []struct {
		name  string
		app   installed
		tag   string
		asset asset
		label string
		want  status
	}{
		{"android", android, "v0.6.0", apk, "", available},
		{"ios", ios, "v0.6.0", ipa, "", available},
		{"legacy APK", android, "v0.5.0", apk, "Android build 60", unavailable},
		{"legacy IPA", ios, "v0.5.0", ipa, " ", unavailable},
		{"preview", preview, "v0.6.0", apk, "", unavailable},
		{"wrong ABI", emulator, "v0.6.0", apk, "", unavailable},
		{"wrong platform", ios, "v0.6.0", apk, "", unavailable},
		{"wrong label", android, "v0.6.0", apk, "iOS build 62", unavailable},
		{"trailing bytes", android, "v0.6.0", apk, "Android build 62 ", unavailable},
		{"extra digits", android, "v0.6.0", apk, "Android build 062", unavailable},
		{"same build", android, "v0.6.0", apk, "Android build 61", current},
		{"repackaged", android, "v0.5.0", apk, "", available},
		{"version rollback", android, "v0.4.99", apk, "", current},
		{"numeric precedence", android, "v0.10.0", apk, "", available},
		{"unstable", android, "v0.5.1-rc.1", apk, "", unavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := tc.asset
			if tc.label != "" {
				a.Label = tc.label
			}
			a.URL = releaseList + "/download/" + tc.tag + "/" + a.Name
			r := release{Tag: tc.tag, Assets: []asset{a}}
			build, state := r.match(tc.app)
			if state != tc.want || state == available && build <= tc.app.build {
				t.Fatalf("build %d, state %d, want %d", build, state, tc.want)
			}
		})
	}
}

func TestRejectUntrustedAssets(t *testing.T) {
	a := asset{Name: "Sailry-android-arm64.apk", Label: "Android build 62", Size: 1000, State: "uploaded", URL: releaseList + "/download/v0.6.0/Sailry-android-arm64.apk"}
	for _, mutate := range []func(*asset){
		func(a *asset) { a.Size = 0 },
		func(a *asset) { a.URL += "?redirect=1" },
		func(a *asset) { a.URL = strings.Replace(a.URL, "github.com", "github.com.example", 1) },
		func(a *asset) { a.State = "new" },
		func(a *asset) { a.Name = "Sailry-ios.ipa" },
	} {
		x := a
		mutate(&x)
		for _, assets := range [][]asset{{x}, {a, x, a}} {
			build, state := (release{Tag: "v0.6.0", Assets: assets}).match(installed{os: "android", arch: "arm64", version: "0.5.0", build: 61})
			if state != unavailable || build != 0 {
				t.Fatalf("accepted %v", assets)
			}
		}
	}
}

func TestCurrentVersionDoesNotRepeatReleaseCard(t *testing.T) {
	v := New(t.Context(), false, nil, func() {})
	defer v.Close()
	v.app = installed{os: "ios", arch: "arm64", version: "0.6.1", build: 66}
	ipa := asset{Name: "Sailry-ios.ipa", Label: "iOS build 66", State: "uploaded", Size: 1000, URL: releaseList + "/download/v0.6.1/Sailry-ios.ipa"}
	r := release{Tag: "v0.6.1", Assets: []asset{ipa}}
	v.checked(r, nil)
	s := newScreen(t, v, 390, 844)
	if !slices.Contains(s.Texts(), "Up to date") || slices.Contains(s.Texts(), "Latest stable release") {
		t.Fatal(s.Texts())
	}
	r.Assets[0].Label = "iOS build 67"
	v.checked(r, nil)
	s.Frame()
	if !slices.Contains(s.Texts(), "View releases on GitHub") || !s.HasText("Update available") || !s.HasText("v0.6.1 (67)") {
		t.Fatal(s.Texts())
	}
}
