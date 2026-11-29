package codedesktop_test

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"charm.land/fantasy"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/desktop"
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

// focusAssistantRow moves the keyboard focus to a list row of the main
// column by Tab, so its actions show as they do on hover.
func focusAssistantRow(w *support.Window, title string) {
	w.T.Helper()
	awaitAssistantTaskControl(w, func() ui.Rect { return assistantMain(w) }, ui.RoleButton, title)
	for range 200 {
		for _, e := range w.Tester.AccessAll() {
			if e.Focused && e.Role == ui.RoleButton && e.Name == title {
				return
			}
		}
		w.Tester.Key(0, ui.KeyTab)
		w.Tester.Frame()
	}
	w.T.Fatalf("Tab never reached the %q row", title)
}

// revealAssistantRowAction moves the keyboard focus by Tab through the main
// column's list rows until a row action labeled label shows, and returns it.
func revealAssistantRowAction(w *support.Window, label string) ui.AccessInfo {
	w.T.Helper()
	for range 200 {
		if entry, ok := assistantColumnControl(w, assistantMain(w), ui.RoleButton, label); ok && !entry.Disabled {
			return entry
		}
		w.Tester.Key(0, ui.KeyTab)
		w.Tester.Frame()
	}
	w.T.Fatalf("Tab never showed the row action %q", label)
	return ui.AccessInfo{}
}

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

func assistantTaskBoardPanel(w *support.Window, label string) func() ui.Rect {
	return func() ui.Rect {
		main, _ := assistantColumns(w)
		panel, _ := assistantColumnControl(w, main, ui.RoleGroup, label)
		return panel.Bounds
	}
}

