package desktop

import (
	"embed"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
)

const (
	sailryGroupChatNameKey = "assistant_sailry_group_chat"
	sailryBotNameKey       = "assistant_sailry_bot"
)

func (r recipientRow) displayName(c *ui.Context) string {
	if c != nil && r.nameKey != "" {
		if localized := i18n.T(c, r.nameKey); localized != r.nameKey {
			return localized
		}
	}
	return r.Name
}

// Locales contains the translations contributed by the module.
//
//go:embed locales/*.yml
var Locales embed.FS
