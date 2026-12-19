// Package desktop renders the shared project and contact draft screen for Sailry.
package desktop

import (
	"embed"
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/welcome"
)

//go:embed locales/*.yml
var locales embed.FS

func Register(a *desktop.Assembly) {
	a.Locales = append(a.Locales, locales)
	desktop.WithWelcome(render)(a)
}

func render(c *ui.Context, w desktop.WelcomeContext) bool {
	if w.RenderWithStarters == nil {
		return false
	}
	cfg := welcome.Config{Heading: heading}
	if !w.Compact {
		if w.TargetID != "" {
			cfg.Cards = contactCards(c, w)
		} else {
			for i, starter := range w.Starters {
				cfg.Cards = append(cfg.Cards, welcome.Card{ID: "starter-" + strconv.Itoa(i), Label: starter.Label, Run: starter.Run, Artwork: artwork[i%len(artwork)]})
			}
		}
	}
	if w.OpenProject != nil {
		cfg.Pinned = &desktop.WelcomeTarget{Label: i18n.T(c, "code_welcome_project"), Open: w.OpenProject, Avatar: projectAvatar}
	}
	return welcome.Render(c, w, cfg)
}

func contactCards(c *ui.Context, w desktop.WelcomeContext) []welcome.Card {
	prefix := "code_welcome_bot"
	for _, t := range w.Targets {
		if t.ID == w.TargetID && t.Group {
			prefix = "code_welcome_team"
			break
		}
	}
	cards := make([]welcome.Card, 5)
	for i := range cards {
		key := prefix + strconv.Itoa(i)
		prompt := i18n.T(c, key+"_prompt")
		cards[i] = welcome.Card{ID: key, Label: i18n.T(c, key), Prompt: prompt, Artwork: artwork[i]}
	}
	return cards
}
