package mobile

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

// Exercise a mounted view after layout has settled, excluding setup and
// network time. A large directory should not allocate a view for every row.
func benchmarkScreen(a *app) *ui.Tester {
	v := ui.NewTester(a.view, 390, 844)
	v.SetInsets(48, 0, 34, 0)
	v.Frame()
	return v
}

func benchmarkFrames(b *testing.B, v *ui.Tester, first string) {
	// Frame keeps the test clock frozen. Let navigation and sheet springs
	// finish first or a single operation can rebuild the view 20 times.
	v.Advance(3 * time.Second)
	v.Frame()
	if v.FramePending() {
		b.Fatal("layout still requested another frame after settling")
	}
	if !v.HasText(first) {
		b.Fatalf("missing visible item %q: %v", first, v.Texts())
	}
	b.ReportAllocs()
	for b.Loop() {
		v.Frame()
	}
}

func BenchmarkMobilePickers(b *testing.B) {
	for _, n := range []int{8, 600} {
		for _, entry := range []string{"chat", "filtered", "contacts"} {
			b.Run(fmt.Sprintf("%s%d", entry, n), func(b *testing.B) {
				a := newApp()
				a.startDemo()
				defer a.reset()
				var models []any
				for i := 0; i < n; i++ {
					models = append(models, wire.Object{"id": fmt.Sprintf("test-model-%d", i), "efforts": []any{"low", "medium", "high"}})
				}
				a.overview.Providers = append(a.overview.Providers, wire.Object{"id": "many", "name": "Studio", "enabled": true, "models": models})
				if entry != "contacts" {
					a.openThread(a.overview.Chats[1])
					a.openConfiguration("model")
				} else {
					a.tab = 1
					a.push("contacts", wire.Object{"kind": "role"})
				}
				v := benchmarkScreen(a)
				if entry == "contacts" {
					if err := v.Click("Choose model"); err != nil {
						b.Fatal(err)
					}
				}
				first := "test-model-0"
				if entry == "filtered" {
					v.Advance(time.Second)
					if err := v.Click("Search models"); err != nil {
						b.Fatal(err)
					}
					first = fmt.Sprintf("test-model-%d", n-1)
					v.Type(first)
				}
				benchmarkFrames(b, v, first)
			})
		}
	}
}

func BenchmarkDirectorySearch(b *testing.B) {
	a := newApp()
	a.startDemo()
	defer a.reset()
	for i := 0; i < 256; i++ {
		a.overview.Chats = append(a.overview.Chats, inbox.Chat{ID: fmt.Sprint("c", i), Title: "Conversation", Preview: strings.Repeat("Search ★ ☀  test", 600) + " end"})
	}
	a.query = "End"
	a.searching = true
	v := benchmarkScreen(a)
	v.Frame()
	b.Run("repeat", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			v.Frame()
		}
	})
	b.Run("change", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if a.query == "End" {
				a.query = "end."
			} else {
				a.query = "End"
			}
			v.Frame()
		}
	})
}

func BenchmarkMobileDirectories(b *testing.B) {
	for _, name := range []string{"people", "projects", "archive", "profile"} {
		for _, count := range []int{8, 600} {
			b.Run(fmt.Sprint(name, count), func(b *testing.B) {
				a := newApp()
				a.startDemo()
				defer a.reset()
				a.bot = a.overview.Bots[0]
				for i := 0; i < count; i++ {
					id := fmt.Sprint("dir-", i)
					switch name {
					case "people":
						a.tab = 1
						a.overview.Bots = append(a.overview.Bots, inbox.Bot{ID: "role:" + id, Name: id})
					case "projects":
						a.tab = 2
						a.overview.Projects = append(a.overview.Projects, wire.Object{"id": id, "name": id, "worktree": id})
						a.overview.Worktrees = append(a.overview.Worktrees, wire.Object{"id": id, "project": id, "branch": "main"})
					case "archive":
						a.page = archived
						a.overview.Archived = append(a.overview.Archived, inbox.Chat{ID: id, Title: id})
					case "profile":
						a.page = contact
						a.overview.Chats = append(a.overview.Chats, inbox.Chat{ID: id, Title: id, BotID: a.bot.ID})
					}
				}
				benchmarkFrames(b, benchmarkScreen(a), "dir-0")
			})
		}
	}
}
