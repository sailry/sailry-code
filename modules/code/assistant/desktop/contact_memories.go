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

// Only the open contact owns a read. A squad retains counts, while a single
// Bot retains only the summaries that fit in the inspector.
type contactMemoryRead struct {
	node     protocol.NodeID
	user     protocol.UserID
	target   string
	revision uint64
	bots     []string
	cancel   context.CancelFunc

	done, failed bool
	entries      []view.MemorySummary
	counts       map[string]int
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
	if info == nil || info.Contact == nil || info.Identity.Group == "team" && len(info.Contact.Members) == 0 || !p.active || p.readContext == nil ||
		p.visible != nil && !p.visible() || !p.data.connected || services.ReadMemories == nil || services.Async == nil || services.Post == nil {
		p.clearContactMemories()
		return
	}
	squad := info.Identity.Group == "team"
	if r := p.contactMemories; r != nil && r.node == services.Node && r.user == p.data.user &&
		r.target == info.Identity.Key && r.revision == p.data.memoryRevision &&
		(!squad || slices.EqualFunc(r.bots, info.Contact.Members, func(id string, m contactMember) bool { return id == m.Row.ID })) {
		info.Contact.Memory = r
		return
	}

	p.clearContactMemories()
	ctx, cancel := context.WithCancel(p.readContext)
	r := &contactMemoryRead{node: services.Node, user: p.data.user, revision: p.data.memoryRevision, target: info.Identity.Key, cancel: cancel}
	if squad {
		for _, member := range info.Contact.Members {
			r.bots = append(r.bots, member.Row.ID)
		}
	} else {
		r.bots = []string{info.Identity.ID}
	}
	info.Contact.Memory, p.contactMemories = r, r
	if !services.Async(func() {
		var entries []view.MemorySummary
		var counts map[string]int
		limit := contactMemoryLimit
		if squad {
			limit, counts = 0, make(map[string]int, len(r.bots))
		}
		failed := false
		for _, bot := range r.bots {
			if ctx.Err() != nil {
				return
			}
			rows, err := services.ReadMemories(ctx, r.node, view.MemoryFilter{Bot: &bot, Limit: limit})
			if err != nil {
				failed = true
				continue
			}
			if squad {
				counts[bot] = len(rows)
			} else {
				entries = slices.Clone(rows[:min(len(rows), contactMemoryLimit)])
			}
		}
		if ctx.Err() != nil {
			return
		}
		services.Post(func(*ui.Context) {
			if p.closed || p.contactMemories != r || ctx.Err() != nil {
				return
			}
			r.entries, r.counts, r.done, r.failed = entries, counts, true, failed
			r.cancel()
			p.invalidate()
		})
	}) {
		r.done, r.failed = true, true
		cancel()
	}
}

func renderContactMemory(c *ui.Context, s screen, info recipientInfo, a screenActions) {
	if info.Identity.Group == "team" && len(info.Contact.Members) == 0 {
		return
	}
	data := info.Contact.Memory
	open := func(action func(protocol.NodeID, view.MemoryFilter) bool, bot, entry string) func() {
		if action == nil {
			return nil
		}
		return func() { action(s.Host, view.MemoryFilter{Bot: &bot, Entry: entry}) }
	}
	inspectorSection(c, "memory", i18n.T(c, "assistant_contact_memory"), nil, func() {
		if info.Identity.Group == "team" {
			inspectorGroup(c, "member-memories", func() {
				for i, member := range info.Contact.Members {
					detail := i18n.T(c, "assistant_contact_memory_unavailable")
					if data != nil && !data.done {
						detail = i18n.T(c, "assistant_contact_memory_loading")
					} else if data != nil {
						if count, found := data.counts[member.Row.ID]; found {
							key := "assistant_contact_memory_count"
							if count == 1 {
								key = "assistant_contact_memory_single"
							}
							detail = i18n.T(c, key, "n", count)
						}
					}
					renderInspectorRow(c, member.Row.ID, i == 0, inspectorRow{
						Leading: func() { renderAvatarAt(c, member.Row, 24) }, Title: member.Row.displayName(c), Detail: detail,
						Open: open(a.OpenMemory, member.Row.ID, ""),
					})
				}
			})
			return
		}
		switch {
		case data == nil || data.failed:
			inspectorEmpty(c, i18n.T(c, "assistant_contact_memory_unavailable"))
		case !data.done:
			inspectorEmpty(c, i18n.T(c, "assistant_contact_memory_loading"))
		case len(data.entries) == 0:
			inspectorEmpty(c, i18n.T(c, "assistant_contact_memory_empty"))
		default:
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
						Title:       entry.Title, Detail: detail, Open: open(a.OpenMemory, info.Identity.ID, entry.ID),
					})
				}
			})
		}
		ui.Row(c.Key("memory-actions")).Gap(8).Children(func() {
			if data != nil && len(data.entries) > 0 && a.OpenMemory != nil {
				inspectorLink(c, "all", i18n.T(c, "assistant_contact_memory_all"), open(a.OpenMemory, info.Identity.ID, ""))
			}
			if a.NewMemory != nil {
				inspectorLink(c, "add", i18n.T(c, "assistant_contact_memory_add"), open(a.NewMemory, info.Identity.ID, ""))
			}
		})
	})
}
