package assistantnode

import (
	"context"
	"errors"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type recordedIM struct {
	sent    []assistant.SourceEffect
	outcome error
}

func (*recordedIM) Run(ctx context.Context, _ *imConnection) error { <-ctx.Done(); return ctx.Err() }
func (d *recordedIM) Send(_ context.Context, _ *imConnection, _ assistant.ProjectSource, e assistant.SourceEffect) (string, error) {
	d.sent = append(d.sent, e)
	return "provider-receipt", d.outcome
}

func TestBuiltinGroupChannelRoutesThroughSharedAdmissionAndOutbox(t *testing.T) {
	host, svc, store := newPluginChannelTestHost(t, nil)
	team := protocol.NewTeamID()
	host.teams = []protocol.TeamProfile{{ID: team, Name: "Engineering", Revision: 1}}
	const token = "example-bot-secret"
	src, err := store.SaveProjectSource(assistant.ProjectSource{
		Kind: assistant.SourceKindChannel, Driver: "slack", TargetRecipient: "team:" + team.String(),
		Target: "room", Enabled: true, AllowOwnerCommands: true, OwnerExternalID: "admin",
		Config: map[string]string{"bot_token": token, "app_token": "app-fixture"},
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	pub := src.PublicChannel()
	if len(pub.Config) != 0 || len(pub.ConfiguredSecrets) != 2 {
		t.Fatal("public source includes a credential or lost its configured fields")
	}
	pub.RetainChannelSecrets(src)
	if pub.Config["bot_token"] != token {
		t.Fatal("editing a group channel lost its credential")
	}
	r := &sourceSupervisor{svc: svc}
	message := imMessage{EventID: "event", MessageID: "message", ThreadID: "thread", ReplyTo: "message", SenderID: "admin", Text: "Please check"}
	if err := r.receiveIM(t.Context(), nil, src, src.Target, message); err != nil || len(host.turns) != 0 {
		t.Fatalf("unaddressed message triggered a turn: %v", err)
	}
	message.Mentioned = true
	for range 2 {
		if err := r.receiveIM(t.Context(), nil, src, src.Target, message); err != nil {
			t.Fatal(err)
		}
	}
	if len(host.turns) != 1 || host.turns[0].Message.ExternalSender.Channel != "Slack" || host.turns[0].Message.ThreadID != "thread" {
		t.Fatal("owner message did not reach its group once")
	}
	if _, err := (module{}).CallPackageSource(t.Context(), host, "slack", protocol.ProjectID{}, "claim", []byte(`{"source_id":"`+src.ID+`","claim_id":"external"}`)); err == nil {
		t.Fatal("an installed package accessed a built-in channel")
	}
	turn := protocol.TurnID{21}
	module{}.OnTurnCompleted(t.Context(), host, native.TurnCompletionEvent{Turn: turn, ReplyText: "Finished"})
	recorder := &recordedIM{outcome: errors.New("reply receipt lost")}
	w := &imWorker{ctx: t.Context(), driver: recorder, ready: true, conn: &imConnection{}}
	r.drainIM(w, src)
	r.drainIM(w, src)
	if len(recorder.sent) != 1 || recorder.sent[0].ThreadID != "thread" || recorder.sent[0].ReplyTo != "message" || recorder.sent[0].Summary != "Finished" {
		t.Fatal("delivery lost its route or an uncertain send was repeated")
	}
	for _, d := range assistant.ChannelDrivers {
		if imDriverFactories[d.ID] == nil {
			t.Fatalf("missing built-in driver for %s", d.ID)
		}
	}
}

func TestBuiltinChannelDeliversLinkedTaskEventsToOriginalMessage(t *testing.T) {
	project := protocol.ProjectID{2}
	host, svc, store := newPluginChannelTestHost(t, map[protocol.ProjectID]string{project: "Code"})
	src, err := store.SaveProjectSource(assistant.ProjectSource{Kind: assistant.SourceKindChannel, Driver: "feishu", Target: "oc_group", TargetRecipient: "team:" + protocol.NewTeamID().String(), Project: project, Enabled: true, Config: map[string]string{"app_id": "cli_example", "app_secret": "fixture"}, TwoWay: assistant.SourceTwoWay{CommentOnDelivered: true, CommentOnDone: true}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	in := assistant.SourceReport{SourceID: src.ID, EventID: "event", ExternalID: "ticket", Title: "Run checks", ThreadID: "thread", ReplyTo: "message"}
	r, err := store.IngestSourceReport(host.LocalNodeID(), src, in, false, host.Now().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	_, card, err := store.PromoteTriageItem(project, r.Triage, host.LocalNodeID(), "self", "user", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	card, err = store.Move(card.ID, card.Revision, assistant.InProgress)
	if err != nil {
		t.Fatal(err)
	}
	card, err = store.Deliver(card.ID, card.Revision, "Checks passed")
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Accept(card.ID, card.Revision, "Approved")
	if err != nil {
		t.Fatal(err)
	}
	out := &recordedIM{}
	worker := &imWorker{ctx: t.Context(), ready: true, driver: out, conn: &imConnection{}}
	runtime := &sourceSupervisor{svc: svc}
	runtime.drainIM(worker, src)
	if len(out.sent) != 2 || out.sent[0].Event != "delivered" || out.sent[1].Event != "accepted" {
		t.Fatalf("task updates: %+v", out.sent)
	}
	for _, e := range out.sent {
		if e.ThreadID != "thread" || e.ReplyTo != "message" {
			t.Fatal("task notification lost its original message")
		}
	}
}

func TestZeroConfigOpenGroupChannelAutoRoutesAndReplies(t *testing.T) {
	host, svc, store := newPluginChannelTestHost(t, nil)
	team := protocol.NewTeamID()
	host.teams = []protocol.TeamProfile{{ID: team, Name: "Dev", Revision: 1}}
	src, err := store.SaveProjectSource(assistant.ProjectSource{
		Kind:            assistant.SourceKindChannel,
		Driver:          "wecom",
		TargetRecipient: "team:" + team.String(),
		Enabled:         true,
		Config:          map[string]string{"bot_id": "aibot_1", "secret": "sec_1"},
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	conn := &imConnection{Driver: "wecom", Config: src.Config, Bindings: []assistant.ProjectSource{src}}
	if !conn.HasTarget("wr_chat_99") || !conn.HasTarget("u_direct_1") {
		t.Fatal("empty target binding should match any incoming chat")
	}
	r := &sourceSupervisor{svc: svc}
	if err := r.receiveIM(t.Context(), nil, src, "wr_chat_99", imMessage{
		EventID: "ev-1", MessageID: "msg-1", SenderID: "u_any", Name: "Lix", Text: "hello group", Mentioned: true,
	}); err != nil {
		t.Fatal(err)
	}
	if len(host.turns) != 1 || host.turns[0].Message.ExternalSender.Name != "Lix" || host.turns[0].Message.Text != "hello group" {
		t.Fatalf("expected open group channel turn, got %+v", host.turns)
	}
	turn := protocol.TurnID{21}
	module{}.OnTurnCompleted(t.Context(), host, native.TurnCompletionEvent{Turn: turn, ReplyText: "Group lead reply"})
	out := &recordedIM{}
	w := &imWorker{ctx: t.Context(), driver: out, ready: true, conn: conn}
	r.drainIM(w, src)
	if len(out.sent) != 1 || out.sent[0].Target != "wr_chat_99" || out.sent[0].Summary != "Group lead reply" {
		t.Fatalf("expected reply routed back to wr_chat_99, got %+v", out.sent)
	}
}
