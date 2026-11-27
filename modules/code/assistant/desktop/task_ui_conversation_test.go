package desktop

import (
	"testing"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestTaskConversationBackReturnsFocusToTrigger(t *testing.T) {
	d := &taskDetailUI{item: 1, focused: true, summary: "draft", edit: taskForm{Title: "kept"}}
	d.openView(taskViewSource, taskTriggerSource)
	if d.view != taskViewSource || d.back != taskTriggerSource || d.backFocus {
		t.Fatalf("open = view %d back %q focus %v", d.view, d.back, d.backFocus)
	}
	if d.takeBackFocus(taskTriggerSource) {
		t.Fatal("the trigger took the focus while the conversation was open")
	}
	// The side column switches to the other conversation; Back then returns
	// to the control that opened that one.
	d.openView(taskViewExecution, taskTriggerExecution)
	d.closeView()
	if d.view != taskViewNone || !d.backFocus {
		t.Fatalf("back = view %d focus %v", d.view, d.backFocus)
	}
	if d.takeBackFocus(taskTriggerSource) || d.takeBackFocus(taskTriggerReply) {
		t.Fatal("another control took the focus back")
	}
	if !d.takeBackFocus(taskTriggerExecution) {
		t.Fatal("the opening control did not get the focus back")
	}
	if d.backFocus || d.back != "" || d.takeBackFocus(taskTriggerExecution) {
		t.Fatal("the focus was returned more than once")
	}
	if d.summary != "draft" || d.edit.Title != "kept" || !d.focused {
		t.Fatalf("Back changed the details' drafts: %+v", d)
	}
	// Back with nothing open does not move the focus.
	d.closeView()
	if d.backFocus {
		t.Fatal("Back without an open conversation asked for the focus")
	}
}

func TestTaskConversationOpenedOutsideFallsBackToDetails(t *testing.T) {
	d := &taskDetailUI{item: 1}
	d.openView(taskViewExecution, taskTriggerReply)
	d.openView(taskViewExecution, "") // a board shortcut replaces the trigger
	d.closeView()
	for _, key := range []string{taskTriggerReply, taskTriggerSource, taskTriggerExecution, taskTriggerLinked} {
		if d.takeBackFocus(key) {
			t.Fatalf("%s took the focus of a conversation opened from the board", key)
		}
	}
	if !d.backFocus {
		t.Fatal("the details' fallback focus was dropped")
	}
}

func TestTaskConversationHeadNamesRealConversation(t *testing.T) {
	source, execution := protocol.SessionID{1}, protocol.SessionID{2}
	facts := taskPaneFacts{SourceSession: source, SourceName: "Release discussion", ExecutionName: "Review migrations"}
	run := boardTask{facts: facts, item: service.Item{ID: 1, Assignment: execution}, session: execution}
	if got := taskConversationName(run, taskViewExecution, "Execution"); got != "Review migrations" {
		t.Fatalf("execution head = %q", got)
	}
	if got := taskConversationName(run, taskViewSource, "Source discussion"); got != "Release discussion" {
		t.Fatalf("source head = %q", got)
	}
	legacy := boardTask{facts: facts, item: service.Item{ID: 2}, session: source}
	if got := taskConversationName(legacy, taskViewExecution, "Linked discussion"); got != "Release discussion" {
		t.Fatalf("linked head = %q", got)
	}
	untitled := boardTask{item: service.Item{ID: 3, Assignment: execution}, session: execution}
	if got := taskConversationName(untitled, taskViewExecution, "Execution"); got != "Execution" {
		t.Fatalf("untitled head = %q", got)
	}
}
