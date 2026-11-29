package desktop

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

var boardStages = [...]service.Status{service.Todo, service.InProgress, service.InReview, service.Done}

// boardLaneWidth shares the board's inner width between the lanes, within
// a readable range: a wide board centers the lanes rather than stretching
// the cards, and a narrow one scrolls them sideways from the start.
func boardLaneWidth(c *ui.Context, m metrics, width float32) float32 {
	n := float32(len(boardStages))
	w := (width - 2*m.inset - (n-1)*m.laneGap) / n
	return min(max(w, m.laneMinWidth), c.Theme().Space(90))
}

// boardEdgeScroll scrolls the lanes sideways while a card is dragged near
// the left or right edge of the board. MyGo's drag scrolling only follows
// vertical containers, which still covers each lane's card list.
func boardEdgeScroll(c *ui.Context, lanes ui.Element, st *ui.ScrollState) {
	x, _, over := lanes.PointerPosition()
	w := lanes.Bounds().W
	if !over || w == 0 {
		return
	}
	edge := min(c.Theme().Space(8), w/4)
	var dx float32
	switch {
	case x < edge:
		dx = -(edge - x) / 2
	case w-x < edge:
		dx = (edge - (w - x)) / 2
	}
	if next := min(max(st.X+dx, 0), st.MaxX); next != st.X {
		st.X = next
		c.AnimationFrame()
	}
}

func renderBoard(c *ui.Context, s screen, a screenActions) {
	m := metricsOf(c)
	// The board pads only its top and bottom: the lanes' row scrolls to the
	// pane's edges and keeps its own inset inside, so a lane passes under
	// no margin as it scrolls, and nothing fades at the ends.
	board := ui.Column(c.Key("board")).FillWidth().Grow(1).Basis(0).MinHeight(0).MinWidth(0).Padding(m.inset, 0).Gap(m.laneGap)
	width := board.Bounds().W
	if width == 0 {
		c.AnimationFrame()
	}
	laneWidth := boardLaneWidth(c, m, width)
	scroll := ui.Local(board, "assistant-board-scroll", func() ui.ScrollState { return ui.ScrollState{} })
	var dragging bool
	tasks := taskUIOf(c)
	mover := boardMover{s: s, move: a.Move, pick: tasks.pick.open, dragging: &dragging,
		refocus: ui.Local(board, "assistant-board-refocus", func() boardRefocus { return boardRefocus{} })}
	board.Children(func() {
		renderTaskPanels(c, s, a)
		if !s.LockedProject && s.Project != boardAllProjects && len(s.Items) == 0 && s.CanWrite {
			filterEmpty(c, a)
		}
		// The lanes stay in one row at the board's height. Only the row scrolls
		// sideways and only each card list scrolls down, so headers stay
		// visible and an empty lane fills its track, which keeps the whole
		// column a drop target.
		//
		// A scroll row lays its children out at unbounded width, so it cannot
		// center them itself. The frame centers the scroll viewport instead:
		// the viewport takes the lanes' width while they fit and shrinks to
		// the board when they do not, where the lanes start at its edge and
		// scroll to either end. Centering never shifts the offset the user
		// scrolled to; MyGo only clamps it to the new extent.
		var lanes ui.Element
		ui.Row(c.Key("lanes-frame")).FillWidth().Grow(1).Basis(0).MinHeight(0).Justify(ui.Center).AlignItems(ui.Stretch).Children(func() {
			lanes = ui.ScrollHorizontal(c.Key("lanes")).Focusable().Label(i18n.T(c, "assistant_board")).TrackScroll(scroll).
				MinWidth(0).MinHeight(0).Padding(0, m.inset).Gap(m.laneGap).AlignItems(ui.Stretch)
			lanes.Children(func() {
				for _, status := range boardStages {
					boardColumn(c.Key(string(status)), s, a, mover, status, laneWidth)
				}
			})
		})
		if dragging {
			boardEdgeScroll(c, lanes, scroll)
		}
	})
}

func filterEmpty(c *ui.Context, a screenActions) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Column(c.Key("filter-empty-wrap")).FillWidth().Shrink(0).Padding(0, m.inset).Children(func() {
		ui.Row(c.Key("filter-empty")).FillWidth().Shrink(0).Wrap().Gap(m.item).Padding(m.cardInset, m.laneGap).Radius(p.Radius).
			Border(1, p.Border).AlignItems(ui.Center).Children(func() {
			ui.Text(c, i18n.T(c, "assistant_filter_empty")).FontSize(m.title).TextColor(p.MutedForeground).Grow(1).Shrink(1).MinWidth(0)
			kit.Secondary(c.Key("all"), i18n.T(c, "assistant_show_all")).OnClick(func() {
				if a.SelectProject != nil {
					a.SelectProject(boardAllProjects)
				}
			})
		})
	})
}

// A lane is a glass track with a faint hairline covering its whole drop
// range, empty space included; cards step above it (see laneFill and
// cardFill). A card dragged from another stage tints the lane it would land
// in over that track. The border stays 1 DIP in both rest and drop states so
// hover never shifts cards.
func boardColumn(c *ui.Context, s screen, a screenActions, mover boardMover, status service.Status, width float32) {
	p, m := theme.Of(c), metricsOf(c)
	var count int
	for _, item := range s.Items {
		if item.Status == status {
			count++
		}
	}
	label := statusLabel(c, status)
	lane := ui.Column(c).Role(ui.RoleGroup).Label(label).Width(width).Shrink(0).MinHeight(0).
		Radius(p.RadiusLg).Padding(m.laneInset).Gap(m.laneInset)
	if mover.dropped(lane, status) {
		lane.Background(p.Hover.Over(laneFill(p))).Border(1, p.Primary)
	} else {
		laneGlass(c, lane).Border(1, laneBorder(p))
	}
	cards := func() {
		ui.Column(c.Key("cards")).FillWidth().Gap(m.item).Children(func() {
			if count == 0 {
				laneEmpty(c, s, status)
				return
			}
			for _, item := range s.Items {
				if item.Status == status {
					boardCard(c, item, s, a, mover)
				}
			}
		})
	}
	lane.Children(func() {
		ui.Row(c.Key("head")).FillWidth().MinHeight(m.control).Shrink(0).Padding(m.hair, m.tight).Gap(m.item).AlignItems(ui.Center).Children(func() {
			statusMark(c, status)
			ui.Text(c, label).FontSize(m.title).TextColor(p.Foreground).SingleLine().Shrink(1).MinWidth(0)
			kit.Badge(c.Key("count"), fmt.Sprint(count), kit.Neutral).Shrink(0)
		})
		ui.Scroll(c.Key("list")).Focusable().Label(label).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(cards)
	})
}
