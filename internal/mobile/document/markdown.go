package document

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

// Links supplies capabilities captured from the page's authenticated host.
// A document cannot change its own session, host or working directory.
type Links struct {
	Context   context.Context
	Client    wire.Client
	Origin    Origin
	Published []Source
	Open      func(*ui.Context, Origin, string)
}

type markupState struct {
	origin    Origin
	published []Source
	ctx       context.Context
	cancel    context.CancelFunc
	theme     *ui.Theme
	options   *markdown.Options
	images    *markdown.Options
}

func (s *markupState) close() {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
}

// Markdown scopes MyGo's URL-keyed image cache to the mounted file or
// message. Sharing options across chats could resolve the same relative
// URL to the previous computer's image.
func (l Links) Markdown(c *ui.Context, container ui.Element) *markdown.Options {
	state := mountState[markupState](container, "markdown")
	onUnmount(container, state.close)
	watchTheme(c, func(theme *ui.Theme) {
		if state.options != nil && state.origin == l.Origin && state.ctx == l.Context && slices.Equal(state.published, l.Published) {
			if state.theme != theme {
				// Standalone views keep the same options and image cache. Both
				// image blocks and code fences share this theme pointer.
				state.theme = theme
				*state.options.Theme = *viewport.Markdown(theme).Theme
			}
			return
		}
		state.close()
		state.published = l.Published
		state.ctx, state.origin, state.theme = l.Context, l.Origin, theme
		state.options = viewport.Markdown(state.theme)
		if l.Context != nil && l.Client != nil && l.Origin.Worktree != "" {
			ctx, cancel := context.WithCancel(l.Context)
			state.cancel = cancel
			state.options.LoadImage = l.loader(ctx)
		}
		// One MyGo cache for every image in this document. No Block recursion,
		// selection owner or mobile OnLink handler inside an image view.
		state.images = &markdown.Options{Theme: state.options.Theme, LoadImage: state.options.LoadImage, ShareSelection: true}
	})
	o := state.options
	l.bindImages(c, o, state.images)
	o.OnLink = nil
	if l.Open != nil {
		scroll := anchorLink(o)
		o.OnLink = func(dest string) {
			if anchor, ok := strings.CutPrefix(dest, "#"); ok {
				scroll(anchor)
				return
			}
			if l.Context == nil || l.Context.Err() == nil {
				l.Open(c, l.Origin, dest)
			}
		}
	}
	return o
}

func (l Links) localImage(raw string) bool {
	target, ok := l.Resolve(raw)
	return ok && (target.Image != "" || imageFile(target.File))
}

func imageFile(file Source) bool {
	format := Type(file.Path, file.MediaType)
	return file.Path != "" && (format == Image || format == Vector)
}

// Only replace paragraphs MyGo would render as images. In particular a link
// containing an image belongs to OnLink, not to the image destination.
func (l Links) imageBlock(c *ui.Context, o *markdown.Options, d *parser.Document, i int) bool {
	if d.Block(i).Kind != parser.Paragraph {
		return false
	}
	in := d.Inlines(i)
	hasImage, clickable := false, l.Open != nil
	for k := 0; k < len(in); k = in[k].Next {
		n := in[k]
		switch n.Kind {
		case parser.Image:
			hasImage = true
			clickable = clickable && !n.Pending && l.localImage(n.Dest)
		case parser.SoftBreak, parser.LineBreak:
		case parser.Text:
			if strings.TrimSpace(n.Text) != "" {
				return false
			}
		default:
			return false
		}
	}
	if !hasImage {
		return false
	}
	// The mobile renderer also routes plain images to OnLink. Keep even
	// non-clickable image rows on the image-only options to prevent that.
	imageRow(c, o.Theme.FontSize/2).Children(func() {
		for k := 0; k < len(in); k = in[k].Next {
			n := in[k]
			if n.Kind != parser.Image {
				continue
			}
			alt := parser.PlainText(in[k+1 : n.Next])
			img := imageView(c, imageSource(d, n, alt), o)
			if !clickable {
				continue
			}
			img.Role(ui.RoleButton).Label(alt).Focusable().OnClick(func() {
				if (l.Context == nil || l.Context.Err() == nil) && l.localImage(n.Dest) {
					l.Open(c, l.Origin, n.Dest)
				}
			})
		}
	})
	return true
}

// A reference definition or a multiline container prefix is not available
// in a standalone view. Quote the parsed fields as data in those cases.
func imageSource(d *parser.Document, n parser.Inline, alt string) string {
	raw := d.Source()[n.Start:n.End]
	if n.Pending {
		n.Dest = ""
	} else if strings.HasSuffix(raw, ")") && !strings.ContainsAny(raw, "\r\n") {
		return raw
	}
	quote := imageEscape.Replace
	return "![" + quote(alt) + "](<" + quote(n.Dest) + "> \"" + quote(n.Title) + "\")"
}

var imageEscape = strings.NewReplacer(
	`\`, `\\`, `&`, `\&`, `[`, `\[`, `]`, `\]`, `<`, `\<`, `>`, `\>`, `"`, `\"`,
	"`", "\\`", `*`, `\*`, `_`, `\_`, `~`, `\~`, `$`, `\$`, "\n", "&#10;", "\r", "&#13;",
)

func (l Links) loader(ctx context.Context) func(string) (ui.ImageSource, error) {
	var total atomic.Int32
	slots := make(chan struct{}, 2)
	return func(raw string) (ui.ImageSource, error) {
		target, ok := l.Resolve(raw)
		file := target.File
		// Never fetch web URLs, unrelated files or other sessions on render.
		if !ok || !imageFile(file) || file.Size > wire.AutoMediaBytes || total.Add(1) > 6 {
			return nil, ErrUnavailable
		}
		format := Type(file.Path, file.MediaType)
		child, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-child.Done():
			return nil, child.Err()
		}
		// A plain path can omit size. Enforce the limit again on the host
		// descriptor before opening the body stream.
		body, err := readFile(child, l.Client, file, format, 720, min(wire.AutoMediaBytes, format.Limit()))
		if err != nil {
			return nil, err
		}
		if body.Vector != nil {
			return body.Vector, nil
		}
		return body.Bitmap, nil
	}
}
