package viewport

import (
	"image/png"
	"os"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

const reportPreviewSource = "```report\n{\"projects\":[{\"project\":\"proj-a\",\"name\":\"Harbor API\",\"health\":\"at_risk\",\"summary\":\"Release review is waiting on one migration check.\",\"done\":[\"Updated the deployment guide\"],\"doing\":[\"Running the compatibility pass\"],\"risks\":[\"Migration timing is not confirmed\"],\"next\":[\"Review the final checklist\"]},{\"project\":\"proj-b\",\"name\":\"Mobile client\",\"health\":\"on_track\",\"summary\":\"The conversation refresh flow is ready for review.\",\"done\":[\"Restored scroll position\"],\"next\":[\"Check the release candidate\"]}]}\n```"

func TestReportMarkdownRendersProjectSections(t *testing.T) {
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Background(c.Theme().Background).Children(func() {
			markdown.View(c, reportPreviewSource, Markdown(c.Theme()))
		})
	}, 390, 740)
	if _, ok := tester.Find("Harbor API"); !ok {
		t.Fatal("report block did not render its first project")
	}
	if _, ok := tester.Find("Mobile client"); !ok {
		t.Fatal("report block did not render its second project")
	}
	if path := os.Getenv("SAILRY_REPORT_PREVIEW"); path != "" {
		file, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(file, tester.Image()); err != nil {
			_ = file.Close()
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMalformedReportFallsBackToCodeBlock(t *testing.T) {
	source := "```report\n{bad json}\n```"
	tester := ui.NewTester(func(c *ui.Context) {
		markdown.View(c, source, Markdown(c.Theme()))
	}, 390, 420)
	if _, ok := tester.Find("report"); !ok {
		t.Fatal("malformed report did not use generic code block")
	}
}
