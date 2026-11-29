package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
)

// isBotTarget reports a Bot's own chat: the built-in one's or an owner's.
func isBotTarget(target string) bool {
	_, ok := botID(target)
	return ok
}

// chatPrompts are the starters over an empty Bot chat or group chat.
// Choosing one fills the composer; it never sends.
func chatPrompts(target string, group bool, ctx func() *ui.Context) func() []view.ConversationPrompt {
	var keys []string
	switch {
	case isBotTarget(target):
		keys = []string{"assistant_prompt_today", "assistant_prompt_waiting", "assistant_prompt_assign", "assistant_prompt_week"}
	case group:
		keys = []string{"assistant_prompt_review", "assistant_prompt_split", "assistant_prompt_compare", "assistant_prompt_mention"}
	default:
		return nil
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
