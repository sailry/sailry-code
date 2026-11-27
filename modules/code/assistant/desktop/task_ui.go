package desktop

import (
	"errors"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// taskOwnerHuman is the owner key of a task the person at the board does
// themselves; an empty owner leaves the task unassigned.
const taskOwnerHuman = "self"

// taskForm is the editable part of a task. Project and Owner are catalog
// keys, never display names: Project is a projectRow.Key (empty is "No
// project"), Owner a team or role key, taskOwnerHuman or empty.
type taskForm struct {
	Title, Description, Acceptance, Owner, Project string
}

// taskActions are the board's task writes (task_controller.go). Each
// reports its outcome once through done; the UI keeps its draft until done
// reports success.
type taskActions struct {
	CreateTask              func(taskForm, func(error))
	EditTask, StartTask     func(service.Item, taskForm, func(error))
	MoveOwned               func(service.Item, service.Status, string, func(error))
	DeliverTask, ReturnTask func(service.Item, string, func(error))
	AcceptTask              func(service.Item, func(error))
}

// taskBoardUI is the board's task drafts for one window. The title's New
// button and the board body render in different shell slots, so the state
// lives on the window root rather than on either element.
type taskBoardUI struct {
	create taskCreateForm
	pick   taskOwnerPick
	detail taskDetailUI
	toasts []taskToast
	// refocus is the card whose modal closed; the board focuses it once.
	refocus uint64
}

type taskToast struct {
	outcome kit.Outcome
	text    string
}

type taskUIKey struct{}

func taskUIOf(c *ui.Context) *taskBoardUI {
	return ui.Local(c.Root(), taskUIKey{}, func() taskBoardUI { return taskBoardUI{} })
}

// flushTaskToasts shows outcomes that arrived through done callbacks, which
// run without a build context.
func flushTaskToasts(c *ui.Context, state *taskBoardUI) {
	for _, t := range state.toasts {
		kit.Toast(c, t.outcome, t.text)
	}
	state.toasts = state.toasts[:0]
}

// finish records one write's outcome as a toast and reports success.
func (state *taskBoardUI) finish(c *ui.Context, err error, success string) bool {
	if err == nil {
		state.toasts = append(state.toasts, taskToast{kit.Done, success})
		return true
	}
	outcome := kit.Failed
	if errors.Is(err, service.ErrRevisionConflict) {
		outcome = kit.Conflict
	}
	state.toasts = append(state.toasts, taskToast{outcome, err.Error()})
	return false
}

// taskOwnerOptions lists who can own a task: nobody, the person themselves,
// then the configured teams and roles.
func taskOwnerOptions(c *ui.Context, recipients []recipientRow, unassigned bool) []kit.SelectOption {
	var options []kit.SelectOption
	if unassigned {
		options = append(options, kit.SelectOption{Value: "", Label: i18n.T(c, "assistant_task_owner_none")})
	}
	options = append(options, kit.SelectOption{Value: taskOwnerHuman, Label: i18n.T(c, "assistant_task_owner_human")})
	for _, r := range recipients {
		if r.Group == "team" || r.Group == "role" {
			options = append(options, kit.SelectOption{Value: r.Key, Label: r.displayName(c)})
		}
	}
	return options
}

// taskProjectOptions are the picker's projects without "All projects".
func taskProjectOptions(c *ui.Context, s screen) []kit.SelectOption {
	var options []kit.SelectOption
	for _, row := range s.Projects {
		switch {
		case row.Key == boardAllProjects:
		case row.Key == "" || row.Name == "":
			options = append(options, kit.SelectOption{Value: row.Key, Label: i18n.T(c, "assistant_no_project")})
		default:
			options = append(options, kit.SelectOption{Value: row.Key, Label: row.Name})
		}
	}
	if len(options) == 0 {
		options = append(options, kit.SelectOption{Value: "", Label: i18n.T(c, "assistant_no_project")})
	}
	return options
}

// taskEditOwnerOptions keeps a model-led owner selectable as the current
// value only: Node records it for its own execution, and it is never offered
// as a target for other work.
func taskEditOwnerOptions(c *ui.Context, recipients []recipientRow, current string) []kit.SelectOption {
	options := taskOwnerOptions(c, recipients, true)
	if current == service.OwnerModel {
		options = append(options, kit.SelectOption{Value: service.OwnerModel, Label: i18n.T(c, "assistant_task_owner_model")})
	}
	return options
}

// taskInheritedProject is the board filter's project, or none on All projects.
func taskInheritedProject(s screen) string {
	if s.Project == boardAllProjects {
		return ""
	}
	return s.Project
}

func taskOwnerRow(s screen, owner string) (recipientRow, bool) {
	for _, r := range s.Recipients {
		if r.Key == owner {
			return r, true
		}
	}
	return recipientRow{}, false
}

func taskOwnerName(c *ui.Context, s screen, owner string) string {
	switch owner {
	case "":
		return i18n.T(c, "assistant_task_owner_none")
	case taskOwnerHuman:
		return i18n.T(c, "assistant_task_owner_human")
	case service.OwnerModel:
		return i18n.T(c, "assistant_task_owner_model")
	}
	if r, ok := taskOwnerRow(s, owner); ok {
		return r.displayName(c)
	}
	if _, id, ok := strings.Cut(owner, ":"); ok {
		return id
	}
	return owner
}

func taskProjectKey(item service.Item) string {
	if item.Project == (protocol.ProjectID{}) {
		return ""
	}
	return item.Project.String()
}

// taskFormOf is the item's current fields as a draft.
func taskFormOf(item service.Item) taskForm {
	return taskForm{Title: item.Title, Description: item.Description, Acceptance: item.AcceptanceCriteria, Owner: item.Owner, Project: taskProjectKey(item)}
}

// taskMessage is a validation message inside a task form.
func taskMessage(c *ui.Context, key, text string) { groupMessage(c, key, text) }
