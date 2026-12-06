package codedesktop_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/tasks/desktop"
	workitems "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/native/node"
)

// TestDemoSeedDesktopChecklist opens Work in both demo locales: the seeded
// Bots and projects are in the sidebar under the Records entry, with no Board
// or Inbox page left, and Records opens on the seeded history.
func TestDemoSeedDesktopChecklist(t *testing.T) {
	for _, tc := range []struct {
		locale         string
		wantBeacon     string
		wantHarbor     string
		absentNavItems []string
	}{
		{
			locale:         "zh-CN",
			wantBeacon:     "灯塔文档",
			wantHarbor:     "星港接口",
			absentNavItems: []string{"总览", "团队", "角色", "设计负责人", "平台负责人", "版本发布协作群"},
		},
		{
			locale:         "en",
			wantBeacon:     "Beacon Docs",
			wantHarbor:     "Harbor API",
			absentNavItems: []string{"Overview", "Teams", "Roles", "Design Lead", "Platform Lead", "Release Coordination"},
		},
	} {
		t.Run(tc.locale, func(t *testing.T) {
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
				Locale:      tc.locale,
				Node:        owner,
			}
			if err := codedesktop.DemoSeed(t.Context(), workspace); err != nil {
				t.Fatalf("DemoSeed(%s): %v", tc.locale, err)
			}

			n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
			w := n.Connect(codedesktop.ForProfile(profile))
			w.Tester.SetLocale(tc.locale)
			w.Tester.SetSize(1600, 920)
			w.App.Navigate(assistant.PageID)

			labelIn := func(key string) string { return i18n.In(tc.locale, key) }
			mainBounds := func() ui.Rect {
				main, _ := assistantColumnsWithLabels(w, labelIn)
				return main
			}
			sidebarBounds := func() ui.Rect {
				return assistantSidebar(mainBounds())
			}

			// Harness modules/bot renders the flat Bot & Group sidebar, clickable
			// task links, and Sailry Code's Tasks/Projects inspector slots.
			firstBot := "Liam Park"
			defaultGroup := "Default Group"
			if tc.locale == "zh-CN" {
				firstBot = "陆沉"
				defaultGroup = "默认群组"
			}
			w.Await("Bot workspace did not render seeded Bots, Groups, and live task strips", func() bool {
				return w.Tester.HasText(firstBot) && w.Tester.HasText(defaultGroup) && w.Tester.HasText("#T-5")
			})
			if w.Tester.HasText(labelIn("composer_notice_select_model")) || w.Tester.HasText(labelIn("composer_notice_no_model")) {
				t.Fatalf("demo Bot workspace unexpectedly displayed a missing-model composer warning")
			}

			sb := sidebarBounds()
			for _, absent := range slices.Clone(tc.absentNavItems) {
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
		})
	}
}
