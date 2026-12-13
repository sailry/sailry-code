package contacts

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const first = "0a415537-b569-4609-82aa-9bd0153b75b9"
const second = "0a415537-b569-4609-82aa-9bd0153b75b0"
const third = "0a415537-b569-4609-82aa-9bd0153b75b1"

type client struct {
	calls, checks int
	result        obj
}

func (c *client) Command(context.Context, obj) (obj, error) {
	c.calls++
	return nil, &wire.CommandError{Request: "prepared", Fault: protocol.Fault{Code: "outcome_unknown"}}
}
func (c *client) Watch(context.Context, obj, func(obj)) error { panic("unexpected watch") }
func (c *client) Resolve(_ context.Context, key string) (obj, error) {
	if key != "prepared" {
		panic("wrong request")
	}
	c.checks++
	return c.result, nil
}

func decoded(t *testing.T, v *View) obj {
	t.Helper()
	cmd := v.command()
	if cmd == nil {
		t.Fatal("command rejected")
	}
	if err := json.Unmarshal([]byte(wire.Encode(cmd)), &protocol.Command{}); err != nil {
		t.Fatalf("%v: %s", err, wire.Encode(cmd))
	}
	return child(cmd, "data")
}

func TestRoleEditor(t *testing.T) {
	initial := obj{"id": first, "revision": json.Number("9007199254740993"), "key": "architect", "name": "Tech", "read_only": true, "skills": []string{"a"}, "tools": []obj{}, "appearance": obj{"icon": "bot-ghost-pink", "color": "blue"}}
	bots := []inbox.Bot{{ID: "role:" + first, Name: "Tech", Profile: initial}}
	v := New(t.Context(), &client{}, obj{"bot": "role:" + first, "bots": bots}, nil, nil)
	defer v.Close()
	v.name = " Architect "
	v.icon = icons[2]
	data := decoded(t, v)
	role := child(data, "role")
	if data["expected_revision"] != int64(9007199254740993) || role["read_only"] != true || role["name"] != "Architect" || role["key"] != "architect" || role["tools"] == nil || role["skills"] == nil {
		t.Fatalf("lost fields: %v", role)
	}
	if child(initial, "appearance")["icon"] == v.icon || initial["name"] != "Tech" {
		t.Fatal("edited source snapshot")
	}
	v.confirm = true
	if decoded(t, v)["role"] != first {
		t.Fatal("wrong removal target")
	}
	if !v.valid(obj{"kind": "roles", "data": []obj{}}) || v.valid(obj{"kind": "roles", "data": []obj{initial}}) {
		t.Fatal("unverified removal")
	}
}

func TestTeamMembershipAndOverrides(t *testing.T) {
	model := obj{"provider": first, "model": "demo"}
	initial := obj{"id": third, "revision": 5, "name": "Group", "key": "group", "members": []any{first, second}, "lead": first, "member_models": obj{first: model, second: model}}
	bots := []inbox.Bot{{ID: "role:" + first}, {ID: "role:" + second}, {ID: "team:" + third, Group: true, Profile: initial}}
	v := New(t.Context(), &client{}, obj{"bot": "team:" + third, "bots": bots}, nil, nil)
	defer v.Close()
	v.toggle(first)
	if v.lead != second || v.overrides[first] != nil || child(initial, "member_models")[first] == nil {
		t.Fatal("coordinator not transferred, or modified stored model")
	}
	profile := child(decoded(t, v), "team")
	if profile["lead"] != second || child(profile, "member_models")[second] == nil {
		t.Fatal("lost lead or overrides")
	}
	v.toggle(second)
	if v.command() != nil {
		t.Fatal("accepted empty team")
	}
	v.confirm = true
	if decoded(t, v)["team"] != third {
		t.Fatal("wrong removal target")
	}
}

func TestDemoContact(t *testing.T) {
	scope := obj{"kind": "team", "bots": []inbox.Bot{{ID: "role:" + first, Name: "One"}, {ID: "role:" + second, Name: "Two"}}}
	var saved string
	scope["saved"] = func(id, name string) { saved = id }
	v := New(t.Context(), nil, scope, nil, func() {})
	defer v.Close()
	v.name = "Default"
	tt := ui.NewTester(func(c *ui.Context) { ui.Column(c).Fill().Children(func() { v.Draw(c) }) }, 380, 820)
	for _, label := range []string{"One", "Two", "Set lead", "Save"} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("%v: %v", err, tt.Texts())
		}
	}
	if saved != "team:"+v.id || !slices.Equal(scope["members"].([]string), []string{"role:" + first, "role:" + second}) {
		t.Fatal("missing group update")
	}
	profile := child(child(scope, "demo"), saved)
	if profile["lead"] != second || profile["key"] != "group-default" {
		t.Fatal("missing group configuration")
	}
}

func TestCheckDoesNotRetryWrite(t *testing.T) {
	c := &client{}
	callbacks := make(chan func(), 1)
	saved := false
	v := New(t.Context(), c, obj{"kind": "role"}, func(fn func()) { callbacks <- fn }, func() { saved = true })
	defer v.Close()
	v.name = "Test"
	if decoded(t, v)["expected_revision"] != int64(0) {
		t.Fatal("invalid new role revision")
	}
	c.result = obj{"kind": "role", "data": obj{"id": v.id, "revision": 1}}
	work := func() {
		v.save()
		v.save()
		select {
		case fn := <-callbacks:
			fn()
		case <-time.After(time.Second):
			t.Fatal("missing callback")
		}
	}
	work()
	if v.request == "" || saved {
		t.Fatal("missing pending result")
	}
	work()
	if !saved || c.calls != 1 || c.checks != 1 {
		t.Fatal("repeated mutation")
	}
}
