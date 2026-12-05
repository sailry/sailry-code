package desktop

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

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
	list      ui.ListState
	selected  int
	selection ui.Selection[int]
	revision  string
	page      int
	rowIDs    []string
}

func newDBTableState() *dbTableState {
	return &dbTableState{selected: -1}
}

func (s *dbTableState) sync(revision string, page, count int, rowIDs []string, first int) {
	if s.revision != revision || s.page != page {
		retained := map[string]struct{}{}
		for index := range s.selection.All() {
			abs := index + s.page*dbPageSize
			if abs >= 0 && abs < len(s.rowIDs) {
				retained[s.rowIDs[abs]] = struct{}{}
			}
		}
		s.selected = -1
		s.selection.Clear()
		for i := 0; i < count && first+i < len(rowIDs); i++ {
			if _, ok := retained[rowIDs[first+i]]; ok {
				s.selection.Add(i)
				if s.selected < 0 {
					s.selected = i
				}
			}
		}
		s.list = ui.ListState{Columns: s.list.Columns}
		s.revision = revision
		s.page = page
	}
	s.rowIDs = rowIDs
	s.list.Selected = &s.selected
	s.list.Selection = &s.selection
}

func (s *dbTableState) selectedIndices(first int, fallbackRow int) []int {
	if s.selection.Has(fallbackRow - first) {
		var out []int
		for index := range s.selection.All() {
			out = append(out, index+first)
		}
		slices.Sort(out)
		if len(out) > 0 {
			return out
		}
	}
	if fallbackRow >= 0 {
		return []int{fallbackRow}
	}
	return nil
}

