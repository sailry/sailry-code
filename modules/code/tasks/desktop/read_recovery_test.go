package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestFeedbackDetailRecoversSameKey(t *testing.T) {
	for _, failure := range []string{"async", "rpc", "timeout", "warning", "persistent"} {
		t.Run(failure, func(t *testing.T) {
			b := newBoardView()
			b.services = storeBackedTestServices(service.NewStore(t.TempDir()))
			var attempts int
			b.services.Post = func(func(*ui.Context)) bool { t.Fatal("used shared dispatcher"); return false }
			b.services.Async = func(job func()) bool {
				attempts++
				if failure == "async" && attempts == 1 {
					return false
				}
				job()
				return true
			}
			b.services.Execute = func(_ context.Context, req protocol.Request) (protocol.Output, error) {
				if req.Command.Data.(*protocol.NativeModuleCall).Action != "triage_detail" {
					t.Fatal(req.Command)
				}
				result := feedbackResult{Detail: service.TriageDetail{ItemID: 7, BodyMarkdown: "Recovered detail"}}
				if attempts == 1 || failure == "persistent" && attempts == 2 {
					switch failure {
					case "timeout":
						return protocol.Output{}, context.DeadlineExceeded
					case "warning":
						result.Warning = "partial"
					default:
						return protocol.Output{}, errors.New("offline")
					}
				}
				raw, err := json.Marshal(result)
				return protocol.Output{Data: protocol.NativeModuleResult{Output: raw}}, err
			}
			item := service.TriageItem{ID: 7, Summary: "Summary", UpdatedSeq: 1}
			refresh := ui.NewSignal(0)
			tt := ui.NewTester(func() {
				c := ui.Current()
				i18n.Bind(c, i18n.New(Locales))
				theme.Apply(c, "", theme.Light)
				doc := newFeedbackDocument()
				ui.Dynamic(func() { refresh.Get(); doc.render(c, b, item, nil) })
			}, 520, 440)
			defer tt.Close()
			tt.Frame()
			for i := range 10 {
				refresh.Set(i + 1)
				tt.Frame()
			}
			if failure == "warning" {
				tt.Advance(time.Minute)
				refresh.Set(11)
				tt.Frame()
				if attempts != 1 || !tt.HasText("Recovered detail") {
					t.Fatal("refetched warning with valid detail", attempts, tt.Texts())
				}
				return
			}
			if attempts != 1 || !tt.HasText("Summary") {
				t.Fatal(attempts, tt.Texts())
			}
			tt.Advance(2 * time.Second)
			tt.Frame()
			tt.Frame()
			if attempts != 2 {
				t.Fatal("missing bounded retry", attempts)
			}
			if failure == "persistent" {
				refresh.Set(11)
				tt.Frame()
				if attempts != 2 {
					t.Fatal("retried before cooldown", attempts)
				}
				tt.Advance(4 * time.Second)
				tt.Frame()
				if attempts != 2 {
					t.Fatal("unbounded timer", attempts)
				}
				refresh.Set(12)
				tt.Frame()
				tt.Frame()
			}
			if !tt.HasText("Recovered detail") {
				t.Fatal("not recovered", tt.Texts())
			}
			before := attempts
			refresh.Set(13)
			tt.Advance(time.Minute)
			tt.Frame()
			if attempts != before {
				t.Fatal("refetched successful detail")
			}
		})
	}
}

func TestFeedbackRetryResolvesNodeAndClearsStaleWarning(t *testing.T) {
	for _, mismatch := range []bool{false, true} {
		name := "resolved"
		if mismatch {
			name = "wrong item"
		}
		t.Run(name, func(t *testing.T) {
			b := newBoardView()
			b.services = storeBackedTestServices(service.NewStore(t.TempDir()))
			calls := 0
			b.services.Execute = func(context.Context, protocol.Request) (protocol.Output, error) {
				calls++
				if calls == 1 {
					return protocol.Output{}, errors.New("offline")
				}
				result := feedbackResult{Detail: service.TriageDetail{ItemID: 7, BodyMarkdown: "Current detail"}}
				if mismatch && calls == 2 {
					result.Detail.ItemID = 8
					result.Warning = "other warning"
				}
				raw, err := json.Marshal(result)
				return protocol.Output{Data: protocol.NativeModuleResult{Output: raw}}, err
			}
			item := service.TriageItem{ID: 7, Summary: "Summary"}
			refresh := ui.NewSignal(0)
			var doc *feedbackDocument
			tt := ui.NewTester(func() {
				c := ui.Current()
				i18n.Bind(c, i18n.New(Locales))
				theme.Apply(c, "", theme.Light)
				doc = newFeedbackDocument()
				ui.Dynamic(func() { refresh.Get(); doc.render(c, b, item, nil) })
			}, 520, 440)
			defer tt.Close()
			tt.Frame()
			if calls != 1 || doc.data.Peek().Warning == "" {
				t.Fatal("first failure missing")
			}
			b.attachSlotContext(view.Services{Node: protocol.NodeID{1}}, nil)
			tt.Advance(2 * time.Second)
			tt.Frame()
			tt.Frame()
			if calls != 2 || doc.data.Peek().Warning != "" {
				t.Fatal(calls, doc.data.Peek().Warning)
			}
			if mismatch && (!tt.HasText("Summary") || tt.HasText("Current detail")) {
				t.Fatal("wrong item replaced fallback", tt.Texts())
			}
			refresh.Set(1)
			tt.Frame()
			if calls != 2 {
				t.Fatal("resolved node missed the document cache or cooldown", calls)
			}
			if mismatch {
				tt.Advance(4 * time.Second)
				refresh.Set(2)
				tt.Frame()
				tt.Frame()
			}
			if !tt.HasText("Current detail") {
				t.Fatal(tt.Texts())
			}
		})
	}
}

