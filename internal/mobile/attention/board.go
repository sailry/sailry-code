// Package attention displays host tasks and explicit conversation decisions.
package attention

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/mobile"
)

type obj = wire.Object

func at(o obj, k string) obj     { return mobile.ObjectAt(o, k) }
func str(o obj, k string) string { return wire.String(o, k) }
func num(o obj, k string) int64 {
	n, _ := wire.Integer(o[k])
	return n
}
func command(kind string, data any) obj { return obj{"kind": kind, "data": data} }
func module(action string, in obj, read bool) obj {
	return command("call_native_module", obj{"module": "tasks", "scope": "profile", "action": action, "read_only": read, "input": in})
}
func output(reply obj) obj {
	if reply["kind"] != "native_module_result" {
		return nil
	}
	return at(at(reply, "data"), "output")
}

var errInvalid = errors.New("invalid task response")

// Reassemble the authorized mobile summary. Only read operations can be
// restarted on a cursor conflict. Writes always keep their request identity.
func readBoard(ctx context.Context, c wire.Client, scope obj) ([]obj, error) {
	var buf bytes.Buffer
	var total, chunkSize, restarts int
	var snapshot string
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		input := obj{"summary_only": true}
		if snapshot != "" {
			input["snapshot"], input["offset"] = snapshot, buf.Len()
		}
		reply, err := c.Command(ctx, module("command_center_list", input, true))
		if err != nil {
			var fail *wire.CommandError
			if snapshot != "" && errors.As(err, &fail) && fail.Fault.Code == "revision_conflict" && restarts < 3 {
				restarts++
				snapshot = ""
				buf.Reset()
				continue
			}
			return nil, err
		}
		page := output(reply)
		if snapshot == "" && page["snapshot"] == nil && page["chunk"] == nil {
			return boardItems(page, scope)
		}
		id := str(page, "snapshot")
		size := num(page, "total")
		if len(id) != 64 || size <= int64(buf.Len()) || size > 32<<20 || num(page, "offset") != int64(buf.Len()) || (snapshot != "" && (id != snapshot || size != int64(total))) {
			return nil, errInvalid
		}
		part, err := base64.StdEncoding.DecodeString(str(page, "chunk"))
		if err != nil || len(part) == 0 {
			return nil, errInvalid
		}
		if snapshot == "" {
			total, chunkSize, snapshot = int(size), len(part), id
		}
		if len(part) != min(chunkSize, total-buf.Len()) {
			return nil, errInvalid
		}
		buf.Write(part)
		if buf.Len() == total {
			digest := sha256.Sum256(buf.Bytes())
			if hex.EncodeToString(digest[:]) != id || !json.Valid(buf.Bytes()) {
				return nil, errInvalid
			}
			var doc obj
			d := json.NewDecoder(&buf)
			d.UseNumber()
			if err := d.Decode(&doc); err != nil {
				return nil, err
			}
			return boardItems(doc, scope)
		}
	}
}

func boardItems(page, scope obj) ([]obj, error) {
	switch page["items"].(type) {
	case []any, []obj:
	default:
		return nil, errInvalid
	}
	var rows []obj
	for _, item := range wire.Objects(page, "items") {
		if id := str(scope, "session"); id != "" && item["session"] != id && item["assignment"] != id {
			continue
		}
		if id := str(scope, "project"); id != "" && item["project"] != id {
			continue
		}
		if id := str(scope, "bot"); id != "" && item["owner"] != id && item["source_group"] != id {
			continue
		}
		if num(item, "id") > 0 && num(item, "revision") > 0 {
			rows = append(rows, item)
		}
	}
	slices.SortStableFunc(rows, func(a, b obj) int { return priority(a) - priority(b) })
	return rows, nil
}
func priority(o obj) int {
	if str(o, "needs_input") != "" || str(o, "pending_delivery") != "" || o["status"] == "in_review" || o["status"] == "failed" {
		return 0
	}
	switch o["status"] {
	case "done", "cancelled":
		return 2
	}
	return 1
}

func readReport(ctx context.Context, c wire.Client, id int64) (obj, error) {
	return fetchReport(ctx, c, obj{"item": id, "include_question": true})
}

func readLinkedReport(ctx context.Context, c wire.Client, session string) (obj, error) {
	return fetchReport(ctx, c, obj{"session": session})
}

