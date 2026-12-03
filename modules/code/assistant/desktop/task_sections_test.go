package desktop

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func TestParseStructuredTaskSections(t *testing.T) {
	t.Run("inline Chinese brief like #16", func(t *testing.T) {
		raw := "对 aula 项目做只读代码审查。目标：识别有证据支撑且值得处理的缺陷，重点覆盖正确性；检查相关调用链与文档。交付：按严重程度列出具体发现；注明审查范围。接受标准：每个问题可定位且有可复核依据。"
		got, ok := parseStructuredTaskSections(raw)
		if !ok {
			t.Fatal("expected inline labeled brief to parse as structured sections")
		}
		if len(got) != 4 || got[0].Title != "" || got[1].Title != "目标" || got[2].Title != "交付" || got[3].Title != "接受标准" {
			t.Fatalf("unexpected sections: %+v", got)
		}
		if got[0].Content != "对 aula 项目做只读代码审查。" {
			t.Fatalf("lead content lost/changed: %q", got[0].Content)
		}
	})

	t.Run("markdown headings", func(t *testing.T) {
		raw := "### 目标\n修复登录超时\n\n### 验收标准\n- 单测通过\n- 无回归"
		got, ok := parseStructuredTaskSections(raw)
		if !ok || len(got) != 2 || got[0].Title != "目标" || got[1].Title != "验收标准" {
			t.Fatalf("markdown heading sections = (%v, %+v)", ok, got)
		}
	})

	t.Run("json sections array", func(t *testing.T) {
		raw := `[{"title":"总结","content":"全部通过"},{"title":"风险","content":"暂无"}]`
		got, ok := parseStructuredTaskSections(raw)
		if !ok || len(got) != 2 || got[0] != (service.TaskSection{Title: "总结", Content: "全部通过"}) {
			t.Fatalf("json sections = (%v, %+v)", ok, got)
		}
	})

	t.Run("unstructured prose falls back cleanly", func(t *testing.T) {
		raw := "Fixed the race condition in auth.go and verified all unit tests pass without regressions."
		if got, ok := parseStructuredTaskSections(raw); ok || len(got) != 0 {
			t.Fatalf("expected unstructured prose to fall back to raw display, got (%v, %+v)", ok, got)
		}
	})

	t.Run("code fence with hash comments is not misparsed", func(t *testing.T) {
		raw := "```bash\n# Step 1\necho hi\n# Step 2\necho bye\n```"
		if got, ok := parseStructuredTaskSections(raw); ok || len(got) != 0 {
			t.Fatalf("fenced code must not split into sections, got (%v, %+v)", ok, got)
		}
	})
}

func TestStructuredSectionDescClampAndToggle(t *testing.T) {
	longDesc := strings.Repeat("简", 240)
	normalized, err := service.NormalizeSections([]service.TaskSection{{
		Title:   "风险与可达性",
		Desc:    longDesc,
		Content: "完整技术细节：report_actor.go:83 尚未证实非管理员可达。",
	}})
	if err != nil || len(normalized) != 1 {
		t.Fatalf("NormalizeSections = (%+v, %v)", normalized, err)
	}
	if got := utf8.RuneCountInString(normalized[0].Desc); got > 200 {
		t.Fatalf("desc rune count = %d, want <= 200", got)
	}

	sections := []service.TaskSection{{
		Title:   "审查结论",
		Desc:    "未发现明确漏洞，仅保留一项待确认风险。",
		Content: "完整技术细节：report_actor.go:83 在缺失 Caller 时接受 auth.Info，但当前管理员路由均有鉴权保护。",
	}}
	tt := ui.NewTester(func(c *ui.Context) {
		theme.Apply(c, "", theme.Dark)
		ui.Column(c).Fill().Children(func() {
			renderStructuredTaskSections(c, "report-sections", sections, true)
		})
	}, 900, 700)
	tt.Frame()
	tt.Frame()

	texts := tt.Texts()
	if !slices.Contains(texts, "未发现明确漏洞，仅保留一项待确认风险。") {
		t.Fatalf("expected desc preview by default in %v", texts)
	}
	if slices.Contains(texts, sections[0].Content) {
		t.Fatalf("full content should stay collapsed before click in %v", texts)
	}
	if err := tt.Click("审查结论"); err != nil {
		t.Fatalf("click section header: %v", err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "report_actor.go:83") {
		t.Fatalf("expected full content after expanding section, got %v", tt.Texts())
	}
}
