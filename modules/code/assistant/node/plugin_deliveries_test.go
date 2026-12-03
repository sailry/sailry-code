package assistantnode

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
)

func TestPluginReceivesTaskDeliveryEventsAndRecoversPendingAtStartup(t *testing.T) {
	project := protocol.ProjectID{2}
	host, svc, _ := newPluginChannelTestHost(t, map[protocol.ProjectID]string{project: "App"})
	dir := t.TempDir()
	svc.store = assistant.NewStore(dir)
	store := svc.store
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")
	makeCard := func(target string) (assistant.ProjectSource, assistant.Item) {
		t.Helper()
		src, err := store.SaveProjectSource(assistant.ProjectSource{Project: project, Kind: assistant.SourceKindPlugin, PackageID: "channel", Target: target, Enabled: true, TwoWay: assistant.SourceTwoWay{CommentOnDelivered: true, CommentOnDone: true}}, 0)
		if err != nil {
			t.Fatal(err)
		}
		r, err := store.IngestSourceReport(host.LocalNodeID(), src, assistant.SourceReport{EventID: "incoming", ExternalID: "request", Title: "Task", Body: "Fix it"}, false, host.Now().UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		_, card, err := store.PromoteTriageItem(project, r.Triage, host.LocalNodeID(), "self", "user", "", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		card, err = store.Move(card.ID, card.Revision, assistant.InProgress)
		if err != nil {
			t.Fatal(err)
		}
		return src, card
	}

	type observation struct {
		wake   native.WorkDeliveryEvent
		events []string
		err    error
	}
	seen := make(chan observation, 8)
	host.events.On(native.EventWorkDeliveryQueued, func(ctx context.Context, payload any) error {
		w := payload.(native.WorkDeliveryEvent)
		o := observation{wake: w}
		defer func() { seen <- o }()
		for {
			claim := protocol.NewRequestID().String()
			msg, _ := json.Marshal(map[string]string{"source_id": w.SourceID, "claim_id": claim})
			out, err := (module{}).CallPackageSource(ctx, host, w.Package, project, "claim", msg)
			if err != nil {
				o.err = err
				return err
			}
			var result struct {
				Delivery *assistant.SourceEffect
				CanSend  bool `json:"can_send"`
			}
			if err := json.Unmarshal(out, &result); err != nil {
				o.err = err
				return err
			}
			if result.Delivery == nil {
				return nil
			}
			if !result.CanSend {
				o.err = fmt.Errorf("duplicate claim for %s", result.Delivery.ID)
				return o.err
			}
			ack, _ := json.Marshal(map[string]string{"source_id": w.SourceID, "claim_id": claim, "delivery_id": result.Delivery.ID, "outcome": "succeeded", "receipt": "remote"})
			if _, err := (module{}).CallPackageSource(ctx, host, w.Package, project, "ack", ack); err != nil {
				o.err = err
				return err
			}
			o.events = append(o.events, result.Delivery.Event)
		}
	})
	assertDelivery := func(src assistant.ProjectSource, events ...string) {
		t.Helper()
		select {
		case got := <-seen:
			if got.err != nil || got.wake.Package != src.PackageID || got.wake.SourceID != src.ID || got.wake.ExternalID != "request" || got.wake.Event != events[0] || !slices.Equal(got.events, events) {
				t.Fatalf("delivery=%+v, want %s %v", got, src.ID, events)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("no delivery for %s %v", src.ID, events)
		}
	}

	src, card := makeCard("ops")
	svc.sourceRuntime = newSourceSupervisor(svc)
	stop := func() {
		if svc.sourceRuntime != nil {
			svc.Close()
			svc.sourceRuntime = nil
		}
	}
	t.Cleanup(stop)
	command := func(action, key, value string) {
		t.Helper()
		msg, _ := json.Marshal(map[string]any{"item": card.ID, "revision": card.Revision, key: value})
		out, _, err := svc.CallWithEvents(ctx, host.LocalNodeID(), protocol.NewRequestID(), protocol.NativeModuleCall{ProjectID: project, Action: action, Input: msg})
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(out, &card); err != nil {
			t.Fatal(err)
		}
	}
	command("card_deliver", "text", "Ready for review")
	assertDelivery(src, "delivered")
	command("card_accept", "note", "Accepted")
	assertDelivery(src, "accepted")
	stop()

	// Simulate a stop between committing both transitions and notifying the
	// plugin. Its first event after restart drains both pending deliveries.
	pending, second := makeCard("support")
	second, err := store.Deliver(second.ID, second.Revision, "Ready")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Accept(second.ID, second.Revision, "Reviewed"); err != nil {
		t.Fatal(err)
	}
	disabled, third := makeCard("disabled")
	if _, err = store.Deliver(third.ID, third.Revision, "Ready"); err != nil {
		t.Fatal(err)
	}
	disabled.Enabled = false
	if _, err = store.SaveProjectSource(disabled, disabled.Revision); err != nil {
		t.Fatal(err)
	}

	svc.store = assistant.NewStore(dir)
	svc.sourceRuntime = newSourceSupervisor(svc)
	assertDelivery(pending, "delivered", "accepted")
	stop()
	if wakes, err := svc.store.PendingPluginDeliveryWakes(); err != nil || len(wakes) != 0 {
		t.Fatalf("reoffered acknowledged or disabled effects: wakes=%v err=%v", wakes, err)
	}
	select {
	case extra := <-seen:
		t.Fatalf("extra wake %+v", extra)
	default:
	}
}
