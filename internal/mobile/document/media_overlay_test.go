package document

import (
	"html"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestHTMLMediaControlsStayInDocumentSandbox(t *testing.T) {
	for _, source := range []string{`<IMG src="data:image/png;base64,AA==">`, `<video controls src="blob:null/sample"></video>`} {
		page := htmlPage(source, htmlStyle(ui.LightTheme()))
		if !strings.Contains(page, html.EscapeString(mediaOverlay)) || strings.Contains(page, mediaOverlay) || strings.Contains(page, "allow-same-origin") || strings.Count(html.UnescapeString(page), "connect-src 'none'") != 2 {
			t.Fatal("media controls must remain in the existing opaque frame")
		}
	}
	if strings.Contains(htmlPage("<p>notes</p>", htmlStyle(ui.LightTheme())), "data-rotate=") {
		t.Fatal("text-only report mounted a media viewer")
	}
}
