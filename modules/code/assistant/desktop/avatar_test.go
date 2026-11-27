package desktop

import (
	"bytes"
	"testing"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// Team and role rows draw the shared Kit avatar for their bare ID and saved
// avatar, whether the avatar is configured or the ID's default.
func TestRecipientAvatarsMatchSharedControls(t *testing.T) {
	const id, avatar = "0f3a9c51d2e84b67a1c0e9f2d3b4a5c6", "avatar-k7q2"
	const avatarSize = 28
	for _, mode := range []theme.Mode{theme.Light, theme.Dark} {
		for _, tc := range []struct {
			group, icon string
			shared      func(*ui.Context)
		}{
			{"team", avatar, func(c *ui.Context) { kit.TeamAvatar(c, id, avatar, avatarSize) }},
			{"team", "", func(c *ui.Context) { kit.TeamAvatar(c, id, "", avatarSize) }},
			{"role", avatar, func(c *ui.Context) { kit.RoleAvatar(c, id, avatar, avatarSize) }},
			{"role", "", func(c *ui.Context) { kit.RoleAvatar(c, id, "", avatarSize) }},
		} {
			entry := recipientRow{Key: tc.group + ":" + id, ID: id, Group: tc.group, Icon: tc.icon}
			got := avatarPixels(mode, func(c *ui.Context) { renderAvatarAt(c, entry, avatarSize) })
			if !bytes.Equal(got, avatarPixels(mode, tc.shared)) {
				t.Errorf("mode %v %s avatar %q differs from the shared control", mode, tc.group, tc.icon)
			}
		}
		for _, group := range []string{"team", "role"} {
			draw := func(icon string) []byte {
				entry := recipientRow{ID: id, Group: group, Icon: icon}
				return avatarPixels(mode, func(c *ui.Context) { renderAvatarAt(c, entry, avatarSize) })
			}
			if bytes.Equal(draw(avatar), draw("")) {
				t.Errorf("mode %v %s ignores its configured avatar", mode, group)
			}
		}
	}
}

func avatarPixels(mode theme.Mode, draw func(*ui.Context)) []byte {
	const avatarSize = 28
	tester := ui.NewTester(func(c *ui.Context) {
		theme.Apply(c, "", mode)
		draw(c)
	}, avatarSize, avatarSize)
	tester.Frame()
	return bytes.Clone(tester.Image().Pix)
}
