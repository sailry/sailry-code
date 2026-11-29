package desktop

import (
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

var taskCreateModalCatalog = i18n.New(Locales)

type taskCreateModalSubmission struct {
	form taskForm
	done func(error)
}

type taskCreateModalFixture struct {
	*ui.Tester
	screen      screen
	state       *taskBoardUI
	submissions []taskCreateModalSubmission
	trySubmit   bool
}

func newTaskCreateModalFixture(project string) *taskCreateModalFixture {
	f := &taskCreateModalFixture{screen: screen{
		Board: true, CanWrite: true, Project: project,
		Projects: []projectRow{{Key: boardAllProjects}, {}, {Key: "api", Name: "API"}, {Key: "docs", Name: "Documentation"}},
	}}
	a := screenActions{taskActions: taskActions{CreateTask: func(form taskForm, done func(error)) {
		f.submissions = append(f.submissions, taskCreateModalSubmission{form, done})
	}}}
	f.Tester = ui.NewTesterWith(func(c *ui.Context) {
		i18n.Bind(c, taskCreateModalCatalog)
		theme.Apply(c, "", theme.Light)
		f.state = taskUIOf(c)
		if f.trySubmit {
			f.trySubmit = false
			f.state.create.submit(c, f.state, f.screen, a)
		}
		ui.Column(c).Fill().Children(func() {
			ui.Row(c.Key("header")).Children(func() { renderNewTaskButton(c, f.screen, a, f.screen) })
			renderTaskPanels(c, f.screen, a)
		})
	}, 1100, 800, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, ReduceTransparency: true}})
	f.SetLocale("en")
	f.Frame()
	return f
}

// Exercise the form's admission guard even if the rendered controls take no input.
func (f *taskCreateModalFixture) submitDraft() {
	f.trySubmit = true
	f.Frame()
}

func (f *taskCreateModalFixture) control(t *testing.T, role ui.Role, key string) ui.AccessInfo {
	t.Helper()
	name := taskCreateModalCatalog.In("en", key)
	entry, shown := f.AccessByRole(role, name)
	if !shown {
		t.Fatalf("missing %q (role %v)", name, role)
	}
	return entry
}

func (f *taskCreateModalFixture) click(t *testing.T, key string) {
	t.Helper()
	b := f.control(t, ui.RoleButton, key).Bounds
	if b.W <= 0 || b.H <= 0 {
		t.Fatalf("cannot click %s: bounds %v", key, b)
	}
	f.ClickAt(b.X+b.W/2, b.Y+b.H/2)
	f.Frame()
}

func (f *taskCreateModalFixture) requireClosed(t *testing.T) {
	t.Helper()
	_, shown := f.AccessByRole(ui.RoleDialog, taskCreateModalCatalog.In("en", "assistant_task_new"))
	if shown || f.state.create.open {
		t.Fatal("New task dialog is still open")
	}
}

func TestTaskCreateModalPrefillsBoardProjectAndFocusesTitle(t *testing.T) {
	for _, tc := range []struct{ name, filter, project, label string }{
		{"selected project", "docs", "docs", "Documentation"},
		{"all projects", boardAllProjects, "", taskCreateModalCatalog.In("en", "assistant_no_project")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTaskCreateModalFixture(tc.filter)
			f.click(t, "assistant_task_new")
			f.control(t, ui.RoleDialog, "assistant_task_new")
			f.control(t, ui.RoleMenuButton, "assistant_project")
			if got := f.state.create.form; got != (taskForm{Project: tc.project}) || !f.HasText(tc.label) {
				t.Fatalf("initial draft = %+v; want project %q shown as %q and no owner", got, tc.project, tc.label)
			}
			if title := f.control(t, ui.RoleTextField, "assistant_task_title"); !title.Focused || title.Disabled {
				t.Fatalf("title did not receive initial focus: %+v", title)
			}
		})
	}
}

