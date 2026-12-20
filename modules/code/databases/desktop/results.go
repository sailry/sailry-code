package desktop

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	dbPageSize        = 50
	dbTableRowHeight  = 36
	dbTableHeadHeight = 32
)

type dbTableState struct {
	layout    *ui.Signal[ui.TableLayout]
	selected  *ui.Signal[string]
	selection *ui.Set[string]
}

func newDBTableState() *dbTableState {
	return &dbTableState{ui.NewSignalFunc(ui.TableLayout{}, ui.TableLayout.Equal), ui.NewSignal(""), ui.NewSet[string]()}
}

// Stable history IDs keep selection attached to the query as entries arrive.
// Result IDs include the query epoch so a new result cannot inherit a row.
func (t *dbTableState) retain(ids []string) {
	for _, id := range t.selection.PeekKeys() {
		if !slices.Contains(ids, id) {
			t.selection.Delete(id)
		}
	}
	if !slices.Contains(ids, t.selected.Peek()) {
		next := ""
		for _, id := range ids {
			if t.selection.PeekHas(id) {
				next = id
				break
			}
		}
		t.selected.Set(next)
	}
}

func (t *dbTableState) indices(ids []string, first, fallback int) []int {
	if fallback >= 0 && !t.selection.PeekHas(ids[fallback]) {
		return []int{first + fallback}
	}
	var out []int
	for i, id := range ids {
		if t.selection.PeekHas(id) {
			out = append(out, first+i)
		}
	}
	if len(out) == 0 {
		if i := slices.Index(ids, t.selected.Peek()); i >= 0 {
			return []int{first + i}
		}
	}
	return out
}

func (t *dbTableState) render(c *ui.Context, key string, ids []string, columns []ui.TableColumn, cell func(int, int), menu func(*ui.Menu, int, int), activate func(int), copyRows func()) {
	tableBox := ui.Column().Key(key+"-wrap").Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.MinWidth(0))
	if len(columns) > 0 {
		kit.TableFlush(c, tableBox)
	}
	tableBox.Children(func() {
		if len(columns) > 0 {
			area := ui.Themed(func() *ui.Theme { return theme.Neutral(c) }).Key(key+"-area").Style(s.Background(s.Transparent), s.Width(s.Fill), s.MinHeight(0))
			if len(ids) > 0 {
				area.Style(s.Grow(1))
			} else {
				area.Style(s.Height(dbTableHeadHeight+1), s.Shrink(0))
			}
			area.Children(func() {
				rows := make([]int, len(ids))
				for i := range rows {
					rows[i] = i
				}
				table := ui.Table(rows, func(i int) string { return ids[i] }, columns, cell).Columns(t.layout).Select(t.selected).SelectMany(t.selection).CellMenu(menu).RowHeight(dbTableRowHeight).HeaderCell(func(cell ui.Element, _ int) {
					cell.Style(s.FontSize(kit.CaptionFont), s.TextColor(func() s.Color { return theme.Of(c).MutedForeground }))
				}).Style(s.Grow(1), s.Width(s.Fill))
				table.Key(key)
				if activate != nil {
					table.OnActivate(activate)
				}
				if len(rows) > 0 {
					table.OnShortcut(ui.Cmd, ui.KeyC, copyRows)
				}
			})
		}
		if len(ids) == 0 {
			icon, title := icons.Table, "db_data_empty"
			if key == "database-history-table" {
				icon, title = icons.Clock, "db_history_empty"
			}
			ui.Column().Key("empty").Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Dynamic(func() { kit.Result(c, kit.ResultProps{Icon: icon, Title: i18n.T(c, title)}) })
			})
		}
	})
}

