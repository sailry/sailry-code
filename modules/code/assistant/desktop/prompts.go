package desktop

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
)

var (
	sailryPromptKeys = []string{
		"assistant_prompt_today",
		"assistant_prompt_waiting",
		"assistant_prompt_assign",
		"assistant_prompt_week",
		"assistant_prompt_triage",
		"assistant_prompt_risks",
		"assistant_prompt_reviews",
		"assistant_prompt_plan",
	}
	squadPromptKeys = []string{
		"assistant_squad_prompt_progress",
		"assistant_squad_prompt_triage",
		"assistant_squad_prompt_dispatch",
		"assistant_squad_prompt_risks",
		"assistant_squad_prompt_review",
		"assistant_squad_prompt_plan",
		"assistant_squad_prompt_release",
		"assistant_squad_prompt_retro",
	}
	contactPromptKeys = []string{
		"assistant_contact_prompt_ability",
		"assistant_contact_prompt_project",
		"assistant_contact_prompt_bug",
		"assistant_contact_prompt_feature",
		"assistant_contact_prompt_review",
		"assistant_contact_prompt_refactor",
		"assistant_contact_prompt_test",
		"assistant_contact_prompt_perf",
	}
)

// Prompt selection fills the composer without sending; Harness picks a random
// subset of starters per empty conversation from these preset pools.
func chatPrompts(ctx func() *ui.Context, target string) func() []view.ConversationPrompt {
	keys := sailryPromptKeys
	switch {
	case target == sailry:
		keys = sailryPromptKeys
	case strings.HasPrefix(target, "team:"):
		keys = squadPromptKeys
	default:
		keys = contactPromptKeys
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
