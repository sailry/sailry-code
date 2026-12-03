package assistantnode

import (
	"strings"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
)

func TestFormatIMPlainText(t *testing.T) {
	items := map[uint64]assistant.Item{
		1: {ID: 1, Title: "修复登录重试逻辑", Status: assistant.InProgress},
		2: {ID: 2, Title: "优化音频播放器", Status: assistant.InReview},
		3: {ID: 3, Title: "确认发布端口", Status: assistant.InProgress, NeedsInput: "用 8080 吗？"},
	}
	lookup := func(id uint64) (assistant.Item, bool) {
		it, ok := items[id]
		return it, ok
	}

	raw := strings.Join([]string{
		"## 当前进展",
		"已建任务 [#T-1](sailry-task://1)，[全栈工程师](sailry-bot://role/abc) 正在 [开发小队](sailry-bot://team/def) 处理。",
		"",
		"```tasks",
		"T-1",
		"#T-2",
		"3",
		"99",
		"```",
		"",
		"```card",
		`{"title":"发布摘要","summary":"共 2 项","rows":[{"code":"#T-2","status":"待验收","title":"优化音频播放器"}]}`,
		"```",
		"",
		"详见 [设计文档](https://example.com/spec)，对应反馈 [SAILRY-HARNESS-78](sailry-inbox://18)，执行现场见 [查看会话](sailry-session://0194b1a0-0000-7000-8000-000000000001)。",
	}, "\n")

	got := formatIMPlainText(raw, lookup)

	for _, forbidden := range []string{"sailry-task://", "sailry-inbox://", "sailry-bot://", "sailry-session://", "```tasks", "```card", "## "} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("formatted IM text still contains %q:\n%s", forbidden, got)
		}
	}
	for _, want := range []string{
		"当前进展",
		"已建任务 #T-1，全栈工程师 正在 开发小队 处理。",
		"• #T-1 [进行中] 修复登录重试逻辑",
		"• #T-2 [待验收] 优化音频播放器",
		"• #T-3 [待回复] 确认发布端口",
		"• #T-99",
		"发布摘要",
		"• #T-2 [待验收] 优化音频播放器",
		"设计文档 (https://example.com/spec)",
		"对应反馈 SAILRY-HARNESS-78",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("formatted IM text missing %q:\n%s", want, got)
		}
	}
}
