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
	assistant "github.com/sailry/sailry-code/modules/code/assistant/desktop"
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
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
			asstLabel := func(key string) string { return assistantTaskCatalog.In(tc.locale, key) }
			mainBounds := func() ui.Rect {
				main, _ := assistantColumnsWithLabels(w, labelIn)
				return main
			}
			sidebarBounds := func() ui.Rect {
				return assistantSidebar(mainBounds())
			}

			// The Bots heading carries the Records entry; the seeded Bots
			// follow it, and the seeded projects follow after.
			firstBot := "Liam Park"
			if tc.locale == "zh-CN" {
				firstBot = "林舟"
			}
			w.Await("Work navigation did not render Records, the seeded Bots and projects", func() bool {
				sb := sidebarBounds()
				if sb.W <= 0 {
					return false
				}
				var prevY float32 = -1
				for _, name := range []string{asstLabel("assistant_records"), firstBot} {
					entry, ok := assistantColumnControl(w, sb, ui.RoleButton, name)
					if !ok || entry.Bounds.Y <= prevY {
						return false
					}
					prevY = entry.Bounds.Y
				}
				for _, name := range []string{tc.wantBeacon, tc.wantHarbor} {
					if entry, ok := assistantColumnControl(w, sb, ui.RoleDisclosure, name); !ok || entry.Bounds.Y <= prevY {
						return false
					}
				}
				return true
			})

			sb := sidebarBounds()
			for _, absent := range append(slices.Clone(tc.absentNavItems), asstLabel("assistant_board"), asstLabel("assistant_contact_activity")) {
				if _, ok := assistantColumnControl(w, sb, ui.RoleDisclosure, absent); ok {
					t.Fatalf("navigation unexpectedly rendered disclosure %q", absent)
				}
				if _, ok := assistantColumnControl(w, sb, ui.RoleButton, absent); ok {
					t.Fatalf("navigation unexpectedly rendered button %q", absent)
				}
			}

			// Records opens as its own page with the seeded history and approval filter.
			records, _ := assistantColumnControl(w, sb, ui.RoleButton, asstLabel("assistant_records"))
			w.Click(records)
			w.Await("Records did not open", func() bool {
				return assistantColumnText(w, mainBounds(), asstLabel("assistant_records_subtitle"))
			})
			defaultGroup := "Default Group"
			// The waiting row reads the owner ask, then who has the task.
			wantOwnerAsk := "Confirm merging the seat-reservation concurrency fix into the v0.3 release branch · Liam Park"
			if tc.locale == "zh-CN" {
				defaultGroup = "默认群组"
				wantOwnerAsk = "请确认合并订座并发修复并纳入 v0.3 发布分支 · 陆沉"
			}
			groupBtn, _ := assistantColumnControl(w, sidebarBounds(), ui.RoleButton, defaultGroup)
			w.Click(groupBtn)
			w.Await("Default Group contact card did not render #T-5 Boss Mode waiting state", func() bool {
				return assistantColumnText(w, mainBounds(), wantOwnerAsk)
			})
			if items, err := workitems.NewStore(profile).List(); err != nil || len(items) == 0 {
				t.Fatalf("the demo seeded no work: %+v, %v", items, err)
			}
		})
	}
}
