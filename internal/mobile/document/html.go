package document

import (
	_ "embed"
	"fmt"
	"html"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

// Local previews have no app API, host origin, form submission or network.
// The opaque frame runs inline and in-memory JavaScript. Both layers restrict
// navigation, including on engines that only report main-frame navigation.
const restrictions = "default-src 'none'; script-src 'unsafe-inline' 'unsafe-eval' data: blob:; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; media-src data: blob:; connect-src 'none'; worker-src blob:; form-action 'none'; object-src 'none'; base-uri 'none'; webrtc 'block'; "

// Low-specificity defaults keep unstyled reports legible. A standalone
// page can override every rule without changing its original source.
const readerStyle = `
:where(body){line-height:1.5;margin:16px}
:where(h1,h2,h3,h4,h5,h6){line-height:1.25}
:where(img,video,svg,canvas){max-width:100%}
:where(a){color:var(--sailry-primary)}
:where(blockquote){margin-inline:0;padding-inline-start:12px;border-inline-start:3px solid var(--sailry-border)}
:where(pre){overflow:auto;padding:12px;border:1px solid var(--sailry-border);border-radius:10px}
:where(table){display:block;max-width:100%;overflow:auto;border-collapse:collapse}
:where(th,td){padding:8px;border:1px solid var(--sailry-border);vertical-align:top}
`

func validHTML(source string) bool {
	return len(source) <= MaxHTML && strings.TrimSpace(source) != "" && strings.IndexByte(source, 0) < 0 && utf8.ValidString(source)
}

//go:embed media_overlay.js
var mediaOverlay string

func htmlPage(body string, t *ui.Theme) string {
	color := func(c ui.Color) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }
	scheme := "light"
	if t.Dark {
		scheme = "dark"
	}
	theme := "<style>:where(:root){color-scheme:" + scheme + ";--sailry-background:" + color(t.Surface) + ";--sailry-foreground:" + color(t.Text) + ";--sailry-primary:" + color(t.Accent) + ";--sailry-border:" + color(t.Border) + ";--sailry-muted-foreground:" + color(t.TextMuted) + "}:where(body){font-family:system-ui,sans-serif;color:var(--sailry-foreground);background:var(--sailry-background);overflow-wrap:anywhere}" + readerStyle + "</style>"
	const head = "<!doctype html><meta charset=utf-8><meta name=viewport content=\"width=device-width,initial-scale=1\"><meta name=referrer content=no-referrer><meta http-equiv=\"Content-Security-Policy\" content=\"" + restrictions
	// Keep the controls inside the same sandbox as the original report.
	if strings.Contains(strings.ToLower(body), "<img") || strings.Contains(strings.ToLower(body), "<video") {
		controls := fmt.Sprintf(`<script data-less="%s" data-more="%s" data-rotate="%s" data-reset="%s" data-close="%s">%s</script>`,
			html.EscapeString(i18n.T("viewer_less")), html.EscapeString(i18n.T("viewer_more")), html.EscapeString(i18n.T("viewer_rotate")),
			html.EscapeString(i18n.T("viewer_reset")), html.EscapeString(i18n.T("common_close")), mediaOverlay)
		body += controls
	}
	frame := head + "frame-src 'none'\">" + theme + body
	return head + "frame-src about:\">" + theme + "<style>html,body,iframe{margin:0;height:100%;width:100%;border:0;overflow:hidden}</style><iframe sandbox=\"allow-scripts\" allow=\"camera 'none'; microphone 'none'; geolocation 'none'; clipboard-read 'none'; clipboard-write 'none'\" referrerpolicy=\"no-referrer\" srcdoc=\"" + html.EscapeString(frame) + "\"></iframe>"
}

type browser struct {
	web    *mygo.WebView
	source string
	theme  *ui.Theme
}

func (b *browser) close() {
	if b.web != nil {
		b.web.Destroy()
		b.web = nil
	}
	b.source = ""
}

// HTMLView owns the native web view for exactly the lifetime of its mount.
// Callers keep the source available for export even on unsupported platforms.
func HTMLView(c *ui.Context, window *mygo.Window, source string) {
	slot := ui.Box(c).Fill().Clip()
	state := ui.Local(slot, "html", func() browser { return browser{} })
	slot.OnUnmount(state.close).Children(func() {
		if state.source != source || state.theme != c.Theme() {
			state.source, state.theme = source, c.Theme()
			if !validHTML(source) {
				state.close()
			} else if state.web == nil && window != nil {
				view, err := window.NewWebView(mygo.WebViewOptions{Page: mygo.PageOptions{Untrusted: true, DevTools: mygo.DevToolsDisabled, PinchZoom: true}})
				if err == nil {
					state.web = view
					page := view.Page()
					page.SetWindowOpenHandler(func(mygo.WindowOpenRequest) *mygo.WindowOptions { return nil })
					page.OnWillNavigate(func(e *mygo.NavigateEvent) {
						if e.URL != "about:blank" && e.URL != "about:srcdoc" {
							e.PreventDefault()
						}
					})
				}
			}
			if state.web != nil {
				state.web.Page().LoadHTML(htmlPage(source, c.Theme()), "about:blank")
			}
		}
		if state.web != nil {
			ui.WebView(c, state.web).Fill()
			return
		}
		ui.Column(c).Fill().Center().Padding(16).Children(func() { ui.Text(c, i18n.T("attachment_preview_failed")).TextColor(c.Theme().TextMuted).FontSize(15) })
	})
}
