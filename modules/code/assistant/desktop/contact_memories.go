package desktop

import (
	"context"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const contactMemoryLimit = 5

// Only the open Bot owns a read, which retains the summaries that fit in
// the inspector. A squad has no memory of its own and reads nothing.
type contactMemoryRead struct {
	node     protocol.NodeID
	user     protocol.UserID
	target   string
	revision uint64
	cancel   context.CancelFunc

	done, failed bool
	entries      []view.MemorySummary
}

func (p *workbench) clearContactMemories() {
	if r := p.contactMemories; r != nil {
		r.cancel()
		p.contactMemories = nil
	}
}

func (p *workbench) projectContactMemories(s *screen) {
	info := s.Inspector
	services := p.services
	if info == nil || info.Contact == nil || info.Identity.Group == "team" || !p.active || p.readContext == nil ||
		p.visible != nil && !p.visible() || !p.data.connected || services.ReadMemories == nil || services.Async == nil || services.Post == nil {
		p.clearContactMemories()
		return
	}
	if r := p.contactMemories; r != nil && r.node == services.Node && r.user == p.data.user &&
		r.target == info.Identity.Key && r.revision == p.data.memoryRevision {
		info.Contact.Memory = r
		return
	}

	p.clearContactMemories()
	ctx, cancel := context.WithCancel(p.readContext)
	r := &contactMemoryRead{node: services.Node, user: p.data.user, revision: p.data.memoryRevision, target: info.Identity.Key, cancel: cancel}
	info.Contact.Memory, p.contactMemories = r, r
	bot := info.Identity.ID
	if !services.Async(func() {
		if ctx.Err() != nil {
			return
		}
		rows, err := services.ReadMemories(ctx, r.node, view.MemoryFilter{Bot: &bot, Limit: contactMemoryLimit})
		if ctx.Err() != nil {
			return
		}
		entries := slices.Clone(rows[:min(len(rows), contactMemoryLimit)])
		services.Post(func(*ui.Context) {
			if p.closed || p.contactMemories != r || ctx.Err() != nil {
				return
			}
			r.entries, r.done, r.failed = entries, true, err != nil
			r.cancel()
			p.invalidate()
		})
	}) {
		r.done, r.failed = true, true
		cancel()
	}
}

// renderContactMemory lists a Bot's most recent memories. The section
// shows only once some are read: a Bot writes them itself as it works, and
// they are added or edited in memory settings, which "View all" opens.
func renderContactMemory(c *ui.Context, s screen, info recipientInfo, a screenActions) {
	data := info.Contact.Memory
	if info.Identity.Group == "team" || data == nil || !data.done || data.failed || len(data.entries) == 0 {
		return
	}
	open := func(entry string) func() {
		if a.OpenMemory == nil {
			return nil
		}
		bot := info.Identity.ID
		return func() { a.OpenMemory(s.Host, view.MemoryFilter{Bot: &bot, Entry: entry}) }
	}
	var all func()
	if run := open(""); run != nil {
		all = func() { inspectorLink(c, "all", i18n.T(c, "assistant_contact_memory_all"), run) }
	}
	inspectorSection(c, "memory", i18n.T(c, "assistant_contact_memory"), all, func() {
		inspectorGroup(c, "memories", func() {
			for i, entry := range data.entries {
				detail := i18n.T(c, "assistant_contact_memory_updated", "when", time.UnixMilli(entry.UpdatedAtMs).Local().Format("2006-01-02 15:04"))
				if entry.Project != nil {
					name := i18n.T(c, "memory_project_unavailable")
					for _, project := range s.Projects {
						if project.Key == *entry.Project {
							name = project.Name
							break
						}
					}
					detail += " · " + name
				}
				renderInspectorRow(c, entry.ID, i == 0, inspectorRow{
					TitlePrefix: func() { inspectorPill(c, "kind", i18n.T(c, "memory_"+entry.Kind), ui.Color{}) },
					Title:       entry.Title, Detail: detail, Open: open(entry.ID),
				})
			}
		})
	})
}
