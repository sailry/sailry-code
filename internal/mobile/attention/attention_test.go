package attention

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const sessionID = "0a415537-b569-4609-82aa-9bd0153b75b9"
const requestID = "0a415537-b569-4609-82aa-9bd0153b75b0"

type fake struct {
	replies  []obj
	commands []obj
	fault    error
	resolved string
}

func (f *fake) Command(_ context.Context, o obj) (obj, error) {
	f.commands = append(f.commands, o)
	if f.fault != nil {
		return nil, f.fault
	}
	if len(f.replies) == 0 {
		return nil, errors.New("unexpected request")
	}
	reply := f.replies[0]
	f.replies = f.replies[1:]
	return reply, nil
}
func (f *fake) Resolve(_ context.Context, key string) (obj, error) {
	f.resolved = key
	return f.replies[0], nil
}
func (f *fake) Watch(ctx context.Context, _ obj, _ func(obj)) error { <-ctx.Done(); return ctx.Err() }

func checkCommand(t *testing.T, o obj) {
	t.Helper()
	if o == nil {
		t.Fatal("nil command")
	}
	if err := json.Unmarshal([]byte(wire.Encode(o)), &protocol.Command{}); err != nil {
		t.Fatalf("%s: %v", wire.Encode(o), err)
	}
}

func TestReadBoard(t *testing.T) {
	blob := []byte(`{"items":[{"id":9,"revision":1,"owner":"role:b"},{"id":6,"revision":9007199254740993,"owner":"role:a","session":"x"},{"id":3,"revision":2,"owner":"role:a","needs_input":"answer","assignment":"x"}]}`)
	digest := sha256.Sum256(blob)
	id := hex.EncodeToString(digest[:])
	var chunks []obj
	for chunk := range slices.Chunk(blob, 32) {
		chunks = append(chunks, command("native_module_result", obj{"output": obj{"snapshot": id, "offset": len(chunks) * 32, "total": len(blob), "chunk": base64.StdEncoding.EncodeToString(chunk)}}))
	}
	client := &fake{replies: chunks}
	rows, err := readBoard(t.Context(), client, obj{"bot": "role:a", "session": "x"})
	if err != nil || len(rows) != 2 || num(rows[0], "id") != 3 || num(rows[1], "revision") != 9007199254740993 {
		t.Fatalf("%#v %v", rows, err)
	}
	for i, cmd := range client.commands {
		checkCommand(t, cmd)
		if num(at(at(cmd, "data"), "input"), "offset") != int64(i*32) {
			t.Fatal("invalid offset")
		}
	}
	at(at(chunks[0], "data"), "output")["chunk"] = base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", 32)))
	if _, err := readBoard(t.Context(), &fake{replies: chunks}, obj{}); err == nil {
		t.Fatal("accepted corrupt packet")
	}
}

func TestActionGates(t *testing.T) {
	item := obj{"id": 1, "revision": 2, "needs_input": "answer"}
	report := obj{"id": 1, "revision": 1, "status": "in_progress", "session": "x"}
	if allowed(item, report, "card_answer") {
		t.Fatal("allowed stale answer")
	}
	report["revision"] = 2
	for _, s := range []string{" ", strings.Repeat("x", 4097)} {
		if _, err := taskCommand(item, report, "card_answer", s); err == nil {
			t.Fatal("accepted invalid answer")
		}
	}
	cmd, err := taskCommand(item, report, "card_answer", "ok")
	if err != nil {
		t.Fatal(err)
	}
	checkCommand(t, cmd)
	report["status"] = "in_review"
	report["owner_action"] = "merge"
	if allowed(item, report, "task_merge_worktree") {
		t.Fatal("missing review permission")
	}
	report["needs_owner_review"] = true
	report["acceptance"] = obj{"state": "failed", "can_recheck": true}
	if allowed(item, report, "task_merge_worktree") || !allowed(item, report, "card_recheck") {
		t.Fatal("ignored failed checks")
	}
	report["acceptance"] = obj{"state": "passed"}
	if allowed(item, report, "card_accept") {
		t.Fatal("merge cannot be bypassed")
	}
	cmd, _ = taskCommand(item, report, "task_merge_worktree", "")
	checkCommand(t, cmd)
	result := obj{"item": item, "merged": true, "worktree_removed": false}
	reply := command("native_module_result", obj{"output": result})
	if !validReply(cmd, reply) {
		t.Fatal("missing merge confirmation")
	}
	result["merged"] = false
	if validReply(cmd, reply) {
		t.Fatal("accepted unmerged item")
	}
}

