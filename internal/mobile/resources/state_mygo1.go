//go:build mygo1

package resources

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type viewColor = s.Color

const centerLine = s.Center

var centered = s.Of(s.Align(s.Center), s.Justify(s.Center))

func colorSpan(text string, color s.Color) ui.Span {
	return ui.Span{Text: text, Style: s.TextColor(color)}
}
func highlightSpan(text string, color s.Color) ui.Span {
	return ui.Span{Text: text, Style: s.Of(s.Background(color), s.Radius(3))}
}

// Scroll offsets outlive the list. A search can request a source line before
// the source pane is mounted; consume that request only on the first mount.
type listState struct {
	position *ui.ScrollState
	list     *ui.ListElement[int, int]
	target   int
	align    s.Alignment
}

func (l *listState) scroll() *ui.ScrollState {
	if l.position == nil {
		l.position = ui.NewScrollState()
	}
	return l.position
}
func (l *listState) ScrollTo(index int, align s.Alignment) {
	if l.list != nil {
		l.list.ScrollTo(index, align)
		return
	}
	l.target, l.align = index+1, align
}
func (l *listState) mount(c *ui.Context, count int, row func(int)) ui.Element {
	items := make([]int, count)
	for i := range items {
		items[i] = i
	}
	list := ui.List(items, func(i int) int { return i }, func(i int, _ ui.ListRow) { row(i) })
	l.list = list
	ui.OnCleanup(func() {
		if l.list == list {
			l.list = nil
		}
	})
	el := viewport.Surface(c, list.Element, l.scroll(), 0)
	if l.target > 0 {
		list.ScrollTo(l.target-1, l.align)
		l.target = 0
	}
	return el
}

// A document's mode and the secondary overlays are deliberately not part of
// the drawer identity. Opening the menu or cancelling a discard must preserve
// the live editor, including its IME, undo history and selection.
type drawerKey struct {
	path, menu, diff, title string
	pending                 *lookup
	remote, commit          bool
}

func (v *View) drawerKey() drawerKey {
	if !v.detailOpen() || (v.ask != nil && (v.pending != nil || v.file == nil && v.diff == nil)) {
		return drawerKey{}
	}
	key := drawerKey{title: v.detailTitle(), pending: v.pending}
	switch {
	case v.pending != nil:
	case v.file != nil:
		key.path = v.path
	default:
		key.menu, key.diff, key.commit = v.menu, wire.String(v.diff, "path"), v.commit != nil
		key.remote = v.menu == "gitRemote" && v.branches["sync"] != nil
	}
	return key
}

type documentKey struct {
	revision uint64
	editing  bool
}
type headingKey struct {
	title, tree string
	root        bool
}
type viewSignals struct {
	busy, writing, locked, frozen              *ui.Signal[bool]
	unavailable, matches, detail, menu         *ui.Signal[bool]
	issue, query, draft, message, branch, port *ui.Signal[string]
	tab, mappings                              *ui.Signal[int]
	rows                                       *ui.Signal[uint64]
	heading                                    *ui.Signal[headingKey]
	drawer                                     *ui.Signal[drawerKey]
	document                                   *ui.Signal[documentKey]
	ask                                        *ui.Signal[*confirmation]
	context                                    *ui.Context
}

func (v *View) mount(c *ui.Context) *viewSignals {
	b := &viewSignals{
		context:     c,
		busy:        ui.NewSignal(v.busy),
		writing:     ui.NewSignal(v.writing),
		locked:      ui.NewSignal(!v.writable()),
		frozen:      ui.NewSignal(v.writing || v.pending != nil),
		unavailable: ui.NewSignal(v.unavailable()),
		matches:     ui.NewSignal(v.matches != nil),
		detail:      ui.NewSignal(v.detailOpen()),
		menu:        ui.NewSignal(v.fileMenu()),
		issue:       ui.NewSignal(v.issue),
		query:       ui.NewSignal(v.query),
		draft:       ui.NewSignal(v.draft),
		message:     ui.NewSignal(v.message),
		branch:      ui.NewSignal(v.newBranch),
		port:        ui.NewSignal(v.port),
		tab:         ui.NewSignal(v.tab),
		mappings:    ui.NewSignal(len(v.mappings)),
		rows:        ui.NewSignal(v.rowsRevision),
		heading:     ui.NewSignal(headingKey{v.title(), v.tree, v.rootView()}),
		drawer:      ui.NewSignal(v.drawerKey()),
		document:    ui.NewSignal(documentKey{v.documentRevision, v.editing}),
		ask:         ui.NewSignal(v.ask),
	}
	v.signals = b
	ui.OnCleanup(func() {
		if v.signals == b {
			v.signals = nil
		}
	})
	v.showToast(c)
	return b
}
func (v *View) unavailable() bool {
	return v.section == "files" && v.listing == nil && v.matches == nil && v.issue != "" && !v.detailOpen()
}
func (v *View) fileMenu() bool {
	return v.menu == "file" && v.ask == nil && v.pending == nil && v.file != nil
}
func (v *View) showToast(c *ui.Context) {
	if v.toast != "" {
		c.Toast(v.toast)
		v.toast = ""
	}
}

// Commands, platform Back and posted host replies share one publication
// boundary. Text fields update just their own signal on each keystroke.
func (v *View) publish() {
	b := v.signals
	if b == nil || v.ctx.Err() != nil {
		return
	}
	b.busy.Set(v.busy)
	b.writing.Set(v.writing)
	b.locked.Set(!v.writable())
	b.frozen.Set(v.writing || v.pending != nil)
	b.unavailable.Set(v.unavailable())
	b.matches.Set(v.matches != nil)
	b.detail.Set(v.detailOpen())
	b.menu.Set(v.fileMenu())
	b.issue.Set(v.issue)
	b.query.Set(v.query)
	b.draft.Set(v.draft)
	b.message.Set(v.message)
	b.branch.Set(v.newBranch)
	b.port.Set(v.port)
	b.tab.Set(v.tab)
	b.mappings.Set(len(v.mappings))
	b.rows.Set(v.rowsRevision)
	b.heading.Set(headingKey{v.title(), v.tree, v.rootView()})
	b.drawer.Set(v.drawerKey())
	b.document.Set(documentKey{v.documentRevision, v.editing})
	b.ask.Set(v.ask)
	v.showToast(b.context)
}
func (v *View) event(fn func()) func() {
	owner := v.signals
	return func() {
		if owner == nil || v.signals != owner || v.ctx.Err() != nil {
			return
		}
		fn()
		v.publish()
	}
}
