package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/reportblock"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func TestLeadReportBlockRendersReadableCard(t *testing.T) {
	const raw = `{"projects":[{"project":"2c9520b2-b593-48dc-868d-e9e256a6130e","name":"Harbor API","health":"at_risk","summary":"Release needs a review","done":["Update docs"],"risks":["Migration pending"]}]}`
	catalog := i18n.New(Locales)
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Dark)
		if !renderLeadReportBlock(c, raw) {
			t.Error("valid report block was not handled")
		}
	}, 600, 1000)
	for _, text := range []string{"Harbor API", "Release needs a review", "• Update docs", "• Migration pending"} {
		if _, ok := tester.Find(text); !ok {
			t.Errorf("rendered report is missing %q: %q", text, tester.Texts())
		}
	}
	if report, ok := reportblock.Parse(raw); !ok || len(report.Projects) != 1 || report.Projects[0].Health != "at_risk" {
		t.Fatalf("parsed report = %+v, ok %t", report, ok)
	}
}