func TestSessionScopedPrompts(t *testing.T) {
	source := obj{"entry": "e", "index": 0}
	a := obj{"session": sessionID, "state": "pending", "id": requestID, "auto_at_ms": int64(1800000000123)}
	question := obj{"session": sessionID, "state": obj{"kind": "pending"}, "id": sessionID}
	spec := obj{"prompt": "why", "input": obj{"kind": "text", "max_bytes": 3}}
	entry := obj{"id": "e", "parts": []obj{command("tool_call", obj{"summary": obj{"question": spec}})}}
	page := obj{"session": sessionID, "entries": []obj{entry}, "runs": []obj{{"kind": "task", "turn": requestID, "status": "running"}}}
	approval := obj{"name": "shell", "approval": a, "source": source, "approval_view": obj{"description": obj{"label": "ls"}}, "detail": obj{"arguments": obj{"secret": "private"}}}
	view := obj{"connected": true, "snapshot": obj{"page": page}, "calls": []obj{approval, approval, {"question": question, "source": obj{"entry": "e", "index": 0}}, {"approval": obj{"session": "elsewhere", "state": "pending", "id": "other"}}}}
	p, sources := inspect(view, sessionID)
	if len(p.requests) != 2 || p.turn != requestID || len(sources) != 1 || str(sources[0], "entry") != "e" {
		t.Fatalf("%#v %#v", p, sources)
	}
	if p.requests[0].autoAtMs != 1800000000123 || p.requests[1].autoAtMs != 0 {
		t.Fatal("host deadlines leaked across interactions")
	}
	if strings.Contains(wire.Encode(p.requests[0].spec), "private") || p.requests[0].build("approve", nil, 1) != nil {
		t.Fatal("unsafe approval")
	}
	checkCommand(t, p.requests[0].build("deny", nil, 1))
	approval["detail_state"] = obj{"kind": "ready"}
	p, _ = inspect(view, sessionID)
	checkCommand(t, p.requests[0].build("approve", nil, 1))
	d := &draft{}
	d.text = "long"
	if p.requests[1].build("answer", d, 1) != nil {
		t.Fatal("ignored max bytes")
	}
	d.text = "yes"
	checkCommand(t, p.requests[1].build("answer", d, 1))
	if p, _ := inspect(view, "other"); p.live {
		t.Fatal("cross-session action")
	}
	view["connected"] = false
	if p, _ := inspect(view, sessionID); p.live {
		t.Fatal("disconnected")
	}
}

func TestQuestionForms(t *testing.T) {
	input := obj{"kind": "choice", "options": []string{"A", "B", "C"}, "multiple": true}
	r := request{id: requestID, session: sessionID, spec: obj{"input": input}}
	d := &draft{}
	d.toggle(2, true)
	d.toggle(0, true)
	if !slices.Equal(d.selected, []int{0, 2}) {
		t.Fatal("choice order")
	}
	checkCommand(t, r.build("answer", d, 0))
	input["kind"] = "form"
	input["fields"] = []obj{{"name": "size", "required": true, "input": obj{"kind": "number", "integer": true, "maximum": 5}}, {"name": "go", "required": true, "input": obj{"kind": "boolean"}}}
	d.get("size").text = "6"
	if r.build("answer", d, 0) != nil {
		t.Fatal("exceeded maximum")
	}
	d.get("size").text = "4"
	checkCommand(t, r.build("answer", d, 0))
	input["kind"] = "url"
	input["url"] = "https://example.org"
	checkCommand(t, r.build("opened", nil, 0))
	for _, s := range []string{"javascript:alert(1)", "http://example.org", "https://user@evil.example"} {
		if safeLink(s) {
			t.Fatal(s)
		}
	}
	input["kind"] = "plan"
	d.text = "change this"
	checkCommand(t, r.build("start_coding", d, 7))
	r.completed = true
	checkCommand(t, r.build("answer", d, 7))
}