func (w *dbWorkspace) renderResults(c *ui.Context) {
	ui.Column().Key("db-results").Style(s.Size(s.Fill), s.MinHeight(0), s.MinWidth(0)).Children(func() {
		ui.DynamicOn(w.resultEpoch.Get, func(epoch uint64) {
			result := w.result
			var columns []ui.TableColumn
			var rows [][]protocol.DatabaseValue
			if result != nil {
				rows = result.Rows
				for i, title := range result.Columns {
					columns = append(columns, ui.TableColumn{Title: title, ID: strconv.Itoa(i), Width: 180, MinWidth: 16, MaxWidth: 4096})
				}
			}
			pages := max(1, (len(rows)+dbPageSize-1)/dbPageSize)
			ui.DynamicOn(w.resultPage.Get, func(page int) {
				first := min(page, pages-1) * dbPageSize
				ids := make([]string, min(dbPageSize, len(rows)-first))
				for i := range ids {
					ids[i] = fmt.Sprintf("%d:%d", epoch, first+i)
				}
				w.resultsTable.render(c, "database-results", ids, columns, func(row, col int) {
					var value protocol.DatabaseValue
					if col < len(rows[first+row]) {
						value = rows[first+row][col]
					}
					text := formatCellPreview(value)
					kit.TableCell(c, dbTableRowHeight, row+1 == len(ids)).Tooltip(text).Children(func() {
						ui.Text(text).Style(s.FontSize(kit.RowFont), s.FontFeatures("tnum"), s.TextColor(func() s.Color {
							p := theme.Of(c)
							if value.Kind == "null" {
								return p.MutedForeground
							}
							return p.Foreground
						}), s.SingleLine(true), s.Ellipsis("…"))
					})
				}, func(m *ui.Menu, row, col int) {
					w.buildResultRowMenu(c, m, first+row, col, w.resultsTable.indices(ids, first, row))
				}, nil, func() { w.copyResultRows(w.resultsTable.indices(ids, first, -1)) })
			})
			ui.Box().Key("db-results-footer-sep").Style(s.Width(s.Fill), s.Height(1), s.Shrink(0), s.Background(func() s.Color { return theme.Of(c).Border }))
			ui.Row().Key("db-results-footer").Style(s.Height(40), s.Width(s.Fill), s.Shrink(0), s.PaddingX(12), s.Gap(8), s.Align(s.Center)).Children(func() {
				if len(columns) > 0 {
					ui.Text(func() string { return i18n.T(c, "db_rows", "count", len(rows)) }).Style(s.FontSize(kit.CaptionFont), s.FontFeatures("tnum"), s.TextColor(func() s.Color { return theme.Of(c).MutedForeground }), s.SingleLine(true), s.Shrink(0))
					if result.Truncated {
						ui.Text(func() string { return i18n.T(c, "db_truncated") }).Style(s.FontSize(kit.CaptionFont), s.TextColor(func() s.Color { return theme.Of(c).MutedForeground }), s.Padding(2, 8), s.Radius(func() float32 { return theme.Of(c).Radius }), s.Background(func() s.Color { return theme.Of(c).Muted }), s.SingleLine(true), s.Shrink(0))
					}
				}
				ui.Dynamic(func() {
					op := w.operation.Get()
					if op.kind == "query_database" && !op.unknown && !w.querying.Get() {
						w.renderQueryActionButton(c, "footer-query-action", true)
					}
				})
				ui.Box().Style(s.Grow(1), s.MinWidth(0))
				if len(columns) > 0 && pages > 1 {
					ui.DynamicOn(w.resultPage.Get, func(page int) {
						renderPagination(c, "db-pages", page+1, pages, 3, func(next int) { w.page = next - 1; w.changed(changeResults) })
					})
				}
				action := func(key, label string, icon *ui.SVG, selected bool) ui.Element {
					return kit.Ghost(c, label, selected).Key(key).Style(s.Height(28), s.PaddingX(8), s.Gap(6), s.Align(s.Center), s.Justify(s.Center), s.Shrink(0)).Children(func() {
						ui.Icon(icon).Style(s.FontSize(14), s.Shrink(0))
						ui.Text(label).Style(s.FontSize(kit.RowFont), s.SingleLine(true))
					})
				}
				ui.Dynamic(func() {
					action("db-history-toggle", i18n.T(c, "db_history"), icons.Clock, w.historyOpen.Peek()).OnClick(func() { w.historyOpen.Set(!w.historyOpen.Peek()) })
					action("db-new-query", i18n.T(c, "db_new_query"), icons.Plus, false).Disabled(w.lockedUI).OnClick(func() {
						if w.catalog != nil {
							w.openSQLDialog(nil, w.catalog.database)
						}
					})
				})
			})
		})
	})
}

