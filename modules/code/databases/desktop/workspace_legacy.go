//go:build !mygo1

package desktop

import (
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type workspaceUI struct {
	catalogOpen  bool
	catalogWidth float32
	historyOpen  bool
	resultsRatio float32
}

func (w *dbWorkspace) initUI() {
	w.catalogOpen, w.catalogWidth, w.resultsRatio = true, 220, 68
}

func (w *dbWorkspace) slots() native.WorkspaceSlots {
	current := w.openedProfile()
	var active *protocol.DatabaseProfile
	if !w.home {
		active = current
	}
	slots := native.WorkspaceSlots{
		PreferenceKey:      preferenceKey,
		MinNavigationWidth: 220,
		MinDetailsWidth:    320,
		Navigation:         w.sidebar.render,
		Title: func(c *ui.Context) {
			ui.Text(c, i18n.T(c, "db_title")).FontSize(kit.RowFont).SingleLine()
		},
		Header: func(c *ui.Context) {
			locked := w.locked()
			catLoading := w.catalog != nil && w.catalog.isLoading()
			kit.IconButton(c.Key("db-catalog-toggle"), icons.Table, i18n.T(c, "db_tables_panel"), 28, w.catalogOpen && active != nil).
				Shrink(0).Disabled(active == nil || locked).OnClick(func() {
				if active != nil && !w.locked() {
					w.catalogOpen = !w.catalogOpen
				}
			})
			kit.IconButton(c.Key("db-refresh-catalog"), icons.RotateCw, i18n.T(c, "db_refresh"), 28, false).
				Shrink(0).Disabled(active == nil || catLoading || locked).OnClick(func() {
				if w.catalog != nil && w.openedProfile() != nil && !w.catalog.isLoading() && !w.locked() {
					w.loadCatalog(w.catalog, nil, true)
				}
			})
		},
		Close: func(*ui.Context) {
			w.closeOpenedTab()
		},
	}
	if current != nil {
		slots.Tabs = func(c *ui.Context) {
			selected := ""
			if !w.home {
				selected = current.ID.String()
			}
			kit.NavigationTabs(c, []kit.NavigationTab{{
				ID:            current.ID.String(),
				Label:         current.Name,
				Icon:          icons.HardDrive,
				Closable:      true,
				CloseDisabled: w.pending != nil,
				CloseLabel:    i18n.T(c, "db_close"),
			}}, kit.NavigationTabsProps{
				Selected:   selected,
				CloseLabel: i18n.T(c, "db_close"),
				MaxWidth:   180,
				Select: func(id string) {
					if id == current.ID.String() && w.pending == nil {
						w.home = false
					}
				},
				Close: func(id string) {
					if id == current.ID.String() {
						w.closeOpenedTab()
					}
				},
			})
		}
	}
	if active != nil {
		id := active.ID
		slots.DetailsLabel = "db_assistant"
		slots.Details = func(c *ui.Context) {
			w.assistant.renderBody(c, id)
		}
		slots.DetailsHeader = func(c *ui.Context) {
			w.assistant.renderHeader(c, id, i18n.T(c, "db_assistant"))
		}
	}
	return slots
}

func (w *dbWorkspace) render(c *ui.Context) {
	if w.ctx.Err() != nil {
		return
	}
	profile := w.openedProfile()
	if w.home {
		profile = nil
	}
	dialogOpen := w.editor != nil || w.confirmation != nil || (w.sqlOpen && profile != nil)
	modalRecovery := w.editor != nil || (w.sqlOpen && profile != nil && w.confirmation == nil)
	connecting := !dialogOpen && ((w.pending != nil && !w.pending.unknown && w.pending.commandKind == "check_database") ||
		(profile != nil && w.catalog != nil && w.catalog.isLoading() && len(w.catalog.names) == 0))

	ui.Box(c.Key("db-root")).Fill().MinHeight(0).MinWidth(0).Children(func() {
		ui.Column(c.Key("db-body")).Fill().MinHeight(0).MinWidth(0).Children(func() {
			if w.pending != nil && w.pending.unknown && !modalRecovery {
				w.renderUnknownRecoveryBar(c)
			}
			ui.Box(c.Key("db-content")).Grow(1).FillWidth().MinHeight(0).MinWidth(0).Children(func() {
				if profile == nil {
					// Clean empty landing state (NO saved-connection list!)
					ui.Column(c.Key("db-landing")).Fill().MinHeight(0).MinWidth(0).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
						kit.Result(c, kit.ResultProps{
							Icon:  icons.Database,
							Title: i18n.T(c, "db_workspace_empty"),
							Extra: func() {
								label := i18n.T(c, "db_new")
								kit.Primary(c.Key("db-new"), label, w.locked()).Children(func() {
									ui.Icon(c, icons.Plus).FontSize(15).Shrink(0)
									ui.Text(c, label).FontSize(kit.RowFont).SingleLine()
								}).OnClick(func() {
									w.openEditor(nil, "")
								})
							},
						})
					})
				} else {
					panels := func() {
						if w.historyOpen {
							ui.SplitVerticalPercent(c.Key("db-editor-results"), &w.resultsRatio, func() {
								w.renderResults(c)
							}, func() {
								w.renderHistory(c)
							}).Fill().MinHeight(0).MinWidth(0)
						} else {
							w.renderResults(c)
						}
					}
					ui.Column(c.Key("db-page")).Fill().MinHeight(0).MinWidth(0).Clip().Children(func() {
						if w.catalogOpen {
							ui.Split(c.Key("db-catalog-split"), &w.catalogWidth, func() {
								ui.Box(c.Key("db-catalog-pane")).Fill().MinHeight(0).MinWidth(0).Children(func() {
									w.renderCatalog(c)
								})
							}, panels).Fill().MinHeight(0).MinWidth(0)
						} else {
							panels()
						}
					})
				}
			})
		})

		if connecting {
			ui.Column(c.Key("db-connecting")).Absolute().Top(0).Right(0).Bottom(0).Left(0).
				Background(c.Theme().Background.Alpha(0.55)).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				kit.Loader(c, 28)
			})
		}
	})

	// Modal dialogs
	w.renderEditorDialog(c)
	w.renderSQLDialog(c)
	w.renderConfirmDialog(c)
	w.sidebar.renderDialogs(c)
}
