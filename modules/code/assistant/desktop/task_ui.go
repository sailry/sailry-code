package desktop

import (
	"errors"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func taskStackField(c *ui.Context, key, label string, body func()) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Column(c.Key(key)).FillWidth().Gap(m.tight).Children(func() {
		ui.Text(c.Key("label"), label).FontSize(14).TextColor(p.MutedForeground).SingleLine()
		body()
	})
}

type taskToast struct {
	outcome kit.Outcome
	text    string
}

type taskBoardUI struct {
	toasts []taskToast
}

type taskUIKey struct{}

func taskUIOf(c *ui.Context) *taskBoardUI {
	return ui.Local(c.Root(), taskUIKey{}, func() taskBoardUI { return taskBoardUI{} })
}

func flushTaskToasts(c *ui.Context, state *taskBoardUI) {
	for _, t := range state.toasts {
		kit.Toast(c, t.outcome, t.text)
	}
	state.toasts = state.toasts[:0]
}

func (state *taskBoardUI) finish(err error, success string) bool {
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