func (w *dbWorkspace) buildResultRowMenu(c *ui.Context, m *ui.Menu, absRow, col int, indices []int) {
	result, origin := w.result, w.origin
	if result == nil || absRow < 0 || absRow >= len(result.Rows) || !w.validOrigin(origin) {
		return
	}
	hasTable := origin.table != nil
	m.Item(i18n.T(c, "db_copy_cell")).OnClick(func() {
		if col >= 0 && col < len(result.Rows[absRow]) {
			w.writeClipboard(formatCell(result.Rows[absRow][col]))
		}
	})
	m.Item(i18n.T(c, "db_copy_row")).OnClick(func() {
		if w.result == result {
			w.copyResultRows(indices)
		}
	})
	m.Item(i18n.T(c, "db_copy_query")).OnClick(func() { w.writeClipboard(origin.sql) })
	m.Separator()
	for _, kind := range []string{"insert", "update", "delete"} {
		m.Item(i18n.T(c, "db_copy_"+kind)).Disabled(!hasTable).OnClick(func() {
			if w.result == result {
				w.copyResultSQL(indices, kind)
			}
		})
	}
	m.Separator()
	m.Item(i18n.T(c, "db_edit_row_sql")).Disabled(!hasTable || len(indices) != 1 || w.locked()).OnClick(func() {
		if w.result == result {
			w.editResultRowSQL(indices)
		}
	})
	m.Item(i18n.T(c, "db_delete_row")).Danger().Disabled(!hasTable || origin.profile.ReadOnly || w.locked()).OnClick(func() {
		if w.result == result {
			w.confirmDeleteResultRows(c, indices)
		}
	})
}

func (w *dbWorkspace) historyPageRows(page int) ([]*queryLogEntry, []string, int) {
	all := w.historyEntries()
	pages := max(1, (len(all)+dbPageSize-1)/dbPageSize)
	first := min(page, pages-1) * dbPageSize
	entries := all[first:min(first+dbPageSize, len(all))]
	ids := make([]string, len(entries))
	for i, e := range entries {
		ids[i] = e.id
	}
	return entries, ids, pages
}

func (w *dbWorkspace) publishHistoryPage() {
	if w.historyTable.selected.Peek() != "" || len(w.historyTable.selection.PeekKeys()) > 0 {
		_, ids, _ := w.historyPageRows(w.historyPage)
		w.historyTable.retain(ids)
	}
	w.logPage.Set(w.historyPage)
}

