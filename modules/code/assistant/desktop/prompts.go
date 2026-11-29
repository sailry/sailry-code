package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
)

// Prompt selection fills Sailry's composer without sending.
func chatPrompts(ctx func() *ui.Context, target string) func() []view.ConversationPrompt {
	keys := []string{"assistant_prompt_today", "assistant_prompt_waiting", "assistant_prompt_assign", "assistant_prompt_week"}
	if target != sailry {
		keys = []string{"assistant_contact_prompt_ability", "assistant_contact_prompt_project"}
	}
	return func() []view.ConversationPrompt {
		c := ctx()
		if c == nil {
			return nil
		}
		out := make([]view.ConversationPrompt, len(keys))
		for i, k := range keys {
			out[i] = view.ConversationPrompt{Label: i18n.T(c, k), Text: i18n.T(c, k+"_text")}
		}
		return out
	}
}