func (w *dbWorkspace) renderResults(c *ui.Context) {
	p := theme.Of(c)
	result := w.result
	var columns []string
	var allRows [][]protocol.DatabaseValue
	if result != nil {
		columns = result.Columns
		allRows = result.Rows
	}
	totalRows := len(allRows)
	pages := max(1, int(math.Ceil(float64(totalRows)/float64(dbPageSize))))
	if w.page >= pages {
		w.page = pages - 1
	}
	first := w.page * dbPageSize
	count := min(dbPageSize, max(0, totalRows-first))

	revision := strconv.FormatUint(w.epoch, 10)
	w.resultsTable.sync(revision, w.page, count, nil, first)

	runningQuery := w.pending != nil && !w.pending.unknown && !w.sqlOpen && w.pending.commandKind == "query_database"
	historyLabel := i18n.T(c, "db_history")
	if len(w.logs) > 0 {
		historyLabel = fmt.Sprintf("%s (%d)", historyLabel, len(w.logs))
	}

	ui.Column(c.Key("db-results")).Fill().MinHeight(0).MinWidth(0).Children(func() {
		// Results table area (modern flat: no borders, no zebra stripes, 36px rows)
		tableBox := ui.Column(c.Key("table-wrap")).Grow(1).FillWidth().MinHeight(0).MinWidth(0)
		if len(columns) > 0 {
			kit.TableFlush(c, tableBox)
		}
		tableBox.Children(func() {
			if len(columns) > 0 {
				defs := make([]ui.TableColumn, len(columns))
				for i, title := range columns {
					defs[i] = ui.TableColumn{
						Title:    title,
						ID:       strconv.Itoa(i),
						Width:    180,
						MinWidth: 16,
						MaxWidth: 4096,
					}
				}
				w.resultsTable.list.HeaderCell = func(cell ui.Element, _ int) {
					cell.FontSize(kit.CaptionFont).TextColor(p.MutedForeground)
				}
				w.resultsTable.list.CellMenu = func(m *ui.Menu, row, col int) {
					absRow := first + row
					w.buildResultRowMenu(c, m, absRow, col, first)
				}

				area := ui.Themed(c.Key("table-area"), theme.Neutral(c)).Background(ui.Transparent).FillWidth().MinHeight(0)
				if count > 0 {
					area.Grow(1)
				} else {
					area.Height(dbTableHeadHeight + 1).Shrink(0)
				}
				var tbl ui.Element
				area.Children(func() {
					tbl = ui.Table(c.Key("database-results"), &w.resultsTable.list, defs, count, func(row, col int) {
						absRow := first + row
						var val protocol.DatabaseValue
						if absRow < len(allRows) && col < len(allRows[absRow]) {
							val = allRows[absRow][col]
						}
						text := formatCell(val)
						cell := kit.TableCell(c, dbTableRowHeight, row+1 == count).Tooltip(text)
						cell.Children(func() {
							color := p.Foreground
							if val.Kind == "null" {
								color = p.MutedForeground
							}
							ui.Text(c, text).FontSize(kit.RowFont).FontFeatures("tnum").TextColor(color).SingleLine()
						})
					}).Grow(1).FillWidth()
				})
				if count > 0 && tbl.Shortcut(ui.Cmd, ui.KeyC) {
					var selected []int
					for idx := range w.resultsTable.selection.All() {
						selected = append(selected, first+idx)
					}
					slices.Sort(selected)
					if len(selected) == 0 && w.resultsTable.selected >= 0 {
						selected = []int{first + w.resultsTable.selected}
					}
					w.copyResultRows(selected)
				}
			}
			if count == 0 {
				ui.Column(c.Key("empty")).Grow(1).FillWidth().MinHeight(0).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					kit.Result(c, kit.ResultProps{
						Icon:  icons.Table,
						Title: i18n.T(c, "db_data_empty"),
					})
				})
			}
		})

		// Unified 40px bottom status/action bar
		ui.Box(c.Key("db-results-footer-sep")).FillWidth().Height(1).Shrink(0).Background(p.Border)
		ui.Row(c.Key("db-results-footer")).Height(40).FillWidth().Shrink(0).PaddingX(12).Gap(8).
			AlignItems(ui.Center).Children(func() {
			if len(columns) > 0 {
				ui.Text(c, i18n.T(c, "db_rows", "count", totalRows)).FontSize(kit.RowFont).FontFeatures("tnum").
					TextColor(p.MutedForeground).SingleLine().Shrink(0)
				if result != nil && result.Truncated {
					ui.Text(c, i18n.T(c, "db_truncated")).FontSize(kit.CaptionFont).TextColor(p.MutedForeground).
						Padding(2, 8).Radius(p.Radius).Background(p.Muted).SingleLine().Shrink(0)
				}
			}
			if runningQuery {
				w.renderQueryActionButton(c, "footer-query-action", true)
			}
			ui.Box(c).Grow(1).MinWidth(0)
			if len(columns) > 0 && pages > 1 {
				renderPagination(c, "db-pages", w.page+1, pages, 3, func(nextPage int) {
					w.page = nextPage - 1
				})
			}
			histBtn := kit.GhostLook(c, ui.ButtonBase(c.Key("db-history-toggle")).Label(historyLabel).
				Height(28).PaddingX(8).Gap(6).Radius(p.Radius).Center().Shrink(0).Cursor(ui.CursorPointer), w.historyOpen)
			histBtn.Children(func() {
				ui.Icon(c, icons.Clock).FontSize(14).Shrink(0)
				ui.Text(c, historyLabel).FontSize(kit.RowFont).SingleLine()
			})
			histBtn.OnClick(func() {
				w.historyOpen = !w.historyOpen
			})

			newQueryLabel := i18n.T(c, "db_new_query")
			newBtn := kit.GhostLook(c, ui.ButtonBase(c.Key("db-new-query")).Label(newQueryLabel).
				Height(28).PaddingX(8).Gap(6).Radius(p.Radius).Center().Shrink(0).Disabled(w.locked()).Cursor(ui.CursorPointer), false)
			newBtn.Children(func() {
				ui.Icon(c, icons.Plus).FontSize(14).Shrink(0)
				ui.Text(c, newQueryLabel).FontSize(kit.RowFont).SingleLine()
			})
			newBtn.OnClick(func() {
				if !w.locked() && w.openedProfile() != nil && w.catalog != nil {
					w.openSQLDialog(nil, w.catalog.database)
				}
			})
		})
	})
}

func (w *dbWorkspace) buildResultRowMenu(c *ui.Context, m *ui.Menu, absRow, col, first int) {
	if w.result == nil || absRow < 0 || absRow >= len(w.result.Rows) || !w.validOrigin(w.origin) {
		return
	}
	indices := w.resultsTable.selectedIndices(first, absRow)
	hasTable := w.origin != nil && w.origin.table != nil
	writable := hasTable && !w.origin.profile.ReadOnly && !w.locked()

	if m.Item(i18n.T(c, "db_copy_cell")).Chosen() {
		if col >= 0 && col < len(w.result.Rows[absRow]) {
			w.writeClipboard(formatCell(w.result.Rows[absRow][col]))
		}
	}
	if m.Item(i18n.T(c, "db_copy_row")).Chosen() {
		w.copyResultRows(indices)
	}
	if m.Item(i18n.T(c, "db_copy_query")).Chosen() {
		w.writeClipboard(w.origin.sql)
	}
	m.Separator()
	if m.Item(i18n.T(c, "db_copy_insert")).Disabled(!hasTable).Chosen() {
		w.copyResultSQL(indices, "insert")
	}
	if m.Item(i18n.T(c, "db_copy_update")).Disabled(!hasTable).Chosen() {
		w.copyResultSQL(indices, "update")
	}
	if m.Item(i18n.T(c, "db_copy_delete")).Disabled(!hasTable).Chosen() {
		w.copyResultSQL(indices, "delete")
	}
	m.Separator()
	if m.Item(i18n.T(c, "db_edit_row_sql")).Disabled(!hasTable || len(indices) != 1 || w.locked()).Chosen() {
		w.editResultRowSQL(indices)
	}
	if m.Item(i18n.T(c, "db_delete_row")).Danger().Disabled(!writable).Chosen() {
		w.confirmDeleteResultRows(c, indices)
	}
}