func (w *dbWorkspace) renderHistory(c *ui.Context) {
	ui.Column().Key("database-history-panel").Style(s.Size(s.Fill), s.MinHeight(0), s.MinWidth(0)).Children(func() {
		// Completion updates change cells, not the scrollable table or its focus.
		type historyKey struct {
			revision              string
			page                  int
			sql, result, duration string
		}
		ui.DynamicOn(func() historyKey {
			w.historyVersion.Get()
			return historyKey{w.historyRevision(), w.logPage.Get(), i18n.T(c, "db_sql_tab"), i18n.T(c, "db_log_result"), i18n.T(c, "db_log_duration")}
		}, func(k historyKey) {
			entries, ids, pages := w.historyPageRows(k.page)
			page := min(k.page, pages-1)
			columns := []ui.TableColumn{{Title: k.sql, ID: "sql", MinWidth: 200, MaxWidth: 4096}, {Title: k.result, ID: "result", Width: 140, MinWidth: 80, MaxWidth: 400}, {Title: k.duration, ID: "duration", Width: 84, MinWidth: 64, MaxWidth: 200, Align: s.End}}
			activate := func(row int) { e := entries[row]; w.openSQLDialog(&e.sql, e.database) }
			w.historyTable.render(c, "database-history-table", ids, columns, func(row, col int) {
				entry := entries[row]
				tip := time.UnixMilli(entry.timestampMs).Format("15:04:05") + "\n" + entry.sql
				cell := kit.TableCell(c, dbTableRowHeight, row+1 == len(entries)).Tooltip(func() string {
					w.historyVersion.Get()
					if entry.summary != nil && entry.summary.fault != nil && entry.summary.fault.Message != "" {
						return tip + "\n" + entry.summary.fault.Message
					}
					return tip
				})
				if col == 2 {
					cell.Style(s.Align(s.End))
				}
				cell.Children(func() {
					base := s.Of(s.FontSize(kit.CaptionFont), s.SingleLine(true))
					switch col {
					case 0:
						ui.Text(entry.sql).Style(base, s.Font("monospace"), s.Ellipsis("…"), s.TextColor(func() s.Color { return theme.Of(c).Foreground }))
					case 1:
						type summary struct {
							status string
							failed bool
						}
						state := ui.NewMemo(func() summary {
							w.historyVersion.Get()
							status, failed := w.formatLogStatus(c, entry)
							return summary{status, failed}
						})
						ui.Text(func() string { return state.Get().status }).Style(base, s.FontFeatures("tnum"), s.TextColor(func() s.Color {
							p := theme.Of(c)
							if state.Get().failed {
								return p.Danger
							}
							return p.Foreground
						}))
					case 2:
						ui.Text(func() string {
							w.historyVersion.Get()
							if entry.hasElapsed {
								return fmt.Sprintf("%.2fs", entry.elapsedSec)
							}
							return ""
						}).Style(base, s.FontFeatures("tnum"), s.TextColor(func() s.Color { return theme.Of(c).MutedForeground }))
					}
				})
			}, func(m *ui.Menu, row, _ int) {
				m.Item(i18n.T(c, "db_copy_query")).OnClick(func() { w.writeClipboard(entries[row].sql) })
				m.Item(i18n.T(c, "db_open_sql")).Disabled(w.locked()).OnClick(func() { activate(row) })
			}, activate, func() {
				if i := slices.Index(ids, w.historyTable.selected.Peek()); i >= 0 {
					w.writeClipboard(entries[i].sql)
				}
			})
			ui.Watch(w.historyTable.selected.Get, func(id, _ string) { w.selectedLog = id })
			if pages > 1 {
				ui.Box().Key("db-history-footer-sep").Style(s.Width(s.Fill), s.Height(1), s.Shrink(0), s.Background(func() s.Color { return theme.Of(c).Border }))
				ui.Row().Key("db-history-footer").Style(s.Height(32), s.Width(s.Fill), s.Shrink(0), s.Align(s.Center), s.Justify(s.End), s.PaddingX(8)).Children(func() {
					renderPagination(c, "db-history-pages", page+1, pages, 2, func(next int) { w.historyPage = next - 1; w.publishHistoryPage() })
				})
			}
		})
	})
}

func (w *dbWorkspace) renderQueryActionButton(c *ui.Context, key string, small bool) {
	height := float32(32)
	if small {
		height = 28
	}
	if w.pending != nil {
		kit.SecondaryIcon(c, icons.Square, i18n.T(c, "db_stop")).Key(key + "-stop").Style(s.Height(height)).OnClick(w.cancelPending)
		return
	}
	label := i18n.T(c, "db_run")
	kit.Primary(c, label, false).Key(key + "-run").Style(s.Height(height)).Disabled(func() bool { return w.lockedUI.Get() || strings.TrimSpace(w.sqlText.Get()) == "" }).Children(func() {
		ui.Icon(icons.Play).Style(s.FontSize(14), s.Shrink(0))
		ui.Text(label).Style(s.FontSize(kit.RowFont), s.SingleLine(true))
	}).OnClick(w.runSQL)
}

func renderPagination(c *ui.Context, key string, current, total, visible int, onChange func(int)) {
	if total <= 1 {
		return
	}
	ui.Row().Key(key).Style(s.Gap(4), s.Align(s.Center), s.Shrink(0)).Children(func() {
		button := func(id any, text, label string, active, disabled bool, page int) {
			pad := float32(6)
			if text == label {
				pad = 8
			}
			kit.Ghost(c, label, active).Key(id).Style(s.Height(26), s.PaddingX(pad)).Disabled(disabled).Children(func() { ui.Text(text).Style(s.FontSize(kit.RowFont), s.SingleLine(true)) }).OnClick(func() { onChange(page) })
		}
		ui.Dynamic(func() { button("prev", "‹", i18n.T(c, "db_prev_page"), false, current <= 1, max(1, current-1)) })
		start := max(1, min(current-visible/2, total-visible+1))
		for page := start; page <= total && page < start+visible; page++ {
			label := strconv.Itoa(page)
			button(page, label, label, page == current, false, page)
		}
		ui.Dynamic(func() {
			button("next", "›", i18n.T(c, "db_next_page"), false, current >= total, min(total, current+1))
		})
	})
}
