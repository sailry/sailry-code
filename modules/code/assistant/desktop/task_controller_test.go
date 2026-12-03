package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestBoardRefreshReadsEveryPageWithoutCreatingLedgerEntries(t *testing.T) {
	node := protocol.NodeID{1}
	document, err := json.Marshal(map[string]any{"items": []service.Item{{ID: 7, Title: "Delivery", Delivery: strings.Repeat("Report section. ", 40000)}}})
	if err != nil {
		t.Fatal(err)
	}
	pages := 0
	services := view.Services{Node: node,
		Prepare: func(cmd protocol.Command) protocol.Request { return protocol.NewRequest(node, cmd) },
		Execute: func(_ context.Context, r protocol.Request) (protocol.Output, error) {
			call := r.Command.Data.(*protocol.NativeModuleCall)
			if call.Action != "command_center_list" || !call.ReadOnly {
				t.Fatalf("unexpected board refresh call: %s, read-only %v", call.Action, call.ReadOnly)
			}
			var cursor service.BoardCursor
			if err := json.Unmarshal(call.Input, &cursor); err != nil {
				return protocol.Output{}, err
			}
			page, err := service.EncodeBoardPage(document, cursor)
			pages++
			return protocol.Output{Data: &protocol.NativeModuleResult{Output: page}}, err
		},
	}
	board, err := readBoard(services, nil, t.Context(), true)
	if err != nil || pages < 2 || len(board.Items) != 1 || board.Items[0].ID != 7 {
		t.Fatalf("board after %d pages: %d items, error %v", pages, len(board.Items), err)
	}
}

func TestRecordCleanupUsesCommittedResultAndRefreshedBoard(t *testing.T) {
	for _, tc := range []struct {
		name       string
		deleted    string
		err        error
		refreshErr error
		wantClosed []string
		toasts     int
	}{
		{name: "partial cleanup", deleted: `{"deleted":1}`, wantClosed: []string{"task/7"}, toasts: 1},
		{name: "request rejected", err: errors.New("offline"), toasts: 1},
		{name: "refresh failed", deleted: `{"deleted":1}`, refreshErr: errors.New("offline"), toasts: 1},
		{name: "nothing deleted", deleted: `{"deleted":0}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node := protocol.NodeID{1}
			items := []service.Item{{ID: 7, Node: node, Status: service.Done}, {ID: 8, Node: node, Status: service.Cancelled}}
			var closed []string
			p := &workbench{active: true, data: catalog{connected: true}, projection: screen{CanWrite: true}, recordTabs: map[string]bool{"task/7": true, "task/8": true}}
			p.services = view.Services{Node: node,
				Prepare: func(cmd protocol.Command) protocol.Request { return protocol.NewRequest(node, cmd) },
				Async:   func(fn func()) bool { fn(); return true },
				Post:    func(fn func(*ui.Context)) bool { fn(nil); return true },
				ClosePanelTab: func(_, key string) bool {
					closed = append(closed, key)
					return true
				},
				Execute: func(_ context.Context, req protocol.Request) (protocol.Output, error) {
					if len(closed) != 0 {
						t.Fatal("closed a record before the command and refresh completed")
					}
					if req.Command.Data.(*protocol.NativeModuleCall).Action == "card_delete" {
						return protocol.Output{Data: protocol.NativeModuleResult{Output: json.RawMessage(tc.deleted)}}, tc.err
					}
					left := items
					if tc.err == nil && tc.deleted == `{"deleted":1}` {
						left = items[1:]
					}
					raw, err := json.Marshal(map[string]any{"items": left})
					if err != nil {
						t.Fatal(err)
					}
					return protocol.Output{Data: protocol.NativeModuleResult{Output: raw}}, tc.refreshErr
				},
			}
			var toasts []taskToast
			window := ui.NewTester(func(c *ui.Context) {
				if toasts == nil {
					p.deleteTaskRecords(c, items)
					toasts = append([]taskToast{}, taskUIOf(c).toasts...)
				}
			}, 300, 100)
			window.Frame()
			if !slices.Equal(closed, tc.wantClosed) || len(toasts) != tc.toasts || tc.err != nil && toasts[0].text != tc.err.Error() {
				t.Fatalf("closed %v, toasts %+v", closed, toasts)
			}
		})
	}
}

func TestManagedTaskMergeShowsActualCleanupResult(t *testing.T) {
	cat := i18n.New(Locales)
	for _, tc := range []struct{ result, message string }{
		{`{"merged":true,"worktree_removed":false}`, "assistant_boss_worktree_retained"},
		{`{"merged":true,"worktree_removed":true}`, "assistant_boss_worktree_merged"},
	} {
		t.Run(tc.message, func(t *testing.T) {
			node := protocol.NodeID{1}
			p := &workbench{active: true, data: catalog{connected: true}}
			p.services = view.Services{Node: node,
				Prepare: func(cmd protocol.Command) protocol.Request { return protocol.NewRequest(node, cmd) },
				Async:   func(fn func()) bool { fn(); return true },
				Post:    func(fn func(*ui.Context)) bool { fn(nil); return true },
				Execute: func(_ context.Context, req protocol.Request) (protocol.Output, error) {
					raw := `{}`
					if req.Command.Data.(*protocol.NativeModuleCall).Action == "task_merge_worktree" {
						raw = tc.result
					}
					return protocol.Output{Data: protocol.NativeModuleResult{Output: json.RawMessage(raw)}}, nil
				},
			}
			var got []taskToast
			window := ui.NewTester(func(c *ui.Context) {
				i18n.Bind(c, cat)
				if got == nil {
					p.mergeTaskWorktree(c, service.Item{ID: 1, Revision: 2, ManagedWorktree: true, Worktree: protocol.WorktreeID{1}, Branch: "feature"})
					got = slices.Clone(taskUIOf(c).toasts)
				}
			}, 300, 100)
			window.SetLocale("en")
			window.Frame()
			if len(got) != 1 || got[0].text != cat.In("en", tc.message, "branch", "feature") {
				t.Fatalf("merge result %s produced %+v", tc.result, got)
			}
		})
	}
}
