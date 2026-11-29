package desktop

import (
	"slices"
	"testing"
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
