package codedesktop_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop/internal/demoi18n"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	"github.com/sailry/sailry-code/internal/product"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/tasks/desktop"
	workitems "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/native/node"
)

// Check the workspace and private reports against a live demo node in both locales.
func TestDemoSeedDesktopChecklist(t *testing.T) {
	catalog := i18n.New(codedesktop.Assembly().Locales...)
	for _, locale := range []string{"zh-CN", "en"} {
		t.Run(locale, func(t *testing.T) {
			demo, err := demoi18n.Load(locale)
			if err != nil {
				t.Fatal(err)
			}
			root := t.TempDir()
			profile := filepath.Join(root, "profile")
			projectRoot := filepath.Join(root, "projects")
			if err := os.MkdirAll(profile, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(projectRoot, 0o700); err != nil {
				t.Fatal(err)
			}

			script := nodetest.NewScript(nodetest.Step{})
			owner := nodetest.Start(t, profile, script, node.Options{
				Assembly:    codehost.Assembly(),
				ProjectRoot: projectRoot,
			})
			t.Cleanup(func() {
				if err := owner.Stop(context.Background()); err != nil {
					t.Error(err)
				}
			})

			workspace := desktop.DemoWorkspace{
				Root:        root,
				ProfileDir:  profile,
				ProjectRoot: projectRoot,
				Locale:      locale,
				Node:        owner,
			}
			if err := codedesktop.DemoSeed(t.Context(), workspace); err != nil {
				t.Fatalf("DemoSeed(%s): %v", locale, err)
			}

			n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
			w := n.Connect(codedesktop.ForProfile(profile))
			w.SetBuild(product.Version)
			defer checkWindowSignals(t, w.Tester)
			w.Tester.SetLocale(locale)
			labelIn := func(key string) string { return catalog.In(locale, key) }
			mainBounds := func() ui.Rect {
				main, _ := assistantColumnsWithLabels(w, labelIn)
				return main
			}
			sidebarBounds := func() ui.Rect {
				return assistantSidebar(mainBounds())
			}

			// Enter from the normal 1280x820 conversation view. A direct page
			// navigation skips the contact's inspector and its task status rows.
			w.Click(awaitAssistantTaskControl(w, w.Bounds, ui.RoleButton, labelIn("conversation")))
			model := labelIn("composer_model_settings")
			chip := model + ": DeepSeek V4 Pro"
			awaitAssistantTaskControl(w, mainBounds, ui.RoleButton, chip)
			w.Tester.Advance(time.Second)
			w.Click(awaitAssistantTaskControl(w, mainBounds, ui.RoleButton, chip))
			w.Tester.Frame()
			w.Tester.Advance(time.Second)
			checkDemoRefresh(t, w)
			w.Click(awaitAssistantTaskControl(w, w.Bounds, ui.RoleButton, "DeepSeek V4 Pro"))
			w.Await("model picker has no demo models", func() bool {
				_, ok := w.Tester.AccessByRole(ui.RoleList, model)
				return ok && w.Tester.HasText("DeepSeek V4 Flash")
			})
			checkDemoRefresh(t, w)
			if _, ok := w.Tester.AccessByRole(ui.RoleList, model); !ok || !w.Tester.HasText("DeepSeek V4 Flash") {
				t.Fatal("refresh dismissed the model list")
			}
			w.Tester.Key(0, ui.KeyEscape)
			w.Await("model picker stayed open", func() bool {
				_, ok := w.Tester.AccessByRole(ui.RoleList, model)
				return !ok
			})
			w.Tester.Advance(time.Second)
			w.Click(awaitAssistantTaskControl(w, sidebarBounds, ui.RoleButton, demo.LiamName))
			w.Await("Liam's task inspector did not open", func() bool {
				_, details := assistantColumnsWithLabels(w, labelIn)
				_, visible := assistantColumnControl(w, details, ui.RoleButton, demo.T3Title)
				return visible && w.App.Page == assistant.PageID
			})
			checkDemoRefresh(t, w)
			w.Click(awaitAssistantTaskControl(w, sidebarBounds, ui.RoleButton, demo.T5Title))
			w.Await("project session did not load", func() bool {
				return w.Tester.HasText(demo.T5ExecTurn2User)
			})
			checkDemoRefresh(t, w)
			// Group members are mounted under their own disclosure, unlike
			// the direct contact's task rows. The sidebar can have two groups
			// with the default name, so use the uniquely named design team.
			w.Click(awaitAssistantTaskControl(w, sidebarBounds, ui.RoleButton, demo.DesignTeamName))
			w.Await("design team member did not appear in the inspector", func() bool {
				_, details := assistantColumnsWithLabels(w, labelIn)
				_, visible := assistantColumnControl(w, details, ui.RoleButton, demo.MayaName)
				return visible
			})
			checkDemoRefresh(t, w)
			w.Click(awaitAssistantTaskControl(w, sidebarBounds, ui.RoleButton, demo.LiamName))
			w.Resize(1600, 920)

			// Harness modules/bot renders the flat Bot & Group sidebar, clickable
			// task links, and Sailry Code's Tasks/Projects inspector slots.
			w.Await("Bot workspace did not render seeded Bots, Groups, and live task strips", func() bool {
				return w.Tester.HasText(demo.LiamName) && w.Tester.HasText(demo.DefaultTeamName) && w.Tester.HasText("#T-5")
			})
			if w.Tester.HasText(labelIn("composer_notice_select_model")) || w.Tester.HasText(labelIn("composer_notice_no_model")) {
				t.Fatalf("demo Bot workspace unexpectedly displayed a missing-model composer warning")
			}

			sb := sidebarBounds()
			var absentNavItems []string
			raw, err := os.ReadFile(filepath.Join("testdata", "locales", locale+".json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(raw, &absentNavItems); err != nil {
				t.Fatal(err)
			}
			for _, absent := range absentNavItems {
				if _, ok := assistantColumnControl(w, sb, ui.RoleDisclosure, absent); ok {
					t.Fatalf("navigation unexpectedly rendered disclosure %q", absent)
				}
				if _, ok := assistantColumnControl(w, sb, ui.RoleButton, absent); ok {
					t.Fatalf("navigation unexpectedly rendered button %q", absent)
				}
			}

			if items, err := workitems.NewStore(profile).List(); err != nil || len(items) == 0 {
				t.Fatalf("the demo seeded no work: %+v, %v", items, err)
			}
			click := func(name string) {
				t.Helper()
				w.Click(awaitAssistantTaskControl(w, w.Bounds, ui.RoleButton, name))
			}
			click(labelIn("tasks_project_reports"))
			w.Await("report plans", func() bool {
				return w.Tester.HasText(demo.Plans.DailyName) && w.Tester.HasText(demo.Plans.WeeklyName)
			})
			w.Await("report details", func() bool { return w.Tester.HasText(labelIn("tasks_plan_next")) })
			for _, btn := range w.Tester.AccessAll() {
				if btn.Role == ui.RoleButton && strings.HasPrefix(btn.Name, demo.Plans.DailyName+" ") {
					click(btn.Name)
					break
				}
			}
			w.Await("daily report details", func() bool { return w.Tester.HasText(labelIn("tasks_plan_chat")) })
			click(labelIn("tasks_plan_edit"))
			w.Await("report form", func() bool { return w.Tester.HasText(labelIn("tasks_plan_name")) })
			click(labelIn("tasks_charter_save"))
			w.Await("dismiss report form", func() bool { return !w.Tester.HasText(labelIn("tasks_plan_name")) })
			click(labelIn("tasks_plan_pause"))
			w.Await("paused report", func() bool {
				btn, ok := w.Tester.AccessByRole(ui.RoleButton, labelIn("tasks_plan_resume"))
				return ok && !btn.Disabled
			})
			click(labelIn("tasks_plan_resume"))
			w.Await("resumed report", func() bool {
				btn, ok := w.Tester.AccessByRole(ui.RoleButton, labelIn("tasks_plan_pause"))
				return ok && !btn.Disabled
			})
			click(labelIn("tasks_report_deliveries"))
			w.Await("report in private chat", func() bool {
				return !w.Tester.HasText(labelIn("tasks_plan_next")) && w.Tester.HasText(labelIn("tasks_plan_chat"))
			})
			w.Click(awaitAssistantTaskControl(w, w.Bounds, ui.RoleLink, "#T-5"))
			w.Await("report task details", func() bool { return w.Tester.HasText(demo.T5Title) })
			click(labelIn("close"))
			click(labelIn("tasks_plan_chat"))
			w.Await("opened report chat", func() bool {
				return w.App.Page == assistant.PageID && w.Tester.HasText(demo.Plans.DailyName) && !w.Tester.HasText(labelIn("tasks_plan_chat"))
			})
			w.Click(awaitAssistantTaskControl(w, w.Bounds, ui.RoleLink, "#T-2"))
			w.Await("chat task details and activity", func() bool {
				return w.Tester.HasText(demo.T2Title) && w.Tester.HasText(labelIn("tasks_detail_timeline"))
			})
			checkDemoRefresh(t, w)
			// Close the exact task tab through its menu, not a neighboring tab.
			tab := awaitAssistantTaskControl(w, w.Bounds, ui.RoleButton, "#2 "+demo.T2Title)
			w.RightClickAt(tab.Bounds.Center())
			if err := w.Tester.ChooseMenuItem(labelIn("close")); err != nil {
				t.Fatal(err)
			}
			w.Await("task tab did not close", func() bool {
				_, visible := w.Tester.AccessByRole(ui.RoleButton, tab.Name)
				return !visible
			})

			checkDemoWorkspaces(w, labelIn, demo)

			// Select the seeded profiles without dialing the demo SSH host.
			for _, profile := range []struct{ page, name string }{
				{"code_databases", demo.DatabaseName}, {"ssh", demo.SshName},
			} {
				click(labelIn(profile.page))
				click(profile.name)
				w.Await("profile selection "+profile.name, func() bool {
					row, ok := w.Tester.AccessByRole(ui.RoleButton, profile.name)
					return ok && (row.Selected || row.Checked)
				})
				checkDemoRefresh(t, w)
			}
			click(labelIn("market_title"))
			w.Await("market search shortcut", func() bool { return w.Tester.HasText("/") && !w.App.Settings.MarketLoad.Loading })
			checkDemoRefresh(t, w)
			w.Click(awaitAssistantTaskControl(w, w.Bounds, ui.RoleRadio, labelIn("market_skills")))
			w.Click(awaitAssistantTaskControl(w, w.Bounds, ui.RoleTextField, labelIn("market_search_skills")))
			w.Tester.Type("Python")
			w.Await("market skill search", func() bool {
				field, ok := w.Tester.AccessByRole(ui.RoleTextField, labelIn("market_search_skills"))
				return ok && field.Focused && field.Value == "Python" && !w.App.Settings.MarketLoad.Loading
			})
			checkDemoRefresh(t, w)
			if field, ok := w.Tester.AccessByRole(ui.RoleTextField, labelIn("market_search_skills")); !ok || !field.Focused || field.Value != "Python" {
				t.Fatal("refresh disrupted the market query")
			}
			click(labelIn("usage"))
			w.Await("usage totals", func() bool { return w.Tester.HasText(labelIn("usage_total_tokens")) })
			checkDemoRefresh(t, w)
			w.Click(awaitAssistantTaskControl(w, w.Bounds, ui.RoleRadio, labelIn("usage_requests")))
			w.Await("usage request list", func() bool {
				return !w.Tester.HasText(labelIn("usage_total_tokens")) && w.Tester.HasText(labelIn("usage_empty"))
			})
			click(labelIn("settings"))
			w.Await("general settings", func() bool { return w.Tester.HasText(labelIn("settings_general_description")) })
			checkDemoSettings(w, labelIn, demo)
		})
	}
}

// Drive successive unchanged shell publications, not just the first layout.
// Even replacing a single button can strand a pointer press.
func checkDemoRefresh(t *testing.T, w *support.Window) {
	t.Helper()
	// A route title can appear before its data or focus settles. Drain real
	// publications first, without injecting notifications that could wake a
	// stalled view. A continuously rebuilding view cannot pass this check.
	cursor, quiet := len(w.Tester.Remakes()), 0
	w.Await("three stable frames before unchanged publications", func() bool {
		log := w.Tester.Remakes()
		recent := log[cursor:]
		cursor = len(log)
		for _, r := range recent {
			if replacedNodes(r) {
				quiet = 0
				return false
			}
		}
		quiet++
		return quiet == 3
	})
	before := len(w.Tester.Remakes())
	for range 8 {
		w.Notify()
		w.Tester.Frame()
	}
	for _, r := range w.Tester.Remakes()[before:] {
		if r.Cause == ui.RemakeSameKey {
			t.Errorf("equivalent key rebuilt %s on frame %d", r.At, r.Frame)
		}
		if replacedNodes(r) {
			t.Fatalf("unchanged refresh replaced nodes: %+v", r)
		}
	}
}

func replacedNodes(r ui.Remake) bool {
	return r.Remade() && (r.Made > 0 || r.Retired > 0 || r.Exiting > 0)
}
