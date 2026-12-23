package document

import (
	"context"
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
	// ImageMenu is available only for an authenticated chat image reference.
	ImageMenu func(string) func(*ui.Menu)
}

// Markdown scopes MyGo's URL-keyed image cache to the mounted file or
// message. Sharing options across chats could resolve the same relative
// URL to the previous computer's image.
func (l Links) Markdown(c *ui.Context) *markdown.Options {
	return l.markdown(c, nil)
}

func (l Links) markdown(c *ui.Context, adjust func(*markdown.Theme)) *markdown.Options {
	var o *markdown.Options
	watchTheme(c, func(theme *ui.Theme) {
		fresh := viewport.Markdown(theme)
		if adjust != nil {
			adjust(fresh.Theme)
		}
		if o == nil {
			o = fresh
		} else {
			// Code fences and image rows share the mounted theme pointer.
			*o.Theme = *fresh.Theme
		}
	})
	if l.Context != nil && l.Client != nil && l.Origin.Worktree != "" {
		ctx, cancel := context.WithCancel(l.Context)
		ui.OnCleanup(cancel)
		o.LoadImage = l.loader(ctx)
	}
	// Do not recurse into Block or inherit the parent link handler.
	images := &markdown.Options{Theme: o.Theme, LoadImage: o.LoadImage, ShareSelection: true}
	l.bindImages(c, o, images)
	if l.Open != nil {
		scroll := anchorLink(o)
		o.OnLink = func(dest string) bool {
			if anchor, ok := strings.CutPrefix(dest, "#"); ok {
				scroll(anchor)
				return true
			}
			if l.Context == nil || l.Context.Err() == nil {
				l.Open(c, l.Origin, dest)
			}
			// Never fall through to the system browser after a rejected or stale link.
			return true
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
			if l.ImageMenu != nil {
				if target, ok := l.Resolve(n.Dest); ok && target.Image != "" {
					img.PopoverMenu(l.ImageMenu(target.Image))
				}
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
