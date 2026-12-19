package viewport

import (
	"context"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

var CopyIcon = ui.MustParseSVG([]byte("<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='currentColor' stroke-width='1.8' stroke-linecap='round' stroke-linejoin='round'><path d='M7 8V5a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2h-3M6 8h7a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2v-9a2 2 0 0 1 2-2Z'/></svg>"))

// CopyText reports the platform's result only while the originating view exists.
func CopyText(c *ui.Context, ctx context.Context, value string, notify func(string)) {
	CopyTextThen(c, ctx, value, func(notice string, _ bool) { notify(notice) })
}

// CopyTextThen lets a selection stay open for retry if the platform refuses the write.
func CopyTextThen(c *ui.Context, ctx context.Context, value string, notify func(string, bool)) {
	c.WriteClipboardThen(value, func(err error) {
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			notify(i18n.T("common_copy_failed"), false)
			return
		}
		notify(i18n.T("common_copied"), true)
	})
}
