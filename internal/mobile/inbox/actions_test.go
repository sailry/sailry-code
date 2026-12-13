package inbox

import (
	"errors"
	"strconv"
	"testing"

	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestAdmissionLimitsAndUnknownResults(t *testing.T) {
	ch := Chat{ID: "chat", revision: 1}
	client := &script{}
	draft := Draft{}
	for i := range 9 {
		draft.Files = append(draft.Files, Attachment{Item: record{"id": strconv.Itoa(i)}})
	}
	if err := Submit(t.Context(), client, ch, draft); err == nil || len(client.commands) != 0 {
		t.Fatal("ninth attachment reached the host")
	}
	draft.Files = draft.Files[:8]
	client.reply = record{"kind": "queued_turn", "data": record{"id": "turn", "session": "chat", "revision": 2}}
	if err := Submit(t.Context(), client, ch, draft); err != nil || len(client.commands) != 1 {
		t.Fatal("a valid eight-attachment submission was rejected")
	}
	client.fail = &wire.CommandError{Fault: protocol.Fault{Code: "outcome_unknown"}, Released: true, Request: "original"}
	if err := Submit(t.Context(), client, ch, draft); !errors.Is(err, client.fail) || client.lookup != "" || len(client.commands) != 2 {
		t.Fatal("released unknown result was retried or lost")
	}
	client.fail = nil
	client.reply = record{"kind": "queued_turn", "data": record{"id": "turn", "session": "other", "revision": 3}}
	if err := Submit(t.Context(), client, ch, draft); !errors.Is(err, ErrMissingReceipt) || len(client.commands) != 3 {
		t.Fatal("mismatched receipt did not require verification")
	}
	if _, err := Check(t.Context(), client, ch, "lookup"); !errors.Is(err, ErrMissingReceipt) || client.lookup != "lookup" || len(client.commands) != 3 {
		t.Fatal("querying a mismatched receipt must not submit another message")
	}
}

func TestMentionMatchesWholeSelectedName(t *testing.T) {
	b := Bot{ID: "role:1", Name: "Alex", revision: 1}
	for text, want := range map[string]bool{
		"@Alex": true, "hello @Alex!": true, "@Alexis @Alex next": true,
		"@Alexis": false, "contact@Alex": false, "@Alex_2": false, "deleted": false,
	} {
		_, err := (Draft{Text: text, Mentions: []Bot{b}}).input()
		if (err == nil) != want {
			t.Errorf("mention %q valid = %v, want %v", text, err == nil, want)
		}
	}
}
