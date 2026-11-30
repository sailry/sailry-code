package desktop

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func TestDigestDialogPreservesTimezoneAndRoundTripsWeekdays(t *testing.T) {
	f := digestDialogState{
		days:     [7]bool{},
		hour:     9,
		minute:   30,
		timezone: "Asia/Tokyo",
	}
	cfg := f.buildConfig()
	if cfg.Enabled || cfg.Timezone != "Asia/Tokyo" || len(cfg.Weekdays) != 0 {
		t.Fatalf("off digest config mismatch: %+v", cfg)
	}
	f.days = [7]bool{true, false, true, false, true, false, false}
	f.timezone = "  UTC  "
	cfg = f.buildConfig()
	if !cfg.Enabled || !slices.Equal(cfg.Weekdays, []int{1, 3, 5}) || cfg.Timezone != "UTC" {
		t.Fatalf("custom weekday digest config mismatch: %+v", cfg)
	}
	f.days = [7]bool{true, true, true, true, true, true, true}
	f.bot = "  role:0102030405060708090a0b0c0d0e0f10  "
	cfg = f.buildConfig()
	if !cfg.Enabled || len(cfg.Weekdays) != 7 || cfg.Timezone != "UTC" || cfg.Bot != "role:0102030405060708090a0b0c0d0e0f10" {
		t.Fatalf("daily digest config mismatch: %+v", cfg)
	}
}

func TestDigestDialogRendersAlignedChineseFormWithoutTruncation(t *testing.T) {
	cat := i18n.New(Locales)
	s := screen{
		CanWrite:        true,
		DigestDialogSeq: 1,
		DigestConfig: service.OwnerDigestConfig{
			Revision: 1,
			Enabled:  true,
			Weekdays: []int{1, 2, 3, 4, 5},
			Hour:     9,
			Minute:   0,
		},
		Contacts: []contactRow{{recipientRow: recipientRow{Key: "role:r1", Group: "role", Name: "研发助手"}}},
	}
	tt := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		renderDigestDialog(c, s, screenActions{})
	}, 900, 720)
	tt.SetLocale("zh-CN")
	tt.Frame()

	for _, want := range []string{
		cat.In("zh-CN", "assistant_digest_bot"),
		cat.In("zh-CN", "assistant_digest_bot_default"),
		cat.In("zh-CN", "assistant_schedule_days"),
		cat.In("zh-CN", "assistant_digest_weekdays"),
		cat.In("zh-CN", "assistant_digest_everyday"),
		cat.In("zh-CN", "assistant_schedule_time"),
		"周一", "周二", "周三", "周四", "周五", "周六", "周日",
	} {
		if !tt.HasText(want) {
			t.Fatalf("missing expected label %q in %q", want, tt.Texts())
		}
	}
	mon, ok1 := tt.Find("周一")
	sun, ok7 := tt.Find("周日")
	if !ok1 || !ok7 || mon.Y != sun.Y {
		t.Fatalf("expected all 7 weekdays on one aligned row: mon=%+v sun=%+v", mon, sun)
	}
	daysLbl, okLbl := tt.Find(cat.In("zh-CN", "assistant_schedule_days"))
	if !okLbl || mon.Y-(daysLbl.Y+daysLbl.H) < 8 {
		t.Fatalf("expected >=8px vertical spacing between days label and weekday strip: label=%+v mon=%+v", daysLbl, mon)
	}
}
