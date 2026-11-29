package assistantnode

import (
	"bytes"
	"context"
	"encoding/json"
	"io"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

var _ native.PackageSourceProvider = module{}

func decodeSourceInput(raw json.RawMessage, out any) error {
	if len(raw) > 8192 {
		return invalidCall("source payload is too large")
	}
	if len(raw) == 0 {
		raw = json.RawMessage("{}")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(out) != nil || d.Decode(new(any)) != io.EOF {
		return invalidCall("invalid source payload")
	}
	return nil
}

// CallPackageSource is invoked only by the package-runtime bridge. The owner
// and project come from the authorized invocation, outside plugin-controlled JSON.
func (module) CallPackageSource(ctx context.Context, host native.Host, pkg string, project protocol.ProjectID, op string, raw json.RawMessage) (json.RawMessage, error) {
	if host == nil || project == (protocol.ProjectID{}) || pkg == "" {
		return nil, permissionDenied("project plugin invocation required")
	}
	user, err := host.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	if !user.Local {
		return nil, permissionDenied("Work sources require the local owner's plugin invocation")
	}
	if err := host.CheckProjectAccess(ctx, project, op != "bindings"); err != nil {
		return nil, err
	}
	installed, enabled, err := host.PluginInstalled(ctx, pkg)
	if err != nil {
		return nil, err
	}
	if !installed || !enabled {
		return nil, permissionDenied("source plugin is unavailable")
	}
	svc, ok := boardServiceFor(host)
	if !ok || svc.store == nil {
		return nil, invalidCall("Work service is unavailable")
	}
	if op == "bindings" {
		if err := decodeSourceInput(raw, &struct{}{}); err != nil {
			return nil, err
		}
		all, err := svc.store.ListProjectSources(project)
		if err != nil {
			return nil, err
		}
		type binding struct {
			SourceID string `json:"source_id"`
			Target   string `json:"target"`
		}
		bindings := []binding{}
		for _, s := range all {
			if s.Kind == assistant.SourceKindPlugin && s.PackageID == pkg && s.Enabled {
				bindings = append(bindings, binding{s.ID, s.Target})
			}
		}
		return json.Marshal(map[string]any{"bindings": bindings})
	}
	var locator struct {
		SourceID string `json:"source_id"`
	}
	if len(raw) > 8192 || json.Unmarshal(raw, &locator) != nil || locator.SourceID == "" {
		return nil, invalidCall("source ID is required")
	}
	src, found, err := svc.store.ReadProjectSource(project, locator.SourceID)
	if err != nil {
		return nil, err
	}
	if !found || !src.Enabled || src.Kind != assistant.SourceKindPlugin || src.PackageID != pkg {
		return nil, permissionDenied("project source unavailable to this plugin")
	}
	switch op {
	case "report":
		var in assistant.SourceReport
		if err := decodeSourceInput(raw, &in); err != nil {
			return nil, err
		}
		r, err := svc.store.IngestSourceReport(host.LocalNodeID(), src, in, false, nowOrWall(host).UnixMilli())
		if err != nil {
			return nil, mapStoreErr(err)
		}
		return json.Marshal(map[string]any{"triage_id": r.Triage, "inbox_id": r.Inbox})
	case "claim":
		var in struct {
			SourceID string `json:"source_id"`
			Claim    string `json:"claim_id"`
		}
		if err := decodeSourceInput(raw, &in); err != nil {
			return nil, err
		}
		e, send, err := svc.store.ClaimSourceEffect(src, in.Claim)
		if err != nil {
			return nil, mapStoreErr(err)
		}
		if e != nil {
			e.Sequence = 0
			e.Binding = ""
			e.Claim = ""
		}
		return json.Marshal(map[string]any{"delivery": e, "can_send": send})
	case "ack":
		var in struct {
			SourceID string `json:"source_id"`
			Claim    string `json:"claim_id"`
			Delivery string `json:"delivery_id"`
			Outcome  string `json:"outcome"`
			Receipt  string `json:"receipt,omitempty"`
		}
		if err := decodeSourceInput(raw, &in); err != nil {
			return nil, err
		}
		e, err := svc.store.AckSourceEffect(src, in.Claim, in.Delivery, in.Outcome, in.Receipt)
		if err != nil {
			return nil, mapStoreErr(err)
		}
		return json.Marshal(map[string]string{"id": e.ID, "outcome": e.State})
	default:
		return nil, invalidCall("unknown Work source operation")
	}
}