func fetchReport(ctx context.Context, c wire.Client, key obj) (obj, error) {
	reply, err := c.Command(ctx, module("task_report", key, true))
	if err != nil {
		return nil, err
	}
	report := output(reply)
	if num(report, "id") < 1 || num(report, "revision") < 1 || key["item"] != nil && num(report, "id") != num(key, "item") || key["session"] != nil && str(report, "session") != str(key, "session") {
		return nil, errInvalid
	}
	return report, nil
}

// Legacy hosts only expose a 240-rune preview. Never ask the user to
// answer a possibly truncated prompt or one from a different revision.
func taskQuestion(item, report obj) obj {
	if str(report, "needs_input") != "" {
		return report
	}
	if prompt := str(item, "needs_input"); prompt != "" && len([]rune(prompt)) < 240 && num(item, "revision") == num(report, "revision") {
		return item
	}
	return nil
}

// A list item is only a preview. Never infer review permissions or check
// success from an older revision of that item.
func allowed(item, report obj, action string) bool {
	if report["read_only"] == true || num(report, "id") <= 0 || num(item, "id") != num(report, "id") || num(report, "revision") <= 0 {
		return false
	}
	status := str(report, "status")
	check := at(report, "acceptance")
	state := str(check, "state")
	switch action {
	case "card_cancel":
		return status == "todo" || status == "in_progress" || status == "failed" || status == "in_review"
	case "card_answer":
		return (status == "in_progress" || status == "todo" || status == "failed") && taskQuestion(item, report) != nil && str(report, "session") != ""
	case "card_recheck":
		return status == "in_review" && check["can_recheck"] == true && (state == "pending" || state == "blocked" || state == "failed")
	}
	if report["needs_owner_review"] != true {
		return false
	}
	if status == "done" && strings.TrimSpace(str(report, "pending_delivery")) != "" {
		return action == "card_accept" || action == "card_dismiss_late_delivery"
	}
	if status != "in_review" || (state != "" && state != "passed") {
		return false
	}
	switch report["owner_action"] {
	case "merge":
		return action == "task_merge_worktree" || action == "card_return"
	case "confirm":
		return action == "card_accept" || action == "card_return"
	}
	return false
}

func taskCommand(item, report obj, action, text string) (obj, error) {
	if !allowed(item, report, action) {
		return nil, errInvalid
	}
	input := obj{"item": num(report, "id"), "revision": num(report, "revision")}
	text = strings.TrimSpace(text)
	switch action {
	case "card_return":
		if text == "" {
			return nil, errInvalid
		}
		input["note"] = text
	case "card_answer":
		if text == "" || len(text) > 4096 {
			return nil, errInvalid
		}
		input["answer"] = text
	}
	return module(action, input, false), nil
}

func validReply(cmd, reply obj) bool {
	data := at(cmd, "data")
	result := at(reply, "data")
	switch cmd["kind"] {
	case "call_native_module":
		updated := output(reply)
		if data["action"] == "task_merge_worktree" {
			_, checked := updated["worktree_removed"].(bool)
			if updated["merged"] != true || !checked {
				return false
			}
			updated = at(updated, "item")
		}
		return num(updated, "id") == num(at(data, "input"), "item") && num(updated, "revision") >= num(at(data, "input"), "revision")
	case "resolve_approval":
		state := "approved"
		if data["decision"] == "deny" {
			state = "denied"
		}
		return result["state"] == state && reply["kind"] == "approval" && result["id"] == data["approval"] && result["session"] == data["session"]
	case "resolve_question":
		if at(data, "response")["kind"] == "start_coding" {
			if reply["kind"] != "plan_accepted" {
				return false
			}
			result = at(result, "question")
		} else if reply["kind"] != "question" {
			return false
		}
		state := "answered"
		switch at(data, "response")["kind"] {
		case "cancel":
			state = "cancelled"
		case "decline":
			state = "declined"
		}
		return at(result, "state")["kind"] == state && result["id"] == data["question"] && result["session"] == data["session"]
	case "guide_turn", "submit_turn":
		return reply["kind"] == "queued_turn" && str(result, "id") != "" && (cmd["kind"] == "guide_turn" || result["session"] == data["session"])
	}
	return false
}

func itemLabel(item obj) string { return "#T-" + strconv.FormatInt(num(item, "id"), 10) }
func taskTitle(item obj) string { return fmt.Sprintf("%s  %s", itemLabel(item), str(item, "title")) }
