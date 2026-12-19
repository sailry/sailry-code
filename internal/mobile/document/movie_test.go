package document

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"html"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func movieBox(kind, data string) string {
	return string(binary.BigEndian.AppendUint32(nil, uint32(8+len(data)))) + kind + data
}

func TestMovieContainers(t *testing.T) {
	atoms := movieBox("moov", movieBox("mvhd", "metadata")) + movieBox("mdat", "content")
	mp4 := movieBox("ftyp", "isom\x00\x00\x00\x00mp42") + atoms
	mov := movieBox("ftyp", "qt  \x00\x00\x00\x00") + atoms
	webm := "\x1a\x45\xdf\xa3\x87\x42\x82\x84webm\x18\x53\x80\x67\xff"
	for _, tc := range []struct {
		mime, data string
		want       bool
	}{
		{"video/mp4", mp4, true},
		{"video/quicktime", mov, true},
		{"video/quicktime", atoms, true},
		{"video/webm", webm, true},
		{"video/webm", strings.Replace(webm, "webm", "junk", 1), false},
		{"video/webm", strings.Replace(webm, "\x87", "\xff", 1), false},
		{"video/mp4", mp4[:len(mp4)-1], false},
		{"video/mp4", mp4 + "\x00\x00\x00\x01mdat\xff\xff\xff\xff\xff\xff\xff\xff", false},
		{"video/quicktime", movieBox("moov", movieBox("rmra", "reference")) + movieBox("mdat", "data"), false},
		{"video/mp4", movieBox("ftyp", "isom1234"), false},
		{"video/mp4", strings.Replace(mp4, "isom", "heic", 1), false},
		{"video/mp4", mov, false},
		{"video/quicktime", mp4, false},
		{"video/webm", mp4, false},
		{"video/mp4", webm, false},
		{"video/mp4", "https://example.org/movie.mp4", false},
		{"video/mp4", "#EXTM3U\nhttps://example.org/1.ts", false},
		{"video/quicktime", "<script>alert(1)</script>", false},
		{"text/html", mp4, false},
		{`video/mp4" onload="alert(1)`, mp4, false},
		{"video/mp4", "", false},
	} {
		if validMovie([]byte(tc.data), tc.mime) != tc.want {
			t.Errorf("%q %q: want accepted=%v", tc.mime, tc.data, tc.want)
		}
	}
	large := make([]byte, Movie.Limit()+1)
	copy(large, webm)
	if validMovie(large, "video/webm") {
		t.Fatal("accepted oversized movie")
	}
}

func TestMovieLocalReferences(t *testing.T) {
	for _, local := range []bool{true, false} {
		entry := "\x00\x00\x00\x00https://example.org/movie.mp4"
		if local {
			entry = "\x00\x00\x00\x01"
		}
		dref := movieBox("dref", "\x00\x00\x00\x00\x00\x00\x00\x01"+movieBox("url ", entry))
		if movieLocalReferences([]byte(dref)) != local {
			t.Errorf("incorrect decision for local=%v", local)
		}
	}
}

func TestMoviePage(t *testing.T) {
	payload := `"></video><script src="https://example.org/"></script>`
	data := []byte(movieBox("ftyp", "mp42abcd") + movieBox("mdat", payload) + movieBox("moov", movieBox("mvhd", "")))
	page := html.UnescapeString(moviePage(data, "video/mp4", movieTransform{zoom: 1}))
	for _, rule := range []string{"default-src 'none'", "script-src 'none'", "media-src data:;", "connect-src 'none'", "base-uri 'none'", "form-action 'none'", "object-src 'none'"} {
		if strings.Count(page, rule) != 2 {
			t.Errorf("missing policy on one or both frames: %s", rule)
		}
	}
	for _, part := range []string{`sandbox=""`, `referrerpolicy="no-referrer"`, `frame-src 'none'`, `<video controls playsinline`, `disableremoteplayback`, `src="data:video/mp4;base64,` + base64.StdEncoding.EncodeToString(data) + `"`} {
		if !strings.Contains(page, part) {
			t.Errorf("missing %q", part)
		}
	}
	for _, part := range []string{"https:", "<script", "allow-same-origin", "allow-scripts", "autoplay", "unsafe-eval"} {
		if strings.Contains(page, part) {
			t.Errorf("unexpected %q", part)
		}
	}
}

func TestMovieNavigation(t *testing.T) {
	for _, url := range []string{"about:blank", "about:srcdoc", "about:blank#x", "https://example.org/", "file:///movie.mp4", "data:video/mp4;base64,AAAA", "blob:null/1", "javascript:alert(1)", "mygo://app/"} {
		e := &mygo.NavigateEvent{URL: url}
		movieNavigation(e)
		if e.DefaultPrevented() == (url == "about:blank" || url == "about:srcdoc") {
			t.Errorf("incorrect navigation decision: %q", url)
		}
	}
}

func TestMovieTransform(t *testing.T) {
	rotated := movieTransform{2, -450, 30.5, -4}.normalized()
	if got := rotated.style(); got != "width:100vh;height:100vw;transform:translate(-50%,-50%) translate(30.5px,-4px) rotate(-90deg) scale(2)" {
		t.Fatalf("rotated and panned: %q", got)
	}
	initial := movieTransform{zoom: 1}
	if got := (movieTransform{float32(math.NaN()), 360, float32(math.Inf(1)), float32(math.NaN())}).normalized().style(); got != initial.style() {
		t.Fatalf("invalid CSS: %q", got)
	}
	ctx, cancel := context.WithCancel(t.Context())
	p := moviePlayer{changes: make(chan movieTransform, 1), cancel: cancel}
	p.update(initial)
	p.update(rotated)
	if len(p.changes) != 1 || <-p.changes != rotated {
		t.Fatal("expected just the most recent transform")
	}
	p.close()
	if ctx.Err() == nil {
		t.Fatal("did not stop updates on unmount")
	}
}

func TestMovieNoWindow(t *testing.T) {
	data := []byte(movieBox("ftyp", "mp42abcd") + movieBox("mdat", "content") + movieBox("moov", movieBox("mvhd", "")))
	if MovieView(nil, nil, data, "video/mp4", 1, 0, 0, 0) || MovieView(&ui.Context{}, nil, data, "video/mp4", 1, 0, 0, 0) {
		t.Fatal("player reported available without a window")
	}
	window := new(mygo.Window)
	player := moviePlayer{window: window, data: data, mime: "video/mp4"}
	if !player.matches(window, data, "video/mp4") || player.matches(window, bytes.Clone(data), "video/mp4") || player.matches(window, data[:5], "video/mp4") || player.matches(window, data, "video/webm") {
		t.Fatal("incorrect source identity")
	}
}