func TestUncertainGuidance(t *testing.T) {
	c := &fake{fault: &wire.CommandError{Request: "first", Fault: protocol.Fault{Code: "outcome_unknown"}}, replies: []obj{command("queued_turn", obj{"id": requestID, "session": sessionID})}}
	callbacks := make(chan func(), 1)
	v := &View{client: c, ctx: t.Context(), scope: obj{"session": sessionID, "revision": 4}, live: pending{live: true, turn: requestID}, guide: "text", post: func(fn func()) { callbacks <- fn }}
	run := func() {
		select {
		case fn := <-callbacks:
			fn()
		case <-time.After(2 * time.Second):
			t.Fatal("missing callback")
		}
	}
	v.guideTurn()
	v.guideTurn()
	run()
	checkCommand(t, c.commands[0])
	if !v.blocked() || v.uncertain == nil {
		t.Fatal("uncertain operation not retained")
	}
	v.send(*v.uncertain)
	run()
	if v.blocked() || len(c.commands) != 1 || c.resolved != "first" || v.guide != "" {
		t.Fatal("guidance replayed")
	}
}

func TestDemo(t *testing.T) {
	scope := obj{"demo": obj{}, "session": "0"}
	v := New(t.Context(), nil, scope, nil, func() {})
	defer v.Close()
	tester := ui.NewTester(func(c *ui.Context) { ui.Column(c).Fill().Children(func() { v.Draw(c) }) }, 390, 840)
	if err := tester.Click("Run tests"); err != nil {
		t.Fatalf("%v: %v", err, tester.Texts())
	}
	if err := tester.Click("Allow once"); err != nil {
		t.Fatalf("%v: %v", err, tester.Texts())
	}
	if len(v.live.requests) != 1 {
		t.Fatal("approval still pending")
	}
	v.item, v.report = v.rows[0], v.rows[0]
	v.act("card_accept")
	if v.confirm == "" || v.item["status"] == "done" {
		t.Fatal("missing confirmation")
	}
	v.act("card_accept")
	if v.item != nil || v.rows[0]["status"] != "done" {
		t.Fatal("not completed")
	}
	reopened := New(t.Context(), nil, scope, nil, func() {})
	defer reopened.Close()
	if len(reopened.live.requests) != 1 || reopened.rows[0]["status"] != "done" {
		t.Fatal("demo state not preserved")
	}
}

func TestQuestionDetailAndReviewInDarkMode(t *testing.T) {
	v := New(t.Context(), nil, obj{}, nil, func() {})
	defer v.Close()
	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(ui.DarkTheme())
		ui.Column(c).Fill().Children(func() { v.Draw(c) })
	}, 360, 720)
	for _, label := range []string{"Preview the new home screen", "Accept delivery", "Confirm: Accept delivery", "Prepare release notes", "English", "Reply"} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("%v: %v", err, tt.Texts())
		}
	}
	if v.rows[0]["status"] != "done" || str(v.rows[1], "needs_input") != "" {
		t.Fatal("demo board did not update")
	}
}

func TestFormControlsUseIndependentInputs(t *testing.T) {
	v := New(t.Context(), nil, obj{"session": "demo"}, nil, func() {})
	defer v.Close()
	spec := obj{"prompt": "Select options", "input": obj{"kind": "form", "fields": []obj{
		{"name": "alpha", "title": "Alpha", "input": obj{"kind": "boolean"}},
		{"name": "beta", "title": "Beta", "input": obj{"kind": "boolean"}},
	}}}
	v.live.requests = []request{{id: "q", session: "demo", spec: spec}}
	tt := ui.NewTester(func(c *ui.Context) { ui.Column(c).Fill().Children(func() { v.Draw(c) }) }, 390, 760)
	if err := tt.Click("Select options"); err != nil {
		t.Fatalf("%v: %v", err, tt.Texts())
	}
	if err := tt.Click("Yes"); err != nil {
		t.Fatalf("%v: %v", err, tt.Texts())
	}
	fields := v.drafts["q"].fields
	if len(fields["alpha"].selected) != 1 || len(fields["beta"].selected) != 0 {
		t.Fatal("shared checkbox state")
	}
}

func TestLegacyQuestionTruncation(t *testing.T) {
	item := obj{"id": 7, "revision": 5, "needs_input": strings.Repeat("x", 240)}
	report := obj{"id": 7, "revision": 5, "status": "in_progress", "session": sessionID}
	if allowed(item, report, "card_answer") {
		t.Fatal("accepted truncated question")
	}
	report["needs_input"] = strings.Repeat("x", 310)
	if !allowed(item, report, "card_answer") {
		t.Fatal("full question unavailable")
	}
	report["read_only"] = true
	if allowed(item, report, "card_answer") || allowed(item, report, "card_cancel") {
		t.Fatal("permitted write on read-only task")
	}
}
