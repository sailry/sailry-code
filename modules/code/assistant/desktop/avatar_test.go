package desktop

import (
	"bytes"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/product"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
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
			// Squads have no picture of their own: a saved icon is ignored.
			{"team", avatar, func(c *ui.Context) { kit.SquadAvatar(c, id, nil, avatarSize) }},
			{"team", "", func(c *ui.Context) { kit.SquadAvatar(c, id, nil, avatarSize) }},
			{"role", avatar, func(c *ui.Context) { kit.RoleAvatar(c, id, avatar, avatarSize) }},
			{"role", "", func(c *ui.Context) { kit.RoleAvatar(c, id, "", avatarSize) }},
		} {
			entry := recipientRow{Key: tc.group + ":" + id, ID: id, Group: tc.group, Icon: tc.icon}
			got := avatarPixels(mode, func(c *ui.Context) { renderAvatarAt(c, entry, avatarSize) })
			if !bytes.Equal(got, avatarPixels(mode, tc.shared)) {
				t.Errorf("mode %v %s avatar %q differs from the shared control", mode, tc.group, tc.icon)
			}
		}
		for _, group := range []string{"role"} {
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

func TestSailryKeepsItsFixedOneWorksPortrait(t *testing.T) {
	product.RegisterPortraits()
	if !protocol.ValidBotAvatar("ow-sailry") || protocol.ValidBotAvatar("ow-invented") {
		t.Fatal("Code does not recognize its stored portrait identifier")
	}
	for _, mode := range []theme.Mode{theme.Light, theme.Dark} {
		want := avatarPixels(mode, func(c *ui.Context) { kit.BotAvatar(c, "ow-bear-red-panda", 28) })
		legacy := avatarPixels(mode, func(c *ui.Context) { kit.RoleAvatar(c, "stored", "ow-sailry", 28) })
		if !bytes.Equal(legacy, want) {
			t.Fatal("stored Code portrait differs from its gallery card")
		}
		for _, old := range []string{"", "bot-cat-apricot", "avatar-fox"} {
			got := avatarPixels(mode, func(c *ui.Context) { renderAvatarAt(c, recipientRow{Key: sailry, Icon: old}, 28) })
			if !bytes.Equal(got, want) {
				t.Fatalf("mode %v, icon %s: wrong Sailry portrait", mode, old)
			}
		}
	}
}

func TestSquadPortraitRetainsMemberOrderWithoutOverflowCount(t *testing.T) {
	render := func(ids []string) ([]byte, bool) {
		tt := ui.NewTester(func(c *ui.Context) {
			theme.Apply(c, "", theme.Light)
			renderAvatarAt(c, recipientRow{Group: "team", MemberAvatars: ids}, 48)
		}, 100, 54)
		tt.Frame()
		return bytes.Clone(tt.Image().Pix), tt.HasText("+2")
	}
	ids := []string{"ow-fox-orange", "ow-bear-panda", "ow-dog-shiba", "ow-pig-pink", "ow-owl-barn"}
	a, more := render(ids)
	if more {
		t.Fatal("unexpected +2 overflow count beside squad avatar")
	}
	ids[3] = "ow-duck-mallard"
	b, _ := render(ids)
	if !bytes.Equal(a, b) {
		t.Fatal("fourth portrait was painted")
	}
	ids[0], ids[1] = ids[1], ids[0]
	c, _ := render(ids)
	if bytes.Equal(a, c) {
		t.Fatal("member order was ignored")
	}
	_, more = render(ids[:3])
	if more {
		t.Fatal("overflow for three members")
	}
}
