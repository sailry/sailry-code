package document

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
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
	state := ui.Local(container, "markdown", func() markupState { return markupState{} })
	container.OnUnmount(state.close)
	if state.options == nil || state.theme != c.Theme() || state.origin != l.Origin || state.ctx != l.Context || !slices.Equal(state.published, l.Published) {
		state.close()
		state.published = l.Published
		state.ctx, state.origin, state.theme = l.Context, l.Origin, c.Theme()
		state.options = viewport.Markdown(state.theme)
		if l.Context != nil && l.Client != nil && l.Origin.Worktree != "" {
			ctx, cancel := context.WithCancel(l.Context)
			state.cancel = cancel
			state.options.LoadImage = l.loader(ctx)
		}
	}
	o := state.options
	if l.Open != nil {
		o.OnLink = func(dest string) {
			if anchor, ok := strings.CutPrefix(dest, "#"); ok {
				o.Anchor = anchor
				o.AnchorVersion++
				return
			}
			if l.Context == nil || l.Context.Err() == nil {
				l.Open(c, l.Origin, dest)
			}
		}
	}
	return o
}

func (l Links) loader(ctx context.Context) func(string) (ui.ImageSource, error) {
	var total atomic.Int32
	slots := make(chan struct{}, 2)
	return func(raw string) (ui.ImageSource, error) {
		target, ok := l.Resolve(raw)
		file := target.File
		// Never fetch web URLs, unrelated files or other sessions on render.
		format := Type(file.Path, file.MediaType)
		if !ok || file.Path == "" || format != Image && format != Vector || total.Add(1) > 6 {
			return nil, ErrUnavailable
		}
		child, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-child.Done():
			return nil, child.Err()
		}
		body, err := readFile(child, l.Client, file, format, 720, min(4<<20, format.Limit()))
		if err != nil {
			return nil, err
		}
		if body.Vector != nil {
			return body.Vector, nil
		}
		return body.Bitmap, nil
	}
}
