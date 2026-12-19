package document

import (
	"context"
	"encoding/base64"
	"fmt"
	"html"
	"math"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// MovieView fills its parent with a local, user-controlled video. Keep data
// immutable and reuse the slice while playing. Zoom 1 fits; degrees turn
// clockwise and x/y are viewport DIPs. False means no player is available;
// actual codec support depends on the system web view.
func MovieView(c *ui.Context, window *mygo.Window, data []byte, mime string, zoom float32, degrees int, x, y float32) bool {
	if c == nil || window == nil || len(data) == 0 {
		return false
	}
	slot := ui.Box(c)
	state := ui.Local(slot, "movie", func() moviePlayer { return moviePlayer{} })
	slot.OnUnmount(state.close)
	transform := movieTransform{zoom, degrees, x, y}.normalized()
	if !state.matches(window, data, mime) {
		state.close()
		state.open(window, data, mime, transform)
	}
	if state.web == nil || state.web.IsDestroyed() || state.failed.Load() {
		state.close()
		slot.Hidden(true)
		return false
	}
	if state.transform != transform {
		state.transform = transform
		state.update(transform)
	}
	slot.Fill().Clip().Children(func() { ui.WebView(c, state.web).Fill() })
	return true
}

type moviePlayer struct {
	browser
	window    *mygo.Window
	data      []byte
	mime      string
	transform movieTransform
	changes   chan movieTransform
	cancel    context.CancelFunc
	failed    *atomic.Bool
}

func (p *moviePlayer) matches(window *mygo.Window, data []byte, mime string) bool {
	return p.window == window && p.mime == mime && len(data) > 0 && len(data) == len(p.data) && &data[0] == &p.data[0]
}

func (p *moviePlayer) close() {
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	p.browser.close()
}

func (p *moviePlayer) open(window *mygo.Window, data []byte, mime string, transform movieTransform) {
	// Remember failures too: do not retry validation or native view creation
	// on every frame while the parent shows its fallback.
	*p = moviePlayer{window: window, data: data, mime: mime, transform: transform}
	if !validMovie(data, mime) {
		return
	}
	view, err := window.NewWebView(mygo.WebViewOptions{
		Page:            mygo.PageOptions{Untrusted: true, DevTools: mygo.DevToolsDisabled},
		BackgroundColor: "#000000",
	})
	if err != nil {
		return
	}
	p.web = view
	page := view.Page()
	page.SetWindowOpenHandler(func(mygo.WindowOpenRequest) *mygo.WindowOptions { return nil })
	page.OnWillNavigate(movieNavigation)
	failed := new(atomic.Bool)
	p.failed = failed
	fail := func() {
		if !failed.Swap(true) {
			window.Invalidate()
		}
	}
	page.OnDidFailLoad(func(*mygo.LoadError) { fail() })
	page.OnRenderProcessGone(func(string) { fail() })
	ctx, cancel := context.WithCancel(context.Background())
	changes := make(chan movieTransform, 1)
	p.cancel, p.changes = cancel, changes
	page.OnDidFinishLoad(sync.OnceFunc(func() { go movieUpdates(ctx, page, changes, fail) }))
	page.LoadHTML(moviePage(data, mime, transform), "about:blank")
}

func movieNavigation(e *mygo.NavigateEvent) {
	if e.URL != "about:blank" && e.URL != "about:srcdoc" {
		e.PreventDefault()
	}
}

// Keep only the latest drag position while the web process is busy. The UI
// is the sole sender. Never reload the media or wait for Eval on a UI frame.
func (p *moviePlayer) update(t movieTransform) {
	select {
	case <-p.changes:
	default:
	}
	p.changes <- t
}

func movieUpdates(ctx context.Context, page *mygo.Page, changes <-chan movieTransform, fail func()) {
	for {
		select {
		case <-ctx.Done():
			return
		case t := <-changes:
			// Only fixed CSS and numeric values reach the outer frame. No
			// script runs in the opaque media document.
			code := fmt.Sprintf(`document.querySelector('iframe').style.cssText=%q`, t.style())
			if _, err := page.EvalContext(ctx, code); err != nil {
				if ctx.Err() == nil {
					fail()
				}
				return
			}
		}
	}
}

// Unlike HTMLView the media frame needs no scripting at all. Build directly
// into one string: escaping a 12 MiB video as HTML would copy it repeatedly.
func moviePage(data []byte, mime string, transform movieTransform) string {
	const head = `<!doctype html><meta charset=utf-8><meta name=viewport content="width=device-width,initial-scale=1"><meta name=referrer content=no-referrer><meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'none'; style-src 'unsafe-inline'; media-src data:; connect-src 'none'; form-action 'none'; object-src 'none'; base-uri 'none'; webrtc 'block'; frame-src `
	const style = `<style>html,body,video{margin:0;width:100%;height:100%;overflow:hidden;background:black}video{object-fit:contain}iframe{position:absolute;left:50%;top:50%;border:0}</style>`
	const frame = head + `'none'">` + style + `<video controls playsinline preload="metadata" controlslist="nodownload noremoteplayback" disableremoteplayback disablepictureinpicture webkit-playsinline x-webkit-airplay="deny" src="data:`
	var b strings.Builder
	b.Grow(base64.StdEncoding.EncodedLen(len(data)) + 4096)
	b.WriteString(head + `about:">` + style + `<iframe sandbox="" allow="camera 'none'; microphone 'none'; geolocation 'none'; clipboard-read 'none'; clipboard-write 'none'" referrerpolicy="no-referrer" style="`)
	b.WriteString(transform.style())
	b.WriteString(`" srcdoc="`)
	b.WriteString(html.EscapeString(frame + mime + ";base64,"))
	enc := base64.NewEncoder(base64.StdEncoding, &b)
	_, _ = enc.Write(data)
	_ = enc.Close()
	b.WriteString(html.EscapeString(`"></video>`) + `"></iframe>`)
	return b.String()
}

// Apply pan last, in viewport DIPs, independently of zoom and rotation. Swap
// the unrotated box on quarter turns so object-fit still uses the full view.
type movieTransform struct {
	zoom    float32
	degrees int
	x, y    float32
}

func (t movieTransform) normalized() movieTransform {
	if !(t.zoom > 0) || math.IsInf(float64(t.zoom), 0) {
		t.zoom = 1
	}
	if math.IsNaN(float64(t.x)) || math.IsInf(float64(t.x), 0) {
		t.x = 0
	}
	if math.IsNaN(float64(t.y)) || math.IsInf(float64(t.y), 0) {
		t.y = 0
	}
	t.degrees %= 360
	return t
}

func (t movieTransform) style() string {
	size := "width:100vw;height:100vh"
	if t.degrees%180 == 90 || t.degrees%180 == -90 {
		size = "width:100vh;height:100vw"
	}
	return fmt.Sprintf("%s;transform:translate(-50%%,-50%%) translate(%gpx,%gpx) rotate(%ddeg) scale(%g)", size, t.x, t.y, t.degrees, t.zoom)
}