func TestTaskCreateModalFailedSubmitKeepsDraftForRetry(t *testing.T) {
	f := newTaskCreateModalFixture("api")
	f.click(t, "assistant_task_new")
	draft := taskForm{
		Title: "  Verify packaging  ", Description: "  Check the installer  ", Acceptance: "  Installs offline  ",
		Project: "docs", Owner: taskOwnerHuman,
	}
	want := taskForm{
		Title: "Verify packaging", Description: "Check the installer", Acceptance: "Installs offline",
		Project: "docs", Owner: taskOwnerHuman,
	}
	f.state.create.form = draft
	f.Frame()
	f.click(t, "assistant_group_create")
	if got := f.submissions; len(got) != 1 || got[0].form != want || got[0].done == nil {
		t.Fatalf("first submission = %+v; want one submission of %+v", got, want)
	}

	f.submissions[0].done(errors.New("create rejected"))
	f.Frame()
	f.control(t, ui.RoleDialog, "assistant_task_new")
	if got := f.state.create; !got.open || got.busy || got.form != draft {
		t.Fatalf("failure changed or locked the draft: %+v", got)
	}
	if create := f.control(t, ui.RoleButton, "assistant_group_create"); create.Disabled {
		t.Fatal("Create stayed disabled after failure")
	}

	f.click(t, "assistant_group_create")
	if got := f.submissions; len(got) != 2 || got[1].form != want || got[1].done == nil {
		t.Fatalf("retry = %+v; want two submissions of %+v", got, want)
	}
	f.submissions[1].done(nil)
	f.Frame()
	f.requireClosed(t)
}

func TestTaskCreateModalBusyBlocksDuplicateSubmitAndDismissal(t *testing.T) {
	f := newTaskCreateModalFixture("docs")
	f.click(t, "assistant_task_new")
	f.Type("Verify packaging")
	f.Frame()
	f.click(t, "assistant_group_create")
	if got := f.submissions; len(got) != 1 || got[0].form.Title != "Verify packaging" || got[0].done == nil {
		t.Fatalf("expected one pending create, got %+v", got)
	}
	if create := f.control(t, ui.RoleButton, "assistant_group_create"); !create.Disabled || !create.Busy {
		t.Fatalf("Create is not locked while pending: %+v", create)
	}
	if cancel := f.control(t, ui.RoleButton, "assistant_group_cancel"); !cancel.Disabled {
		t.Fatal("Cancel is enabled while Create is pending")
	}

	f.submitDraft()
	f.Key(0, ui.KeyEscape)
	f.Frame()
	if got := f.state.create; len(f.submissions) != 1 || !got.busy || !got.open || got.form != f.submissions[0].form {
		t.Fatalf("duplicate submit or Escape changed the pending create: count=%d draft=%+v", len(f.submissions), got)
	}
	f.submissions[0].done(nil)
	f.Frame()
	f.requireClosed(t)
}

func TestTaskCreateModalCancelDiscardsDraftWithoutWriting(t *testing.T) {
	f := newTaskCreateModalFixture("docs")
	f.click(t, "assistant_task_new")
	f.Type("Discard this draft")
	f.Frame()
	if got := f.state.create.form.Title; got != "Discard this draft" {
		t.Fatalf("title was not entered: %q", got)
	}
	f.click(t, "assistant_group_cancel")
	f.requireClosed(t)
	if len(f.submissions) != 0 || f.state.create.form != (taskForm{}) {
		t.Fatalf("Cancel wrote or retained the draft: submissions=%+v draft=%+v", f.submissions, f.state.create.form)
	}
}

func TestTaskCreateModalReadOnlyRejectsWrite(t *testing.T) {
	f := newTaskCreateModalFixture("docs")
	f.click(t, "assistant_task_new")
	f.Type("Verify packaging")
	f.Frame()
	draft := f.state.create.form
	if draft.Title != "Verify packaging" {
		t.Fatalf("title was not entered: %q", draft.Title)
	}

	f.screen.CanWrite, f.screen.ReadOnly = false, true
	f.Frame()
	if title := f.control(t, ui.RoleTextField, "assistant_task_title"); !title.Disabled {
		t.Fatal("title is editable in a read-only modal")
	}
	if create := f.control(t, ui.RoleButton, "assistant_group_create"); !create.Disabled {
		t.Fatal("Create is enabled in a read-only modal")
	}
	f.submitDraft()
	if got := f.state.create; len(f.submissions) != 0 || got.busy || !got.open || got.form != draft {
		t.Fatalf("read-only submit wrote or changed the draft: submissions=%+v draft=%+v", f.submissions, got)
	}
}
