package inbox

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const directRequest = `{"version":1,"id":"public-id","command":{"data":{"id":"private"}}}`

type directClient struct {
	script
	steps      []string
	prepareErr error
	resolveErr error
}

func (c *directClient) Prepare(_ context.Context, cmd record) (string, error) {
	c.steps = append(c.steps, wire.String(cmd, "kind"))
	return directRequest, c.prepareErr
}

func (c *directClient) Execute(_ context.Context, request string) (record, error) {
	c.steps = append(c.steps, "execute:"+request)
	return c.reply, c.fail
}

func (c *directClient) Resolve(_ context.Context, request string) (record, error) {
	c.steps = append(c.steps, "resolve:"+request)
	return c.reply, c.resolveErr
}

func (c *directClient) onID(id string) {
	c.steps = append(c.steps, "id:"+id)
}

func TestSubmitTurnWithIDBeforeExecute(t *testing.T) {
	chat := Chat{ID: "chat", revision: 1, status: "running"}
	draft := Draft{
		Text:     "@Alex review",
		Mentions: []Bot{{ID: "role:x", Name: "Alex", revision: 1}},
		Files:    []Attachment{{Item: record{"id": "attachment"}}},
	}
	c := &directClient{}
	c.reply = record{"kind": "queued_turn", "data": record{"session": "chat", "id": "turn", "revision": 2}}
	got, err := SubmitTurnWithID(t.Context(), c, chat, draft, c.onID)
	if err != nil || got.ReceiptTurn() != "turn" || len(c.commands) != 0 || !slices.Equal(c.steps, []string{"queue_turn", "id:public-id", "execute:" + directRequest}) {
		t.Fatal("expected only the public request ID before a single execution")
	}

	c.steps = nil
	if _, err := SubmitTurnWithID(t.Context(), &c.script, chat, draft, c.onID); err != nil || len(c.commands) != 1 || len(c.steps) != 0 {
		t.Fatal("command-only clients should submit without reporting an ID")
	}
}

func TestSubmitTurnWithIDUnknownOutcome(t *testing.T) {
	chat := Chat{ID: "chat", revision: 1}
	draft := Draft{Text: "same"}
	c := &directClient{}
	unknown := &wire.CommandError{Fault: protocol.Fault{Code: "outcome_unknown"}, Request: directRequest}
	c.fail = unknown
	c.resolveErr = context.DeadlineExceeded
	_, err := SubmitTurnWithID(t.Context(), c, chat, draft, c.onID)
	want := []string{"submit_turn", "id:public-id", "execute:" + directRequest, "resolve:" + directRequest}
	if !errors.Is(err, unknown) || !slices.Equal(c.steps, want) || len(c.commands) != 0 {
		t.Fatal("failed lookup should retain the full original request without resubmission")
	}

	unknown.Released = true
	c.steps = nil
	_, err = SubmitTurnWithID(t.Context(), c, chat, draft, c.onID)
	if !errors.Is(err, unknown) || !slices.Equal(c.steps, want[:3]) || len(c.commands) != 0 {
		t.Fatal("released request should not be looked up or retried")
	}

	c.steps = nil
	c.prepareErr = context.Canceled
	_, err = SubmitTurnWithID(t.Context(), c, chat, draft, c.onID)
	if !errors.Is(err, context.Canceled) || !slices.Equal(c.steps, want[:1]) || len(c.commands) != 0 {
		t.Fatal("failed preparation should not publish an ID or execute")
	}
}
