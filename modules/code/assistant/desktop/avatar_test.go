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

// Sailry Bot keeps a recognizable face at the smallest avatar size: its body
// is the theme's Primary and its eyes are cut out in the surface color.
func TestSailryBotAvatarShowsFace(t *testing.T) {
	const size = 20
	for _, mode := range []theme.Mode{theme.Light, theme.Dark} {
		var body, surface ui.Color
		tester := ui.NewTester(func(c *ui.Context) {
			theme.Apply(c, "", mode)
			p := theme.Of(c)
			body, surface = p.Primary, p.Background
			renderAvatarAt(c, recipientRow{Key: sailry}, size)
		}, size, size)
		tester.Frame()
		img := tester.Image()
		// Glyph geometry: 0.78 of the avatar, centered; eye centers at
		// (9, 12.6) and the lower head at (12, 19) in the 24-unit viewBox.
		at := func(x, y float32) (int, int) {
			g := float32(size) * 0.78
			o := (size - g) / 2
			return int(o + x/24*g), int(o + y/24*g)
		}
		near := func(px, py int, want ui.Color) bool {
			i := img.PixOffset(px, py)
			r, g, b := img.Pix[i], img.Pix[i+1], img.Pix[i+2]
			d := func(a, b uint8) int {
				v := int(a) - int(b)
				if v < 0 {
					v = -v
				}
				return v
			}
			return d(r, want.R)+d(g, want.G)+d(b, want.B) < 96
		}
		if x, y := at(12, 19); !near(x, y, body) {
			t.Errorf("mode %v: body pixel at (%d,%d) is not Primary", mode, x, y)
		}
		if x, y := at(9, 12.6); !near(x, y, surface) {
			t.Errorf("mode %v: eye pixel at (%d,%d) is not cut out", mode, x, y)
		}
	}
}
