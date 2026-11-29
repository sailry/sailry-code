package desktop

import (
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"slices"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

const inspectorMaxTimeline = 100

type inspectorEvent struct {
	Item   service.Item
	Record service.TaskRecord
}

type recipientInfo struct {
	Identity   recipientRow
	Bot        *botInfo
	Timeline   []inspectorEvent
	historyKey string
	taskIDs    []uint64
}

func (p *workbench) buildRecipientInfo(s screen) *recipientInfo {
	v := p.activeView()
	if v != viewRecipient || s.Identity.Key == "" {
		return nil
	}
	return &recipientInfo{Identity: s.Identity, Bot: buildBotInfo(s)}
}

func (p *workbench) refreshInspectorHistory() {
	info := p.projection.ProjectActivity
	if info == nil || info.historyKey == "" || len(info.taskIDs) == 0 {
		p.inspectorHistoryKey, p.inspectorHistory = "", nil
		return
	}
	useNode, services, store := p.useNodeBoard(), p.services, p.store
	if p.inspectorHistoryKey == info.historyKey || (store == nil && !useNode) || services.Post == nil || services.Async == nil {
		return
	}
	key := info.historyKey
	ids := slices.Clone(info.taskIDs)
	p.inspectorHistoryKey, p.inspectorHistory = key, nil
	scope := p.readContext
	if !services.Async(func() {
		var rows []service.TaskRecord
		var err error
		if useNode {
			var res struct {
				Records []service.TaskRecord `json:"records"`
			}
			res, err = callNodeBoard[struct {
				Records []service.TaskRecord `json:"records"`
			}](services, scope, "board_history", protocol.ProjectID{}, map[string]any{
				"items": ids,
				"limit": inspectorMaxTimeline,
			})
			rows = res.Records
		} else {
			rows, err = store.HistoryBatch(ids, inspectorMaxTimeline)
		}
		services.Post(func(*ui.Context) {
			if p.closed || !p.active || p.readContext != scope || p.inspectorHistoryKey != key {
				return
			}
			if err == nil {
				p.inspectorHistory = rows
			}
			p.invalidate()
		})
	}) {
		p.inspectorHistoryKey = ""
	}
}

func renderInspectorHeader(c *ui.Context, info recipientInfo) {
	ui.Text(c, i18n.T(c, assistantBotNameKey)).FontSize(kit.RowFont).TextColor(theme.Of(c).Foreground).SingleLine()
}

func renderChatInspector(c *ui.Context, s screen, a screenActions) {
	if s.Inspector == nil {
		return
	}
	ui.Scroll(c.Key("inspector-scroll")).Fill().MinWidth(0).Children(func() {
		ui.Column(c.Key(sailry)).FillWidth().MinWidth(0).Padding(0, 0, 8, 0).Children(func() {
			renderBotInspector(c, s, *s.Inspector, a)
		})
	})
}
