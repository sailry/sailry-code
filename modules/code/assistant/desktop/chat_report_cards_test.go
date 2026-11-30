package desktop

import (
	"encoding/json"
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestLeadReportRendersOneCardPerProject(t *testing.T) {
	cat := i18n.New(Locales)
	raw, err := json.Marshal(service.LeadReport{Projects: []service.LeadReportProject{{
		Project: protocol.ProjectID{1}, Name: "Atlas", Health: service.HealthAtRisk, Summary: "Login shipped, CI is flaky",
		Done: []string{"Login page"}, Risks: []string{"Flaky CI"}, Items: []uint64{12},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	router := &assistantLinkRouter{}
	drawn, invalid := false, true
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		drawn = renderLeadReport(c.Key("report"), router, protocol.NodeID{}, string(raw))
		invalid = renderLeadReport(c.Key("broken"), router, protocol.NodeID{}, "{not json")
	}, 720, 520)
	tester.SetLocale("zh-CN")
	tester.Frame()
	if !drawn || invalid {
		t.Fatalf("renderLeadReport = %v for a report, %v for broken JSON", drawn, invalid)
	}
	for _, want := range []string{
		"Atlas", cat.In("zh-CN", "assistant_health_at_risk"), "Login shipped, CI is flaky",
		"Login page", cat.In("zh-CN", "assistant_report_done"), "Flaky CI", cat.In("zh-CN", "assistant_report_risks"), "#T-12",
	} {
		if !tester.HasText(want) {
			t.Fatalf("report card is missing %q in %q", want, tester.Texts())
		}
	}
}
