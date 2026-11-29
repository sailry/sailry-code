package desktop

import (
	"cmp"
	"slices"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const inspectorMaxTimeline = 100

type inspectorEvent struct {
	Item   service.Item
	Record service.TaskRecord
}

type recipientInfo struct {
	Identity   recipientRow
	Bot        *botInfo
	Contact    *contactInfo
	Timeline   []inspectorEvent
	historyKey string
	taskIDs    []uint64
}

func (p *workbench) buildRecipientInfo(s screen) *recipientInfo {
	v := p.activeView()
	if v != viewRecipient || s.Identity.Key == "" {
		return nil
	}
	if s.Identity.Key == sailry {
		return &recipientInfo{Identity: s.Identity, Bot: buildBotInfo(s)}
	}
	info := contactInfo{Role: p.data.roleDetails[s.Identity.Key], Team: p.data.teamDetails[s.Identity.Key]}
	if s.Identity.Group == "team" {
		for _, id := range info.Team.Members {
			key := "role:" + id.String()
			member, found := p.data.recipient(key)
			if !found {
				continue
			}
			m := contactMember{Row: member.recipientRow, Lead: id == info.Team.Lead}
			if flow := info.Team.Flow; flow != nil {
				for _, step := range flow.Steps {
					if step.Role == id {
						m.Steps = append(m.Steps, string(step.Kind))
					}
				}
			}
			info.Members = append(info.Members, m)
		}
		// Taken once the member list is complete: append may move it.
		for i := range info.Members {
			m := &info.Members[i]
			info.Notebooks = append(info.Notebooks, contactNotebook{ID: m.Row.ID, Member: &m.Row, UpdatedAt: p.data.roleDetails[m.Row.Key].MemoryUpdatedAt})
		}
	} else {
		info.Notebooks = []contactNotebook{{ID: s.Identity.ID, UpdatedAt: info.Role.MemoryUpdatedAt}}
	}
	tasks, projects := map[uint64]bool{}, map[protocol.ProjectID]bool{}
	for _, item := range p.items {
		if item.Node != p.services.Node || item.ContactExecutor() != s.Identity.Key {
			continue
		}
		tasks[item.ID], projects[item.Project] = true, true
		if item.Status == service.Done {
			info.Done = append(info.Done, item)
		} else {
			info.Active = append(info.Active, item)
		}
	}
	// The contact's projects and the owner's open items on its tasks, as
	// Sailry shows them for every project.
	for _, row := range s.CharterProjects {
		if projects[row.ProjectID] {
			info.Work.Projects = append(info.Work.Projects, row)
		}
	}
	for _, row := range s.Inbox {
		if !row.remote() && row.Item != 0 && tasks[row.Item] {
			info.Work.Waiting = append(info.Work.Waiting, row)
			info.Work.Total++
		}
	}
	slices.SortStableFunc(info.Done, func(a, b service.Item) int { return cmp.Compare(b.UpdatedAt, a.UpdatedAt) })
	info.Done = info.Done[:min(5, len(info.Done))]
	return &recipientInfo{Identity: s.Identity, Contact: &info}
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
	ui.Text(c, info.Identity.displayName(c)).FontSize(kit.RowFont).TextColor(theme.Of(c).Foreground).SingleLine()
}

func renderChatInspector(c *ui.Context, s screen, a screenActions) {
	if s.Inspector == nil {
		return
	}
	ui.Scroll(c.Key("inspector-scroll")).Fill().MinWidth(0).Children(func() {
		ui.Column(c.Key(s.Identity.Key)).FillWidth().MinWidth(0).Padding(0, 0, 8, 0).Children(func() {
			if s.Inspector.Contact != nil {
				renderContactInspector(c, s, *s.Inspector, a)
			} else {
				renderBotInspector(c, s, *s.Inspector, a)
			}
		})
	})
}