func (w *dbWorkspace) renderHistory(c *ui.Context) {
	p := theme.Of(c)
	entries := w.historyEntries()
	total := len(entries)
	pages := max(1, int(math.Ceil(float64(total)/float64(dbPageSize))))
	if w.historyPage >= pages {
		w.historyPage = pages - 1
	}
	first := w.historyPage * dbPageSize
	count := min(dbPageSize, max(0, total-first))

	rowIDs := make([]string, total)
	for i, e := range entries {
		rowIDs[i] = e.id
	}
	w.historyTable.sync(w.historyRevision(), w.historyPage, count, rowIDs, first)

	// Directly shows modern flat table without redundant "History ×" sub-header row
	ui.Column(c.Key("database-history-panel")).Fill().MinHeight(0).MinWidth(0).Children(func() {
		tableBox := ui.Column(c.Key("database-history")).Grow(1).FillWidth().MinHeight(0).MinWidth(0)
		kit.TableFlush(c, tableBox)
		tableBox.Children(func() {
			defs := []ui.TableColumn{
				{Title: i18n.T(c, "db_sql_tab"), ID: "sql", Width: 0, MinWidth: 200, MaxWidth: 4096},
				{Title: i18n.T(c, "db_log_result"), ID: "result", Width: 140, MinWidth: 80, MaxWidth: 400},
				{Title: i18n.T(c, "db_log_duration"), ID: "duration", Width: 84, MinWidth: 64, MaxWidth: 200, Align: ui.End},
			}
			w.historyTable.list.HeaderCell = func(cell ui.Element, _ int) {
				cell.FontSize(kit.CaptionFont).TextColor(p.MutedForeground)
			}
			w.historyTable.list.CellMenu = func(m *ui.Menu, row, _ int) {
				abs := first + row
				if abs < 0 || abs >= len(entries) {
					return
				}
				entry := entries[abs]
				if m.Item(i18n.T(c, "db_copy_query")).Chosen() {
					w.writeClipboard(entry.sql)
				}
				if m.Item(i18n.T(c, "db_open_sql")).Disabled(w.locked()).Chosen() {
					text := entry.sql
					w.openSQLDialog(&text, entry.database)
				}
			}

			area := ui.Themed(c.Key("hist-table-area"), theme.Neutral(c)).Background(ui.Transparent).FillWidth().MinHeight(0)
			if count > 0 {
				area.Grow(1)
			} else {
				area.Height(dbTableHeadHeight + 1).Shrink(0)
			}
			var tbl ui.Element
			area.Children(func() {
				tbl = ui.Table(c.Key("database-history-table"), &w.historyTable.list, defs, count, func(row, col int) {
					abs := first + row
					entry := entries[abs]
					statusText, isErr := w.formatLogStatus(c, entry)
					durText := ""
					if entry.hasElapsed {
						durText = fmt.Sprintf("%.2fs", entry.elapsedSec)
					}
					tip := time.UnixMilli(entry.timestampMs).Format("15:04:05") + "\n" + entry.sql
					if entry.summary != nil && entry.summary.fault != nil && entry.summary.fault.Message != "" {
						tip += "\n" + entry.summary.fault.Message
					}
					cell := kit.TableCell(c, dbTableRowHeight, row+1 == count).Tooltip(tip)
					if col == 2 {
						cell.AlignItems(ui.End)
					}
					cell.Children(func() {
						switch col {
						case 0:
							ui.Text(c, entry.sql).FontSize(kit.RowFont).TextColor(p.Foreground).SingleLine()
						case 1:
							tone := p.Foreground
							if isErr {
								tone = p.Warning
							}
							ui.Text(c, statusText).FontSize(kit.RowFont).FontFeatures("tnum").TextColor(tone).SingleLine()
						case 2:
							ui.Text(c, durText).FontSize(kit.RowFont).FontFeatures("tnum").TextColor(p.MutedForeground).SingleLine()
						}
					})
				}).Grow(1).FillWidth()
			})
			if count == 0 {
				ui.Column(c.Key("hist-empty")).Grow(1).FillWidth().MinHeight(0).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					kit.Result(c, kit.ResultProps{
						Icon:  icons.Clock,
						Title: i18n.T(c, "db_history_empty"),
					})
				})
				return
			}
			tbl.OnChange(func() {
				if w.historyTable.selected >= 0 && first+w.historyTable.selected < len(entries) {
					w.selectedLog = entries[first+w.historyTable.selected].id
				} else {
					w.selectedLog = ""
				}
			})
			if tbl.Submitted() && w.historyTable.selected >= 0 && first+w.historyTable.selected < len(entries) {
				entry := entries[first+w.historyTable.selected]
				if !w.locked() {
					text := entry.sql
					w.openSQLDialog(&text, entry.database)
				}
			}
			if tbl.Shortcut(ui.Cmd, ui.KeyC) && w.historyTable.selected >= 0 && first+w.historyTable.selected < len(entries) {
				w.writeClipboard(entries[first+w.historyTable.selected].sql)
			}
		})

		if len(w.logs) > dbPageSize {
			ui.Box(c.Key("db-history-footer-sep")).FillWidth().Height(1).Shrink(0).Background(p.Border)
			ui.Row(c.Key("db-history-footer")).Height(32).FillWidth().Shrink(0).AlignItems(ui.Center).Justify(ui.End).
				PaddingX(8).Children(func() {
				renderPagination(c, "db-history-pages", w.historyPage+1, pages, 2, func(nextPage int) {
					w.historyPage = nextPage - 1
				})
			})
		}
	})
}

