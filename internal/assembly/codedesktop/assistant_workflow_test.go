package codedesktop_test

import (
	"encoding/json"
	"testing"

	"github.com/egoist/mygo/ui"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func awaitAssistantTaskControl(w *support.Window, column func() ui.Rect, role ui.Role, label string) ui.AccessInfo {
	w.T.Helper()
	var control ui.AccessInfo
	w.Await("no enabled task control "+label, func() bool {
		entry, shown := assistantColumnControl(w, column(), role, label)
		stable := entry.Bounds == control.Bounds
		control = entry
		return shown && stable && !entry.ReadOnly && !entry.Disabled
	})
	return control
}

var assistantTaskCatalog = i18n.New(assistant.Locales)

func assistantTaskLabel(key string) string {
	return assistantTaskCatalog.In("en", "assistant_task_"+key)
}

func fillAssistantTaskField(w *support.Window, form func() ui.Rect, label, value string) {
	w.T.Helper()
	awaitAssistantTaskControl(w, form, ui.RoleTextField, label)
	for range len(w.Tester.AccessAll()) + 1 {
		field, shown := assistantColumnControl(w, form(), ui.RoleTextField, label)
		if shown && field.Focused && field.Focusable && !field.ReadOnly && !field.Disabled {
			w.Tester.Type(value)
			break
		}
		w.Tester.Key(0, ui.KeyTab)
		w.Tester.Frame()
	}
	if field, shown := assistantColumnControl(w, form(), ui.RoleTextField, label); !shown || !field.Focused {
		w.T.Fatalf("Tab did not focus task field %s", label)
	}
	w.Await("task form did not retain "+label, func() bool {
		entry, shown := assistantColumnControl(w, form(), ui.RoleTextField, label)
		return shown && entry.Value == value
	})
}

func clickAssistantTaskFormButton(w *support.Window, form func() ui.Rect, label string) {
	w.T.Helper()
	w.Click(awaitAssistantTaskControl(w, form, ui.RoleButton, label))
}

func assistantTaskFixtureRole(t *testing.T, owner *node.Node, name string) protocol.RoleID {
	t.Helper()
	config := nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	role := protocol.NewRoleID()
	nodetest.Command(t, owner, nodetest.DecodeCommand(t, "put_role", map[string]any{
		"expected_revision": 0,
		"role": map[string]any{
			"id": role, "key": "package-reviewer", "name": name, "revision": 0, "read_only": true,
			"description": "", "skills": []string{},
			"instructions": "Review the package in the selected project.",
			"model":        map[string]any{"provider": config.Provider, "model": config.Model},
		},
	}))
	return role
}

func callDesktopBoard[T any](t *testing.T, w *support.Window, action string, project protocol.ProjectID, payload any) T {
	t.Helper()
	var input json.RawMessage
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		input = raw
	} else {
		input = json.RawMessage(`{}`)
	}
	out := w.Do(protocol.Command{
		Kind: nativeprotocol.CallNativeModule,
		Data: &nativeprotocol.NativeModuleCall{
			Module:    "assistant",
			Scope:     nativeprotocol.NativeModuleScopeProfile,
			ProjectID: project,
			Action:    action,
			Input:     input,
		},
	})
	var res nativeprotocol.NativeModuleResult
	switch v := out.Data.(type) {
	case *nativeprotocol.NativeModuleResult:
		res = *v
	case nativeprotocol.NativeModuleResult:
		res = v
	default:
		t.Fatalf("unexpected %s output %T", action, out.Data)
	}
	var decoded T
	if len(res.Output) > 0 {
		if err := json.Unmarshal(res.Output, &decoded); err != nil {
			t.Fatalf("decode %s output %s: %v", action, res.Output, err)
		}
	}
	return decoded
}
