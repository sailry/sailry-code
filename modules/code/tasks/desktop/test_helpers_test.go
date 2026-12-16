package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

var (
	testViewsMu sync.Mutex
	testViews   = map[*service.Store]*boardView{}
)

func newTestBoardView(store *service.Store) *boardView {
	bv := newBoardView()
	if store != nil {
		bv.pollInterval = 0
		bv.attachSlotContext(storeBackedTestServices(store), nil)
		_ = bv.snapshot()
	}
	return bv
}

func boardViewFor(store *service.Store) (*boardView, *taskLinkRouter) {
	if store == nil {
		bv := newBoardView()
		router := newTaskLinkRouter(bv)
		bv.router = router
		return bv, router
	}
	testViewsMu.Lock()
	defer testViewsMu.Unlock()
	if bv, ok := testViews[store]; ok && bv != nil {
		if bv.router == nil {
			bv.router = newTaskLinkRouter(bv)
		}
		return bv, bv.router
	}
	bv := newTestBoardView(store)
	router := newTaskLinkRouter(bv)
	bv.router = router
	testViews[store] = bv
	return bv, router
}

func boardForTestStore(store *service.Store) *Board {
	bv, router := boardViewFor(store)
	return &Board{view: bv, router: router}
}

func storeBackedTestServices(store *service.Store) view.Services {
	return view.Services{
		Prepare: func(cmd protocol.Command) protocol.Request {
			return protocol.NewRequest(protocol.NodeID{1}, cmd)
		},
		Async: func(fn func()) bool { fn(); return true },
		Post:  func(fn func(*ui.Context)) bool { fn(nil); return true },
		Execute: func(_ context.Context, req protocol.Request) (protocol.Output, error) {
			if req.Command.Kind != protocol.CallNativeModule {
				return protocol.Output{}, errors.New("unexpected command")
			}
			call, ok := req.Command.Data.(*protocol.NativeModuleCall)
			if !ok || call == nil || call.Module != "tasks" {
				return protocol.Output{}, errors.New("unexpected native module call")
			}
			switch call.Action {
			case "command_center_list":
				var req struct {
					SinceVersion string `json:"since_version,omitempty"`
				}
				_ = json.Unmarshal(call.Input, &req)
				st, err := store.ReadCommandCenterState(time.Now())
				if err != nil {
					return protocol.Output{}, err
				}
				stateRaw, _ := json.Marshal(st)
				sum := sha256.Sum256(stateRaw)
				pos, _ := store.RecordPosition()
				ver := fmt.Sprintf("%s:%d", hex.EncodeToString(sum[:8]), pos)
				if req.SinceVersion != "" && req.SinceVersion == ver {
					raw, _ := json.Marshal(commandCenterRPCResponse{Unchanged: true, Version: ver})
					return protocol.Output{Kind: "native_module_result", Data: protocol.NativeModuleResult{Output: raw}}, nil
				}
				raw, err := json.Marshal(commandCenterRPCResponse{
					Version:            ver,
					Bots:               st.Bots,
					Items:              st.Items,
					Bindings:           st.Bindings,
					Groups:             st.Groups,
					Charters:           st.Charters,
					Reports:            st.Reports,
					Inbox:              st.Inbox,
					WakeUsage:          st.WakeUsage,
					Minutes:            st.Minutes,
					Sources:            st.Sources,
					Triage:             st.TriageItems,
					ContactPermissions: st.ContactPermissions,
					SailryChat:         st.SailryChat,
				})
				if err != nil {
					return protocol.Output{}, err
				}
				return protocol.Output{Kind: "native_module_result", Data: protocol.NativeModuleResult{Output: raw}}, nil
			case "delivery_checks_save":
				var payload struct {
					service.Charter
					ExpectedRevision uint64 `json:"expected_revision"`
				}
				if err := json.Unmarshal(call.Input, &payload); err != nil {
					return protocol.Output{}, err
				}
				saved, err := store.SaveDeliveryChecks(payload.Project, payload.AcceptanceCommands, payload.ExpectedRevision)
				if err != nil {
					return protocol.Output{}, err
				}
				raw, _ := json.Marshal(saved)
				return protocol.Output{Kind: "native_module_result", Data: protocol.NativeModuleResult{Output: raw}}, nil
			case "board_history":
				var payload struct {
					Item uint64 `json:"item"`
				}
				if err := json.Unmarshal(call.Input, &payload); err != nil {
					return protocol.Output{}, err
				}
				recs, err := store.History(payload.Item)
				if err != nil {
					return protocol.Output{}, err
				}
				raw, _ := json.Marshal(struct {
					Records []service.TaskRecord `json:"records"`
				}{Records: recs})
				return protocol.Output{Kind: "native_module_result", Data: protocol.NativeModuleResult{Output: raw}}, nil
			case "card_answer":
				var payload struct {
					Item     uint64 `json:"item"`
					Revision uint64 `json:"revision"`
					Answer   string `json:"answer"`
				}
				if err := json.Unmarshal(call.Input, &payload); err != nil {
					return protocol.Output{}, err
				}
				updated, _, err := store.AnswerNeedsInputWithDelta(payload.Item, payload.Revision, payload.Answer)
				if err != nil {
					return protocol.Output{}, err
				}
				raw, _ := json.Marshal(updated)
				return protocol.Output{Kind: "native_module_result", Data: protocol.NativeModuleResult{Output: raw}}, nil
			case "card_cancel":
				var payload struct {
					Item     uint64 `json:"item"`
					Revision uint64 `json:"revision"`
				}
				if err := json.Unmarshal(call.Input, &payload); err != nil {
					return protocol.Output{}, err
				}
				moved, err := store.Move(payload.Item, payload.Revision, service.Cancelled)
				if err != nil {
					return protocol.Output{}, err
				}
				raw, _ := json.Marshal(moved)
				return protocol.Output{Kind: "native_module_result", Data: protocol.NativeModuleResult{Output: raw}}, nil
			case "card_accept", "task_merge_worktree":
				var payload struct {
					Item     uint64 `json:"item"`
					Revision uint64 `json:"revision"`
				}
				if err := json.Unmarshal(call.Input, &payload); err != nil {
					return protocol.Output{}, err
				}
				accepted, err := store.Accept(payload.Item, payload.Revision, "")
				if err != nil {
					return protocol.Output{}, err
				}
				raw, _ := json.Marshal(accepted)
				return protocol.Output{Kind: "native_module_result", Data: protocol.NativeModuleResult{Output: raw}}, nil
			case "source_save":
				var payload struct {
					service.ProjectSource
					ExpectedRevision uint64 `json:"expected_revision"`
				}
				if err := json.Unmarshal(call.Input, &payload); err != nil {
					return protocol.Output{}, err
				}
				saved, err := store.SaveProjectSource(payload.ProjectSource, payload.ExpectedRevision)
				if err != nil {
					return protocol.Output{}, err
				}
				raw, _ := json.Marshal(saved)
				return protocol.Output{Kind: "native_module_result", Data: protocol.NativeModuleResult{Output: raw}}, nil
			case "source_delete":
				var payload struct {
					Project          protocol.ProjectID `json:"project"`
					ID               string             `json:"id"`
					ExpectedRevision uint64             `json:"expected_revision"`
				}
				if err := json.Unmarshal(call.Input, &payload); err != nil {
					return protocol.Output{}, err
				}
				if err := store.DeleteProjectSource(payload.Project, payload.ID, payload.ExpectedRevision); err != nil {
					return protocol.Output{}, err
				}
				return protocol.Output{Kind: "native_module_result", Data: protocol.NativeModuleResult{Output: json.RawMessage(`{}`)}}, nil
			case "triage_dismiss":
				var payload struct {
					Project protocol.ProjectID `json:"project"`
					ID      uint64             `json:"id"`
				}
				if err := json.Unmarshal(call.Input, &payload); err != nil {
					return protocol.Output{}, err
				}
				if _, err := store.DismissTriageItem(payload.Project, payload.ID); err != nil {
					return protocol.Output{}, err
				}
				return protocol.Output{Kind: "native_module_result", Data: protocol.NativeModuleResult{Output: json.RawMessage(`{}`)}}, nil
			default:
				return protocol.Output{}, fmt.Errorf("unsupported test tasks action %q", call.Action)
			}
		},
	}
}
