package desktop

import (
	"reflect"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type operationState struct {
	kind             string
	running, unknown bool
}

type projectChoice struct {
	ID   protocol.ProjectID
	Name string
}

type workspaceUI struct {
	profileRows                                 *ui.Signal[[]protocol.DatabaseProfile]
	sshChoices                                  *ui.Signal[[]sshChoice]
	projectChoices                              *ui.Signal[[]projectChoice]
	active                                      *ui.Signal[protocol.DatabaseID]
	tabName                                     *ui.Signal[string]
	catalogOpen, historyOpen                    *ui.Signal[bool]
	catalogWidth, resultsRatio                  *ui.Signal[float32]
	loading, connecting, lockedUI               *ui.Signal[bool]
	operation                                   *ui.Signal[operationState]
	resultEpoch, catalogVersion, historyVersion *ui.Signal[uint64]
	resultPage, logPage                         *ui.Signal[int]
	editing, confirming, querying               *ui.Signal[bool]
	sqlText                                     *ui.Signal[string]
}

func choices[T any]() *ui.Signal[[]T] {
	return ui.NewSignalFunc([]T(nil), func(a, b []T) bool { return reflect.DeepEqual(a, b) })
}

func (w *dbWorkspace) initUI() {
	w.workspaceUI = workspaceUI{
		profileRows: choices[protocol.DatabaseProfile](), sshChoices: choices[sshChoice](),
		projectChoices: ui.NewSignalFunc([]projectChoice(nil), slices.Equal[[]projectChoice]),
		active:         ui.NewSignal(protocol.DatabaseID{}), tabName: ui.NewSignal(""),
		catalogOpen: ui.NewSignal(true), historyOpen: ui.NewSignal(false), catalogWidth: ui.NewSignal(float32(220)), resultsRatio: ui.NewSignal(float32(68)),
		loading: ui.NewSignal(false), connecting: ui.NewSignal(false), lockedUI: ui.NewSignal(false), operation: ui.NewSignal(operationState{}),
		catalogVersion: ui.NewSignal(uint64(0)), resultEpoch: ui.NewSignal(uint64(0)), historyVersion: ui.NewSignal(uint64(0)), resultPage: ui.NewSignal(0), logPage: ui.NewSignal(0),
		editing: ui.NewSignal(false), confirming: ui.NewSignal(false), querying: ui.NewSignal(false), sqlText: ui.NewSignal(""),
	}
}

// Publish only from a UI action or the window's Post queue. The projection
// owns no subscriptions: mounted controls and effects own their observations.
func (w *dbWorkspace) publish(parts dbChange) {
	if parts&changeProfiles != 0 {
		w.profileRows.Set(w.profiles)
		w.sshChoices.Set(w.ssh)
		// A catalog refresh may update paths and ownership without changing
		// any sharing choice. Snapshot only the fields the editor displays.
		projects := make([]projectChoice, len(w.projects))
		for i, project := range w.projects {
			projects[i] = projectChoice{ID: project.ID, Name: project.Name}
		}
		w.projectChoices.Set(projects)
	}
	if parts&changeConnection != 0 {
		var id protocol.DatabaseID
		name := ""
		if p := w.openedProfile(); p != nil {
			id, name = p.ID, p.Name
		}
		previous := w.active.Peek()
		w.active.Set(id)
		w.tabName.Set(name)
		// Shell caches Slots during its sync pass. Only a connection switch
		// changes the tab and assistant slots; data updates remain local.
		if previous != id && w.app != nil {
			w.app.Notify()
		}
	}
	if parts&(changeCatalog|changeConnection) != 0 {
		w.loading.Set(w.catalog != nil && w.catalog.isLoading())
		if parts&changeCatalog != 0 {
			w.catalogVersion.Set(w.catalogVersion.Peek() + 1)
		}
	}
	if parts&changeResults != 0 {
		// Result IDs never overlap across epochs or pages.
		if w.resultEpoch.Peek() != w.epoch || w.resultPage.Peek() != w.page {
			w.resultsTable.retain(nil)
		}
		w.resultEpoch.Set(w.epoch)
		w.resultPage.Set(w.page)
	}
	if parts&changeHistory != 0 {
		w.publishHistoryPage()
		w.historyVersion.Set(w.historyVersion.Peek() + 1)
	}
	if parts&changePending != 0 {
		var op operationState
		if p := w.pending; p != nil {
			op = operationState{p.commandKind, p.running, p.unknown}
		}
		w.operation.Set(op)
		w.lockedUI.Set(w.locked())
	}
	if parts&changeDialogs != 0 {
		w.editing.Set(w.editorOpen && w.editor != nil)
		w.confirming.Set(w.confirmOpen && w.confirmation != nil)
		w.sqlText.Set(w.sqlDraft)
		w.querying.Set(w.sqlOpen && w.openedProfile() != nil && w.editor == nil && w.confirmation == nil)
	}
	if parts&(changePending|changeDialogs|changeCatalog|changeConnection) != 0 {
		op := w.operation.Peek()
		w.connecting.Set(!w.editing.Peek() && !w.confirming.Peek() && !w.querying.Peek() && ((!op.unknown && op.kind == "check_database") || (w.loading.Peek() && len(w.catalog.names) == 0)))
	}
}

// The projection stays current while hidden. Mounts only subscribe to it.
func (w *dbWorkspace) render(c *ui.Context) {
	if w.ctx.Err() != nil {
		return
	}
	ui.Box().Key("db-root").Style(s.Size(s.Fill), s.MinHeight(0), s.MinWidth(0)).Children(func() {
		ui.Column().Key("db-body").Style(s.Size(s.Fill), s.MinHeight(0), s.MinWidth(0)).Children(func() {
			ui.Dynamic(func() {
				if w.operation.Get().unknown && !w.editing.Get() && !w.querying.Get() {
					w.renderUnknownRecoveryBar(c)
				}
			})
			ui.Box().Key("db-content").Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.MinWidth(0)).Children(func() {
				ui.DynamicOn(w.active.Get, func(id protocol.DatabaseID) {
					if id == (protocol.DatabaseID{}) {
						ui.Column().Key("db-landing").Style(s.Size(s.Fill), s.MinHeight(0), s.MinWidth(0), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
							ui.Dynamic(func() {
								label := i18n.T(c, "db_new")
								kit.Result(c, kit.ResultProps{Icon: icons.Database, Title: i18n.T(c, "db_workspace_empty"), Extra: func() {
									kit.Primary(c, label, false).Key("db-new").Disabled(w.lockedUI).Children(func() {
										ui.Icon(icons.Plus).Style(s.FontSize(15), s.Shrink(0))
										ui.Text(label).Style(s.FontSize(kit.RowFont), s.SingleLine(true))
									}).OnClick(func() { w.openEditor(nil, "") })
								}})
							})
						})
						return
					}
					results := func() { w.renderResults(c) }
					panels := func() {
						ui.Show(w.historyOpen, func() {
							ui.SplitVerticalPercent(w.resultsRatio, results, func() { w.renderHistory(c) }).Key("db-editor-results").Style(s.Size(s.Fill), s.MinHeight(0), s.MinWidth(0))
						}, results)
					}
					ui.Column().Key("db-page").Style(s.Size(s.Fill), s.MinHeight(0), s.MinWidth(0), s.Overflow(s.Clip)).Children(func() {
						ui.Show(w.catalogOpen, func() {
							ui.Split(w.catalogWidth, func() { w.renderCatalog(c) }, panels).Key("db-catalog-split").Style(s.Size(s.Fill), s.MinHeight(0), s.MinWidth(0))
						}, panels)
					})
				})
			})
		})
		ui.Show(w.connecting, func() {
			ui.Column().Key("db-connecting").Style(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0), s.Background(func() s.Color { return theme.Of(c).Background.Alpha(.55) }), s.Align(s.Center), s.Justify(s.Center)).Children(func() { kit.Loader(c, 28) })
		})
	})
	w.renderEditorDialog(c)
	w.renderSQLDialog(c)
	w.renderConfirmDialog(c)
	w.sidebar.renderDialogs(c)
}