func (w *dbWorkspace) formatLogStatus(c *ui.Context, entry *queryLogEntry) (string, bool) {
	if entry.summary != nil {
		if entry.summary.fault != nil {
			return i18n.T(c, "db_failed"), true
		}
		if entry.summary.hasResult {
			return i18n.T(c, "db_rows", "count", entry.summary.count), false
		}
		return i18n.T(c, "db_running"), false
	}
	if entry.pending != nil {
		if entry.pending.unknown {
			return i18n.T(c, "db_unknown"), true
		}
		if entry.pending.fault != nil {
			return i18n.T(c, "db_failed"), true
		}
	}
	return i18n.T(c, "db_running"), false
}

func (w *dbWorkspace) renderQueryActionButton(c *ui.Context, key string, small bool) {
	p := theme.Of(c)
	height := float32(32)
	fontSize := float32(14)
	if small {
		height = 28
		fontSize = 13
	}
	if w.pending != nil {
		if w.pending.unknown {
			label := i18n.T(c, "db_inspect")
			btn := kit.SecondaryLook(c, ui.ButtonBase(c.Key(key+"-inspect")).Label(label).Height(height).Disabled(w.pending.running))
			btn.Children(func() {
				ui.Icon(c, icons.RotateCw).FontSize(14).Shrink(0)
				ui.Text(c, label).FontSize(fontSize).SingleLine()
			})
			btn.OnClick(func() { w.checkPending() })
			return
		}
		label := i18n.T(c, "db_stop")
		btn := kit.SecondaryLook(c, ui.ButtonBase(c.Key(key+"-stop")).Label(label).Height(height))
		btn.Children(func() {
			ui.Icon(c, icons.Square).FontSize(14).Shrink(0)
			ui.Text(c, label).FontSize(fontSize).SingleLine()
		})
		btn.OnClick(func() { w.cancelPending() })
		return
	}
	label := i18n.T(c, "db_run")
	disabled := w.locked() || strings.TrimSpace(w.sqlDraft) == ""
	btn := kit.Primary(c.Key(key+"-run"), label, disabled).Height(height)
	btn.Children(func() {
		ui.Icon(c, icons.Play).FontSize(14).Shrink(0)
		ui.Text(c, label).FontSize(fontSize).SingleLine()
	})
	btn.OnClick(func() {
		_ = p
		w.runSQL()
	})
}

func renderPagination(c *ui.Context, key string, current, total, visible int, onChange func(int)) {
	if total <= 1 {
		return
	}
	ui.Row(c.Key(key)).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
		prev := kit.Ghost(c.Key("prev"), "‹", false).Label(i18n.T(c, "db_prev_page")).Height(26).PaddingX(6).Disabled(current <= 1)
		prev.Children(func() {
			ui.Text(c, "‹").FontSize(kit.RowFont).SingleLine()
		})
		prev.OnClick(func() { onChange(max(1, current-1)) })

		start := max(1, min(current-visible/2, total-visible+1))
		for page := start; page <= total && page < start+visible; page++ {
			pg := page
			label := strconv.Itoa(pg)
			btn := kit.Ghost(c.Key(pg), label, pg == current).Height(26).PaddingX(8)
			btn.Children(func() {
				ui.Text(c, label).FontSize(kit.RowFont).SingleLine()
			})
			btn.OnClick(func() { onChange(pg) })
		}

		next := kit.Ghost(c.Key("next"), "›", false).Label(i18n.T(c, "db_next_page")).Height(26).PaddingX(6).Disabled(current >= total)
		next.Children(func() {
			ui.Text(c, "›").FontSize(kit.RowFont).SingleLine()
		})
		next.OnClick(func() { onChange(min(total, current+1)) })
	})
}