func TestFeedbackRetryRetiresWithSelectionAndBinding(t *testing.T) {
	for _, mode := range []string{"selection", "binding", "unmount"} {
		t.Run(mode, func(t *testing.T) {
			b := newBoardView()
			b.services = storeBackedTestServices(service.NewStore(t.TempDir()))
			b.services.Node = protocol.NodeID{1}
			calls := 0
			b.services.Execute = func(context.Context, protocol.Request) (protocol.Output, error) {
				calls++
				if calls == 1 {
					return protocol.Output{}, errors.New("temporary failure")
				}
				id := uint64(1)
				if mode == "selection" {
					id = 2
				}
				raw, err := json.Marshal(feedbackResult{Detail: service.TriageDetail{ItemID: id, BodyMarkdown: "Current detail"}})
				return protocol.Output{Data: protocol.NativeModuleResult{Output: raw}}, err
			}
			visible, selected, change := ui.NewSignal(true), ui.NewSignal(uint64(1)), ui.NewSignal(false)
			tt := ui.NewTester(func() {
				c := ui.Current()
				i18n.Bind(c, i18n.New(Locales))
				theme.Apply(c, "", theme.Light)
				ui.Show(visible, func() {
					doc := newFeedbackDocument()
					ui.Dynamic(func() {
						change.Get()
						doc.render(c, b, service.TriageItem{ID: selected.Get(), Summary: "Summary"}, nil)
					})
				})
			}, 520, 440)
			defer tt.Close()
			tt.Frame()
			if calls != 1 {
				t.Fatal(calls)
			}
			switch mode {
			case "selection":
				selected.Set(2)
			case "binding":
				s := b.services
				b.attachSlotContext(view.Services{Node: protocol.NodeID{2}}, nil)
				b.attachSlotContext(s, nil)
				tt.Advance(2 * time.Second)
				tt.Frame()
				if calls != 1 {
					t.Fatal("retired binding retried")
				}
				change.Set(true)
			case "unmount":
				visible.Set(false)
			}
			tt.Frame()
			tt.Advance(2 * time.Second)
			tt.Frame()
			if mode == "unmount" {
				if calls != 1 {
					t.Fatal("unmounted panel retried")
				}
			} else if calls != 2 || !tt.HasText("Current detail") {
				t.Fatal(calls, tt.Texts())
			}
		})
	}
}

func TestHistoryPostRestoresSurvivingDetail(t *testing.T) {
	for _, mode := range []string{"rejected", "discarded", "missing"} {
		t.Run(mode, func(t *testing.T) {
			b, router := boardViewFor(nil)
			b.fetching, b.pollInterval = true, 0
			b.state.Items = []service.Item{{ID: 1, Title: "Review", Revision: 1, Status: service.Todo}}
			b.services = storeBackedTestServices(service.NewStore(t.TempDir()))
			var jobs []func()
			b.services.Async = func(job func()) bool { jobs = append(jobs, job); return true }
			var posts int
			b.services.Post = func(func(*ui.Context)) bool { posts++; return mode == "discarded" }
			wantPosts := 2
			if mode == "missing" {
				b.services.Post, wantPosts = nil, 0
			}
			calls := 0
			b.services.Execute = func(_ context.Context, req protocol.Request) (protocol.Output, error) {
				if req.Command.Data.(*protocol.NativeModuleCall).Action != "board_history" {
					t.Fatal(req.Command)
				}
				calls++
				if calls == 1 {
					return protocol.Output{}, errors.New("unavailable")
				}
				return protocol.Output{Data: protocol.NativeModuleResult{Output: json.RawMessage(`{"records":[{"text":"Recovered history"}]}`)}}, nil
			}
			tt := ui.NewTester(func() {
				c := ui.Current()
				i18n.Bind(c, i18n.New(Locales))
				theme.Apply(c, "", theme.Light)
				renderTaskDetailPanel(c, b, router, native.PanelTab{Kind: panelKindTaskDetail, ID: "task:1"})
			}, 900, 700)
			defer tt.Close()
			tt.SetLocale("en")
			tt.Frame()
			if len(jobs) != 1 {
				t.Fatal("expected history read", len(jobs))
			}
			jobs[0]()
			for range 5 {
				tt.Frame()
			}
			const retry = "Retry loading activity"
			btn, ok := tt.AccessByRole(ui.RoleButton, retry)
			if !ok || btn.Disabled || len(jobs) != 1 {
				t.Fatal("missing retry or automatic retry loop", len(jobs), tt.Texts())
			}
			tt.ClickAt(btn.Bounds.Center())
			tt.Frame()
			if len(jobs) != 2 {
				t.Fatal("retry did not request history", len(jobs))
			}
			jobs[1]()
			tt.Frame()
			if _, present := tt.AccessByRole(ui.RoleButton, retry); present || !tt.HasText("Recovered history") || len(jobs) != 2 || posts != wantPosts {
				t.Fatal(tt.Texts(), len(jobs), posts)
			}
		})
	}
}
