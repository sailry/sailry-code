package desktop

import (
	"context"
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestContactMemoryReadsTrackHostUserRecipientAndRevision(t *testing.T) {
	var jobs []func()
	var deliveries []func(*ui.Context)
	var reads int
	first, second := protocol.NodeID{1}, protocol.NodeID{2}
	p := workbench{active: true, readContext: t.Context(), data: catalog{connected: true}}
	p.services = view.Services{
		Node:  first,
		Async: func(fn func()) bool { jobs = append(jobs, fn); return true },
		Post:  func(fn func(*ui.Context)) bool { deliveries = append(deliveries, fn); return true },
		ReadMemories: func(_ context.Context, node protocol.NodeID, filter view.MemoryFilter) ([]view.MemorySummary, error) {
			reads++
			if filter.Bot == nil || filter.Project != nil || filter.Entry != "" {
				t.Fatalf("incorrect contact filter: %+v", filter)
			}
			out := make([]view.MemorySummary, 8)
			for i := range out {
				out[i] = view.MemorySummary{ID: fmt.Sprint(i), Title: fmt.Sprintf("%s/%s/%d", node, *filter.Bot, i)}
			}
			if filter.Limit != 0 && filter.Limit != 5 {
				t.Fatalf("unexpected limit %d", filter.Limit)
			}
			return out, nil
		},
	}
	makeContact := func(id, group string, members ...string) screen {
		s := screen{Inspector: &recipientInfo{Identity: recipientRow{ID: id, Key: group + ":" + id, Group: group}, Contact: &contactInfo{}}}
		for _, m := range members {
			s.Inspector.Contact.Members = append(s.Inspector.Contact.Members, contactMember{Row: recipientRow{ID: m}})
		}
		return s
	}
	alone := makeContact("alex", "role")
	p.projectContactMemories(&alone)
	p.projectContactMemories(&alone)
	if len(jobs) != 1 || reads != 0 {
		t.Fatalf("reprojecting performed extra reads: %d jobs, %d reads", len(jobs), reads)
	}
	jobs[0]()
	p.services.Node = second
	p.projectContactMemories(&alone)
	deliveries[0](nil)
	if alone.Inspector.Contact.Memory.done {
		t.Fatal("a late result from another host replaced the selected host")
	}
	jobs[1]()
	deliveries[1](nil)
	loaded := alone.Inspector.Contact.Memory
	if len(loaded.entries) != 5 || loaded.entries[0].Title != fmt.Sprintf("%s/alex/0", second) {
		t.Fatalf("wrong recent entries: %+v", loaded.entries)
	}
	p.data.user = protocol.UserID{2}
	p.projectContactMemories(&alone)
	if loaded == alone.Inspector.Contact.Memory || alone.Inspector.Contact.Memory.done {
		t.Fatal("a different controller user retained the previous owner's entries")
	}
	p.data.memoryRevision++
	p.projectContactMemories(&alone)
	jobs[2]()
	if reads != 2 {
		t.Fatal("a superseded revision still issued a read")
	}
	jobs[3]()
	squad := makeContact("squad", "team", "alex", "lin")
	p.projectContactMemories(&squad)
	deliveries[2](nil)
	jobs[4]()
	deliveries[3](nil)
	group := squad.Inspector.Contact.Memory
	if !group.done || group.counts["alex"] != 8 || group.counts["lin"] != 8 || len(group.entries) != 0 {
		t.Fatalf("incorrect squad counts: %+v", group)
	}
	squad.Inspector.Contact.Members = squad.Inspector.Contact.Members[:1]
	p.projectContactMemories(&squad)
	if len(jobs) != 6 || squad.Inspector.Contact.Memory == group {
		t.Fatal("changed squad membership reused old counts")
	}
	p.projectContactMemories(&screen{})
	jobs[5]()
	if p.contactMemories != nil || reads != 5 {
		t.Fatal("leaving the inspector retained or issued a read")
	}
}

func TestContactMemoryInspectorOpensScopedSettings(t *testing.T) {
	host := protocol.NodeID{3}
	bot := recipientRow{Key: "role:alex", ID: "alex", Name: "Alex", Group: "role"}
	project := "p"
	s := screen{Host: host, Projects: []projectRow{{Key: project, Name: "Design"}}}
	info := recipientInfo{Identity: bot, Contact: &contactInfo{Memory: &contactMemoryRead{done: true}}}
	type request struct {
		node       protocol.NodeID
		bot, entry string
		create     bool
	}
	var calls []request
	open := func(create bool) func(protocol.NodeID, view.MemoryFilter) bool {
		return func(node protocol.NodeID, f view.MemoryFilter) bool {
			if f.Bot == nil || f.Project != nil || f.Limit != 0 {
				t.Fatalf("unexpected settings scope: %+v", f)
			}
			calls = append(calls, request{node, *f.Bot, f.Entry, create})
			return true
		}
	}
	actions := screenActions{OpenMemory: open(false), NewMemory: open(true)}
	catalog := i18n.New(Locales)
	window := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Light)
		ui.Column(c.Key("body")).FillWidth().Children(func() { renderContactMemory(c, s, info, actions) })
	}, 520, 900)
	window.SetLocale("en")
	window.Frame()
	click := func(label string, want request) {
		t.Helper()
		before := len(calls)
		if err := window.Click(label); err != nil {
			t.Fatal(err, window.Texts())
		}
		window.Frame()
		if len(calls) != before+1 || calls[before] != want {
			t.Fatalf("click %q produced %+v, want %+v", label, calls, want)
		}
	}
	if !window.HasText(catalog.In("en", "assistant_contact_memory_empty")) {
		t.Fatal(window.Texts())
	}
	click("Add", request{node: host, bot: "alex", create: true})
	info.Contact.Memory.entries = []view.MemorySummary{{ID: "note", Kind: "reference", Title: "Design tokens", Project: &project, UpdatedAtMs: 1234}}
	window.Frame()
	click("Design tokens", request{node: host, bot: "alex", entry: "note"})
	click("View all", request{node: host, bot: "alex"})
	click("Add", request{node: host, bot: "alex", create: true})
	info.Identity = recipientRow{Key: "team:studio", ID: "studio", Group: "team"}
	info.Contact.Members = []contactMember{{Row: bot}, {Row: recipientRow{Key: "role:lin", ID: "lin", Name: "Lin", Group: "role"}}}
	info.Contact.Memory = &contactMemoryRead{done: true, counts: map[string]int{"alex": 6, "lin": 0}}
	window.Frame()
	if !window.HasText("6 memories") || !window.HasText("0 memories") || window.HasText("Add") {
		t.Fatal(window.Texts())
	}
	click("Alex", request{node: host, bot: "alex"})
	click("Lin", request{node: host, bot: "lin"})
}