func fillAssistantTaskField(w *support.Window, form func() ui.Rect, label, value string) {
	w.T.Helper()
	awaitAssistantTaskControl(w, form, ui.RoleTextField, label)
	// New task already focuses Title. Move between real editable controls
	// with Tab rather than resetting that focus with a coordinate click.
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

func chooseAssistantTaskFormOption(w *support.Window, form func() ui.Rect, label, value string) {
	w.T.Helper()
	picker := awaitAssistantTaskControl(w, form, ui.RoleMenuButton, label)
	clickAssistantProjectOption(w, picker, value)
}

func awaitAssistantSelectedTaskInLane(w *support.Window, item workitems.Item, stage string) {
	w.T.Helper()
	// Read the stage from the task, then check its actual lane on the board.
	// A modal hides the board's controls from keyboard and assistive input.
	w.Await("task dialog did not show the current stage "+stage, func() bool {
		return assistantColumnText(w, assistantTaskModal(w), stage)
	})
	dismissAssistantTask(w, item)
	awaitAssistantCardInLane(w, item, stage)
	w.Click(awaitAssistantItemAction(w, item, item.Title, false))
	awaitAssistantTaskDetails(w, item)
}

// Reject at the binding boundary so even a model requested for a turn that
// fails before streaming is counted.
func startAssistantManualWorkflowNode(t *testing.T, profile string) (*node.Node, *atomic.Int32) {
	t.Helper()
	var bindings atomic.Int32
	owner := nodetest.Start(t, profile, nil, node.Options{Assembly: codehost.Assembly(), Model: func(_ context.Context, b sdktest.Binding) (fantasy.LanguageModel, error) {
		bindings.Add(1)
		return nil, fmt.Errorf("unexpected model binding for session %s", b.Session)
	}})
	t.Cleanup(func() {
		if err := owner.Stop(context.Background()); err != nil {
			t.Error(err)
		}
		if got := bindings.Load(); got != 0 {
			t.Errorf("manual workflow requested %d model bindings", got)
		}
	})
	return owner, &bindings
}

func TestAssistantManualTaskWorkflowKeepsTaskSeparateFromConversation(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	owner, bindings := startAssistantManualWorkflowNode(t, profile)
	nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	w.Tester.SetSize(1760, 910)
	openAssistantSidebar(w, "Board")
	exerciseAssistantManualWorkflow(w, workitems.NewStore(profile), func() {
		state := nodetest.Snapshot(t, owner)
		if calls := bindings.Load(); len(state.Sessions) != 0 || len(state.Turns) != 0 || calls != 0 {
			t.Fatalf("manual workflow ran work: %d sessions, %d active turns, %d model bindings", len(state.Sessions), len(state.Turns), calls)
		}
	}, nil)
}

// The private screenshot overlay drives this same workflow against a temporary
// copy of the board-lanes fixture. Production tests have no capture dependency.
func exerciseAssistantManualWorkflow(w *support.Window, store *workitems.Store, assertNoExecution func(), capture func(string)) {
	t := w.T
	project := w.CreateProject("Release project", t.TempDir())
	other := w.CreateProject("Documentation project", t.TempDir())
	before, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	snap := func(name string) {
		if capture != nil {
			capture(name)
		}
	}

	const title, description, acceptance = "Verify packaging", "Check the installed application.", "Installation succeeds offline."
	newTask := assistantTaskLabel("new")
	// New task is the board header's + button, not a navigation row.
	newButton := awaitAssistantTaskControl(w, func() ui.Rect { return assistantHeader(w) }, ui.RoleButton, newTask)
	if _, inNav := assistantColumnControl(w, assistantSidebar(assistantMain(w)), ui.RoleButton, newTask); inNav {
		t.Fatal("New task is still in the navigation")
	}
	create := func() ui.Rect {
		dialog, _ := assistantColumnControl(w, w.Bounds(), ui.RoleDialog, newTask)
		return dialog.Bounds
	}
	w.Click(newButton)
	fillAssistantTaskField(w, create, assistantTaskLabel("title"), "Discard this task")
	fillAssistantTaskField(w, create, assistantTaskLabel("description"), "This draft must not be saved.")
	chooseAssistantTaskFormOption(w, create, "Project", other.Name)
	clickAssistantTaskFormButton(w, create, assistantTaskCatalog.In("en", "assistant_group_cancel"))
	w.Await("Cancel did not close New task and return to the board", func() bool {
		main, _ := assistantColumns(w)
		return create().W == 0 && assistantTaskModal(w).W == 0 && assistantBoardVisible(w, main)
	})
	if items, err := store.List(); err != nil || !slices.Equal(items, before) {
		t.Fatalf("cancelling New task changed the saved tasks: %+v (%v)", items, err)
	}
	assertNoExecution()

	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantHeader(w) }, ui.RoleButton, newTask))
	for _, key := range []string{"title", "description", "acceptance"} {
		label := assistantTaskLabel(key)
		if field := awaitAssistantTaskControl(w, create, ui.RoleTextField, label); field.Value != "" {
			t.Fatalf("reopening New task retained the cancelled %s: %q", label, field.Value)
		}
	}
	picker := awaitAssistantTaskControl(w, create, ui.RoleMenuButton, "Project")
	if picker.Value != "No project" && !assistantColumnText(w, picker.Bounds, "No project") {
		t.Fatal("reopening New task retained the cancelled project")
	}
	fillAssistantTaskField(w, create, assistantTaskLabel("title"), title)
	fillAssistantTaskField(w, create, assistantTaskLabel("description"), description)
	fillAssistantTaskField(w, create, assistantTaskLabel("acceptance"), acceptance)
	chooseAssistantTaskFormOption(w, create, "Project", project.Name)
	snap("04-new-task")
	clickAssistantTaskFormButton(w, create, "Create")
	var item workitems.Item
	awaitSaved := func(expected workitems.Item) {
		t.Helper()
		w.Await(fmt.Sprintf("manual task was not saved as %+v", expected), func() bool {
			items, err := store.List()
			if err != nil {
				t.Fatal(err)
			}
			if len(items) != len(before)+1 || !slices.Equal(items[:len(before)], before) {
				return false
			}
			saved := items[len(before)]
			if saved.CreatedAt <= 0 || saved.UpdatedAt < saved.CreatedAt || saved.UpdatedAt < item.UpdatedAt {
				return false
			}
			if item.ID == 0 {
				if saved.CreatedBy == "" {
					return false
				}
				expected.CreatedAt = saved.CreatedAt
				expected.CreatedBy = saved.CreatedBy
			}
			expected.UpdatedAt = saved.UpdatedAt
			if saved != expected {
				return false
			}
			item = saved
			return true
		})
		assertNoExecution()
	}
	unchanged := func(reason string) {
		t.Helper()
		items, err := store.List()
		if err != nil || len(items) != len(before)+1 || !slices.Equal(items[:len(before)], before) || items[len(before)] != item {
			t.Fatalf("%s changed the task: %+v (%v)", reason, items, err)
		}
		assertNoExecution()
	}
	// Comparing the entire item also checks that creation did not link or
	// admit a conversation, and that all other work items stayed untouched.
	awaitSaved(workitems.Item{
		ID: uint64(len(before)) + 1, Revision: 1, Node: w.Owner.ID(), Project: project.ID, Status: workitems.Todo,
		Title: title, Description: description, AcceptanceCriteria: acceptance,
	})
	w.Await("Create did not close the New task dialog", func() bool { return create().W == 0 })
	awaitAssistantUnlinkedTaskDetails(w, item)
	awaitAssistantDetailsButton(w, assistantTaskLabel("edit"))
	w.Await("task details did not show the entered description and acceptance criteria", func() bool {
		details := assistantTaskModal(w)
		return assistantColumnText(w, details, description) && assistantColumnText(w, details, acceptance) &&
			assistantColumnText(w, details, project.Name) && assistantColumnText(w, details, assistantTaskLabel("owner_none"))
	})
	awaitAssistantSelectedTaskInLane(w, item, "To do")
	snap("05-task-to-do")

	// Reordering does not start work. A drop into In progress cannot commit
	// without an owner, and cancelling the prompt preserves the whole item.
	dismissAssistantTask(w, item)
	awaitAssistantCardInLane(w, item, "To do")
	dragAssistantCard(w, item, "In progress", assistantDragRelease)
	pick := assistantTaskBoardPanel(w, assistantTaskLabel("pick_owner"))
	_ = awaitAssistantTaskControl(w, pick, ui.RoleMenuButton, assistantTaskLabel("owner"))
	w.Await("a drop without an owner did not disable the move", func() bool {
		start, shown := assistantColumnControl(w, pick(), ui.RoleButton, assistantTaskLabel("move_in_progress"))
		return shown && start.Disabled
	})
	unchanged("a drop without a primary owner")
	snap("06-owner-required")
	clickAssistantTaskFormButton(w, pick, "Cancel")
	w.Await("the primary-owner form did not close after Cancel", func() bool { return pick().W == 0 })
	awaitAssistantCardInLane(w, item, "To do")
	unchanged("cancelling the owner prompt")

	w.Click(awaitAssistantItemAction(w, item, title, false))
	awaitAssistantTaskDetails(w, item)
	details := func() ui.Rect { return assistantTaskModal(w) }
	editLabel := assistantTaskLabel("edit")
	w.Click(awaitAssistantDetailsButton(w, editLabel))
	input := func(key string) ui.AccessInfo {
		return awaitAssistantTaskControl(w, details, ui.RoleTextField, assistantTaskLabel(key))
	}
	titleField, descField, criteriaField := input("title"), input("description"), input("acceptance")
	if titleField.Value != title || descField.Value != description || criteriaField.Value != acceptance ||
		titleField.Bounds.Y+titleField.Bounds.H > descField.Bounds.Y || descField.Bounds.Y+descField.Bounds.H > criteriaField.Bounds.Y {
		t.Fatalf("inline fields lost their contents or overlap: title=%+v description=%+v criteria=%+v", titleField, descField, criteriaField)
	}
	// Only the controls in the description header switch from edit to save/cancel.
	heading, shown := assistantColumnControl(w, details(), ui.RoleText, assistantTaskLabel("description"))
	if !shown {
		t.Fatal("description heading missing during editing")
	}
	for _, label := range []string{assistantTaskLabel("save"), "Cancel"} {
		b := awaitAssistantTaskControl(w, details, ui.RoleButton, label)
		y := heading.Bounds.Y + heading.Bounds.H/2
		if y < b.Bounds.Y || y > b.Bounds.Y+b.Bounds.H || b.Bounds.Y+b.Bounds.H > descField.Bounds.Y {
			t.Fatalf("%s is not in the description header: %+v", label, b.Bounds)
		}
	}
	w.Click(awaitAssistantDetailsButton(w, "Cancel"))
	unchanged("cancelling inline edits")
	w.Click(awaitAssistantDetailsButton(w, editLabel))
	// The editable owner stays in People; the start confirmation may offer its own owner picker.
	people := func() ui.Rect {
		group, _ := assistantColumnControl(w, details(), ui.RoleGroup, assistantTaskLabel("people"))
		return group.Bounds
	}
	chooseAssistantTaskFormOption(w, people, assistantTaskLabel("owner"), assistantTaskLabel("owner_human"))
	clickAssistantTaskFormButton(w, details, assistantTaskLabel("save"))
	want := item
	want.Owner, want.Revision = "self", item.Revision+1
	awaitSaved(want)
	awaitAssistantSelectedTaskInLane(w, item, "To do")
	w.Await("editable title remained after saving", func() bool {
		_, shown := assistantColumnControl(w, details(), ui.RoleTextField, assistantTaskLabel("title"))
		return !shown
	})
	w.Click(awaitAssistantDetailsButton(w, assistantTaskLabel("start_change")))
	startForm := func() ui.Rect {
		form, _ := assistantColumnControl(w, details(), ui.RoleGroup, assistantTaskLabel("start_heading"))
		return form.Bounds
	}
	chooseAssistantTaskFormOption(w, startForm, assistantTaskLabel("owner"), assistantTaskLabel("owner_human"))
	unchanged("choosing an owner in the start form")
	w.Click(awaitAssistantDetailsButton(w, assistantTaskLabel("claim")))
	want = item
	want.Status, want.Revision = workitems.InProgress, item.Revision+1
	awaitSaved(want)
	awaitAssistantSelectedTaskInLane(w, item, "In progress")
	awaitAssistantUnlinkedTaskDetails(w, item)
	snap("07-task-in-progress")

	const delivery, returned, revised = "Installer and checksum are ready.", "Include the offline test results.", "Installer, checksum, and offline results are ready."
	noForm := func() {
		t.Helper()
		for _, key := range []string{"delivery", "review_note"} {
			if field, mounted := w.Tester.AccessByRole(ui.RoleTextField, assistantTaskLabel(key)); mounted {
				t.Fatalf("task details mounted a %q field before its action: %s", key, support.String(field))
			}
		}
	}
	deliveryForm := func() ui.Rect {
		form, _ := assistantColumnControl(w, details(), ui.RoleGroup, assistantTaskLabel("delivery"))
		return form.Bounds
	}
	openDelivery := func() ui.AccessInfo {
		t.Helper()
		noForm()
		w.Click(awaitAssistantDetailsButton(w, assistantTaskLabel("deliver")))
		return awaitAssistantTaskControl(w, deliveryForm, ui.RoleTextField, assistantTaskLabel("delivery"))
	}
	submit := func(text string) {
		t.Helper()
		if field := openDelivery(); field.Value != text {
			fillAssistantTaskField(w, deliveryForm, assistantTaskLabel("delivery"), text)
		}
		clickAssistantTaskFormButton(w, deliveryForm, assistantTaskLabel("deliver"))
		want := item
		want.Status, want.Delivery, want.ReviewNote, want.Revision, want.DeliveryVersion = workitems.InReview, text, "", item.Revision+1, item.DeliveryVersion+1
		awaitSaved(want)
		awaitAssistantSelectedTaskInLane(w, item, "In review")
	}
	// Opening and dismissing the delivery form is not an implicit handoff.
	openDelivery()
	fillAssistantTaskField(w, deliveryForm, assistantTaskLabel("delivery"), delivery)
	clickAssistantTaskFormButton(w, deliveryForm, assistantTaskCatalog.In("en", "assistant_group_cancel"))
	w.Await("the delivery form did not close after Cancel", func() bool { return deliveryForm().W == 0 })
	unchanged("opening and cancelling the delivery form")
	submit(delivery)
	awaitAssistantDetailsButton(w, assistantTaskLabel("accept"))
	noForm()
	snap("08-task-in-review")
	w.Await("review must lead with the delivery while keeping its brief and acceptance readable", func() bool {
		result, hasResult := assistantTextBounds(w, details(), delivery)
		criteria, hasCriteria := assistantTextBounds(w, details(), acceptance)
		return hasResult && hasCriteria && result.Y < criteria.Y && assistantColumnText(w, details(), description)
	})
	unchanged("reading the delivery and its acceptance criteria")
	w.Click(awaitAssistantDetailsButton(w, assistantTaskLabel("return")))
	fillAssistantTaskField(w, details, assistantTaskLabel("review_note"), returned)
	clickAssistantTaskFormButton(w, details, assistantTaskLabel("return_send"))
	want = item
	want.Status, want.ReviewNote, want.Revision = workitems.InProgress, returned, item.Revision+1
	awaitSaved(want)
	awaitAssistantSelectedTaskInLane(w, item, "In progress")
	w.Await("returned task details did not show the review note", func() bool {
		return assistantColumnText(w, details(), returned)
	})
	snap("09-task-returned")
	submit(revised)
	w.Click(awaitAssistantDetailsButton(w, assistantTaskLabel("accept")))
	want = item
	want.Status, want.Revision = workitems.Done, item.Revision+1
	awaitSaved(want)
	awaitAssistantSelectedTaskInLane(w, item, "Done")
	awaitAssistantUnlinkedTaskDetails(w, item)
	noForm()
	w.Await("accepted task details did not show the revised delivery", func() bool {
		details := assistantTaskModal(w)
		return assistantColumnText(w, details, revised)
	})
	snap("10-task-accepted")
	dismissAssistantTask(w, item)

	for _, filter := range []struct {
		name string
		show bool
	}{{other.Name, false}, {project.Name, true}, {"No project", false}, {"All projects", true}} {
		chooseAssistantProjectFilter(w, filter.name)
		w.Await("wrong manual-task visibility under "+filter.name, func() bool {
			main, _ := assistantColumns(w)
			return assistantBoardVisible(w, main) && assistantColumnText(w, main, title) == filter.show
		})
		if filter.name == project.Name {
			snap("11-board-filtered")
		}
	}
	awaitAssistantCardInLane(w, item, "Done")
	unchanged("filtering by project")
	history, err := store.History(item.ID)
	var kinds []workitems.TaskRecordKind
	for _, record := range history {
		kinds = append(kinds, record.Kind)
	}
	wantKinds := []workitems.TaskRecordKind{
		workitems.RecordCreated, workitems.RecordEdited, workitems.RecordMoved, workitems.RecordDelivered,
		workitems.RecordReturned, workitems.RecordDelivered, workitems.RecordAccepted,
	}
	if err != nil || !slices.Equal(kinds, wantKinds) || history[3].Text != delivery || history[4].Text != returned || history[5].Text != revised {
		t.Fatalf("workflow did not retain both deliveries and the return in order: %+v (%v)", history, err)
	}
}
