package tasksnode

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestWorkspaceWebhook(t *testing.T) {
	host, svc, store := newPluginChannelTestHost(t, nil)
	svc.profileDir = t.TempDir()
	defer svc.Close()
	src, err := store.SaveProjectSource(assistant.ProjectSource{Kind: assistant.SourceKindWebhook, Target: "checkout", SubscriptionContact: assistant.LeadDefaultGroup, Enabled: true}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.syncReceiver(); err != nil {
		t.Fatal(err)
	}
	addr := svc.webhookURL(src)
	if addr == "" {
		t.Fatal("no listener")
	}
	client := &http.Client{Timeout: 5 * time.Second}
	post := func(body string) uint64 {
		t.Helper()
		resp, err := client.Post(addr, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(strings.ReplaceAll(err.Error(), addr, "<webhook>"))
		}
		defer resp.Body.Close()
		if !resp.Close {
			t.Fatal("webhook connection can survive a listener restart")
		}
		var receipt struct {
			ID uint64 `json:"triage_id"`
		}
		if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&receipt) != nil || receipt.ID == 0 {
			t.Fatalf("bad receipt %d", resp.StatusCode)
		}
		return receipt.ID
	}
	const event = `{"event_id":"evt1","external_id":"id1","title":"Cart"}`
	id := post(event)
	if post(event) != id {
		t.Fatal("duplicate")
	}
	if _, cards, err := store.PromoteToProjects(src.Project, id, host.LocalNodeID(), []protocol.ProjectID{{2}, {3}}, "self", "user", "", 0); err != nil || len(cards) != 2 {
		t.Fatalf("split: %v", err)
	}
	id = post(`{"event_id":"evt2","external_id":"id2","title":"Archive"}`)
	if _, err := store.DismissTriageItem(src.Project, id); err != nil {
		t.Fatal(err)
	}
	src.Enabled = false
	src, err = store.SaveProjectSource(src, src.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.syncReceiver(); err != nil || svc.webhooks.server != nil {
		t.Fatalf("pause: %v", err)
	}
	src.Enabled = true
	src, err = store.SaveProjectSource(src, src.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.syncReceiver(); err != nil || svc.webhookURL(src) != addr {
		t.Fatalf("resume: %v", err)
	}
	if post(event) == 0 {
		t.Fatal("missing receipt after resume")
	}
	if items, err := store.ListTriageItems(src.Project, true); err != nil || len(items) != 2 {
		t.Fatalf("history %d %v", len(items), err)
	}
}
