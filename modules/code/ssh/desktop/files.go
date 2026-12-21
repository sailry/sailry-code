package desktop

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type pathSegment struct {
	label string
	path  string
}

type fileClipboard struct {
	paths []string
	cut   bool
}

type sftpBrowser struct {
	profile       protocol.SshProfile
	path          string
	pathInput     string
	editing       bool
	needFocusPath bool
	entries       []protocol.FileEntry
	next          *protocol.SshCursor
	pending       bool
	errorKey      string
	revision      atomic.Int64
	generation    int
	closed        atomic.Bool

	selected    *ui.Set[string]
	selectedRow int
	clipboard   *fileClipboard
}

func newSFTPBrowser(profile protocol.SshProfile) *sftpBrowser {
	return &sftpBrowser{
		profile:     profile,
		path:        ".",
		pathInput:   ".",
		selectedRow: -1, selected: ui.NewSet[string](),
	}
}

func (b *sftpBrowser) close() {
	b.closed.Store(true)
}

func (b *sftpBrowser) isClosed() bool {
	return b.closed.Load()
}

func (b *sftpBrowser) currentRevision() int64 {
	return b.revision.Load()
}

func (b *sftpBrowser) advanceRevision() int64 {
	return b.revision.Add(1)
}

func remoteJoin(directory, name string) string {
	return strings.TrimRight(directory, "/") + "/" + name
}

func remoteParent(p string) string {
	if p == "/" {
		return "/"
	}
	idx := strings.LastIndex(p, "/")
	if idx < 0 {
		return "."
	}
	if idx == 0 {
		return "/"
	}
	return p[:idx]
}

func remoteBase(p string) string {
	if idx := strings.LastIndex(p, "/"); idx >= 0 {
		return p[idx+1:]
	}
	return p
}

func (b *sftpBrowser) segments() []pathSegment {
	absolute := strings.HasPrefix(b.path, "/")
	var segments []pathSegment
	cur := ""
	if absolute {
		segments = append(segments, pathSegment{label: "/", path: "/"})
		cur = "/"
	}
	for _, part := range strings.Split(b.path, "/") {
		if part == "" {
			continue
		}
		if cur != "" {
			cur = remoteJoin(cur, part)
		} else {
			cur = part
		}
		segments = append(segments, pathSegment{label: part, path: cur})
	}
	return segments
}

func (b *sftpBrowser) entryByPath(target string) (protocol.FileEntry, bool) {
	if remoteParent(target) != b.path {
		return protocol.FileEntry{}, false
	}
	base := remoteBase(target)
	for _, entry := range b.entries {
		if entry.Name == base {
			return entry, true
		}
	}
	return protocol.FileEntry{}, false
}

func (b *sftpBrowser) selectedPaths() []string {
	var paths []string
	for _, entry := range b.entries {
		full := remoteJoin(b.path, entry.Name)
		if b.selected.Has(full) {
			paths = append(paths, full)
		}
	}
	if len(paths) == 0 && b.selectedRow >= 0 && b.selectedRow < len(b.entries) {
		paths = append(paths, remoteJoin(b.path, b.entries[b.selectedRow].Name))
	}
	return paths
}

func (b *sftpBrowser) beginEditPath() {
	if b.editing || b.pending {
		return
	}
	b.editing = true
	b.pathInput = b.path
	b.needFocusPath = true
}

func (b *sftpBrowser) cancelEditPath() bool {
	if !b.editing {
		return false
	}
	b.editing = false
	b.pathInput = b.path
	b.needFocusPath = false
	return true
}

func formatFileSize(entry protocol.FileEntry) string {
	if entry.Kind == protocol.EntryKindDirectory {
		return "—"
	}
	n := float64(entry.Size)
	switch {
	case entry.Size < 1024:
		return fmt.Sprintf("%d B", entry.Size)
	case entry.Size < 1024*1024:
		return fmt.Sprintf("%.1f KB", n/1024)
	case entry.Size < 1024*1024*1024:
		return fmt.Sprintf("%.1f MB", n/(1024*1024))
	default:
		return fmt.Sprintf("%.2f GB", n/(1024*1024*1024))
	}
}

func formatFileMode(mode string) string {
	if mode == "" {
		return "—"
	}
	return mode
}

func formatFileModified(ms *uint64) string {
	if ms == nil || *ms == 0 {
		return "—"
	}
	return time.UnixMilli(int64(*ms)).Format("2006-01-02 15:04")
}

func validRemoteEntryName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	return !strings.ContainsAny(name, "/\\\x00")
}

func (p *sshPage) renderFilesPanel(c *ui.Context, b *sftpBrowser) {
	s := p.bindings()
	panel := ui.Column().Key("ssh-files-panel").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0), style.MinWidth(0))
	panel.OnFileDrop(func(dropped []string) {
		if len(dropped) > 0 && !p.locked() {
			p.uploadDroppedFiles(c, b.profile, b.path, dropped)
		}
	})
	panel.Children(func() {
		// Transfer completion can refresh this directory during editing.
		// Keep the native field mounted; only the toolbar actions become busy.
		editingPath := ui.NewMemo(func() bool { return s.files.Get().editing })
		ui.Dynamic(func() {
			editing := editingPath.Get()
			busy := func() bool { return s.files.Get().busy }
			locked := func() bool { return busy() || s.locked.Get() }
			atRoot := func() bool { return b.path == "" || b.path == "/" }

			ui.Row().Key("ssh-files-path").Style(style.Width(style.Fill), style.Height(40), style.Shrink(0), style.Padding(0, 8), style.Gap(4), style.Align(style.Center), style.BorderWidth(0, 0, 1, 0), style.BorderColor(func() style.Color { return theme.Of(c).Border })).Children(func() {
				kit.IconButton(c, icons.ArrowUp, i18n.T(c, "ssh_files_parent"), 26, false).Key("up").Style(style.Shrink(0)).Disabled(func() bool { return busy() || atRoot() }).OnClick(func() {
					if !b.pending && !atRoot() {
						p.loadBrowser(b, remoteParent(b.path), false)
					}
				})

				pathBox := ui.Row().Key("path-row").Style(style.Grow(1), style.MinWidth(0), style.Height(28), style.Padding(0, 4), style.Radius(func() float32 { return theme.Of(c).Radius }), style.Align(style.Center))
				if editing {
					pathBox.Children(func() {
						label := i18n.T(c, "ssh_remote_path")
						draft := draftValue(&b.pathInput)
						in := ui.TextInputBase(draft).Placeholder(label)
						in.Key("path-input").Style(style.Grow(1), style.FontSize(kit.RowFont), style.TextColor(func() style.Color { return theme.Of(c).Foreground }), style.PlaceholderColor(func() style.Color { return theme.Of(c).HeadingInk() })).Label(label)
						if b.needFocusPath {
							in.Focus()
							b.needFocusPath = false
						}
						in.OnSubmit(func() {
							if !b.pending {
								target := draft.Peek()
								b.editing = false
								p.loadBrowser(b, target, false)
							}
						})
						in.OnKey(func(ev ui.KeyEvent) bool {
							if ev.Key == ui.KeyEscape {
								defer p.publish()
								return b.cancelEditPath()
							}
							return false
						})
						in.OnFocusLeave(func() {
							if b.cancelEditPath() {
								p.publish()
							}
						})
					})
				} else {
					pathBox.OnClick(func() { b.beginEditPath(); p.publish() }).Children(func() {
						ui.Dynamic(func() {
							state := s.files.Get()
							segs := b.segments()
							labels := make([]string, len(segs))
							for i, seg := range segs {
								labels[i] = seg.label
							}
							kit.Breadcrumbs(c, "pathbar", labels, state.busy, func(idx int) {
								if !b.pending && idx >= 0 && idx < len(segs) {
									p.loadBrowser(b, segs[idx].path, false)
								}
							})
						})
					})
				}

				ui.Box().Style(style.Width(1), style.Height(16), style.Shrink(0), style.Margin(0, 4), style.Background(func() style.Color { return theme.Of(c).Border }))

				kit.IconButton(c, icons.Pencil, i18n.T(c, "settings_edit"), 26, false).Key("edit-path").Style(style.Shrink(0)).Disabled(busy).OnClick(func() { b.beginEditPath(); p.publish() })
				kit.IconButton(c, icons.Upload, i18n.T(c, "files_upload"), 26, false).Key("upload").Style(style.Shrink(0)).Disabled(locked).OnClick(func() {
					p.runFileAction(c, b, "upload", "")
				})
				kit.IconButton(c, icons.FolderPlus, i18n.T(c, "files_new_directory"), 26, false).Key("mkdir").Style(style.Shrink(0)).Disabled(locked).OnClick(func() {
					p.runFileAction(c, b, "new_directory", "")
				})
				kit.IconButton(c, icons.RotateCw, i18n.T(c, "refresh"), 26, false).Key("refresh").Style(style.Shrink(0)).Disabled(func() bool {
					state := s.files.Get()
					return state.busy || (state.revision == 0 && state.err == "")
				}).OnClick(func() {
					if !b.pending {
						p.loadBrowser(b, b.path, false)
					}
				})
				kit.IconButton(c, icons.Close, i18n.T(c, "close"), 26, false).Key("close").Style(style.Shrink(0)).OnClick(func() {
					if !p.hasTerminal() {
						p.releaseBrowser(b.profile.ID)
						return
					}
					p.sftpOpen = false
					p.publish()
				})
			})

		})
		// Body with flat table, empty/error states, context menu, and centered Busy overlay.
		bodyWrap := ui.Box().Key("ssh-files-body").Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.MinWidth(0))
		bodyWrap.ContextMenu(func(m *ui.Menu) {
			p.buildFileContextMenu(c, m, b, "")
		})
		bodyWrap.Children(func() {
			display := ui.NewMemo(func() string {
				state := s.files.Get()
				if len(b.entries) > 0 {
					return "table"
				}
				if state.err != "" {
					return state.err
				}
				if state.busy || state.revision == 0 {
					return "loading"
				}
				return "empty"
			})
			ui.Dynamic(func() {
				switch display.Get() {
				case "loading":
					ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill))
				case "table":
					ui.Dynamic(func() { p.renderFilesTable(c, b) })
				case "empty":
					ui.Column().Key("files-empty").Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						kit.Result(c, kit.ResultProps{Icon: icons.Folder, Title: i18n.T(c, "files_directory_empty")})
					})
				default:
					ui.Column().Key("files-failed").Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
						kit.Result(c, kit.ResultProps{Icon: icons.Folder, Title: i18n.T(c, b.errorKey)})
						kit.Ghost(c, i18n.T(c, "refresh"), false).Key("retry").Disabled(func() bool { return s.files.Get().busy }).OnClick(func() {
							p.loadBrowser(b, b.path, false)
						}).Children(func() {
							ui.Text(i18n.T(c, "refresh")).Style(style.FontSize(kit.RowFont), style.SingleLine(true))
						})
					})
				}
			})
			ui.Show(func() bool { return s.files.Get().busy }, func() {
				ui.Column().Key("ssh-files-loading").Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Background(func() style.Color { return theme.Of(c).Background.Alpha(0.55) }), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					kit.Loader(c, 24)
				})
			})
		})

		// Transfer progress jobs for this profile.
		// The job controls stay mounted while only the byte count changes.
		jobs := ui.NewMemoFunc(func() []transferSnapshot {
			var shown []transferSnapshot
			for _, job := range s.jobs.Get() {
				if job.Profile != b.profile.ID {
					continue
				}
				job.Copied, job.Size = 0, 0
				shown = append(shown, job)
			}
			return shown
		}, slices.Equal[[]transferSnapshot])
		ui.For(jobs, func(job transferSnapshot) protocol.RequestID { return job.ID }, func(job transferSnapshot) { ui.Dynamic(func() { p.renderTransferJob(c, job) }) })
	})
}

func (p *sshPage) renderFilesTable(c *ui.Context, b *sftpBrowser) {
	pal := theme.Of(c)
	cols := []ui.TableColumn{
		{ID: "name", Title: i18n.T(c, "ssh_col_name"), Width: 0, MinWidth: 240, Align: style.Start},
		{ID: "size", Title: i18n.T(c, "ssh_col_size"), Width: 88, Align: style.End},
		{ID: "mode", Title: i18n.T(c, "ssh_col_mode"), Width: 112, Align: style.Start},
		{ID: "modified", Title: i18n.T(c, "ssh_col_modified"), Width: 148, Align: style.End},
	}
	s := p.bindings()
	type fileRow struct {
		entry protocol.FileEntry
		path  string
		last  bool
	}
	rows := ui.NewMemoFunc(func() []fileRow {
		state := s.files.Get()
		items := make([]fileRow, len(b.entries))
		for i, entry := range b.entries {
			items[i] = fileRow{entry, remoteJoin(state.path, entry.Name), i+1 == len(b.entries)}
		}
		return items
	}, sameRecords[fileRow])
	frame := ui.Column().Key("ssh-files-table-frame").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0))
	kit.TableFlush(c, frame)
	frame.Children(func() {

		ui.Themed(theme.Neutral(c)).Key("neutral").Style(style.Background(style.Transparent), style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
			table := ui.Table(rows, func(r fileRow) string { return r.path }, cols, func(row fileRow, col int) {
				entry := row.entry
				cell := kit.TableCell(c, 36, row.last)
				if col == 1 || col == 3 {
					cell.Style(style.Align(style.End))
				}
				cell.Children(func() {
					switch col {
					case 0:
						dotfile := strings.HasPrefix(entry.Name, ".")
						icon := icons.File
						if entry.Kind == protocol.EntryKindDirectory {
							icon = icons.Folder
						}
						textColor := pal.Foreground
						if dotfile {
							textColor = pal.MutedForeground
						}
						ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(func() {
							ui.Icon(icon).Style(style.FontSize(15), style.Shrink(0), style.TextColor(pal.MutedForeground))
							ui.Text(entry.Name).Style(style.FontSize(kit.RowFont), style.TextColor(textColor), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
						})
					case 1:
						ui.Text(formatFileSize(entry)).Style(style.FontSize(kit.CaptionFont), style.FontFeatures("tnum"), style.TextColor(pal.MutedForeground), style.SingleLine(true))
					case 2:
						ui.Text(formatFileMode(entry.Mode)).Style(style.FontSize(kit.CaptionFont), style.Font("monospace"), style.FontFeatures("tnum"), style.TextColor(pal.MutedForeground), style.SingleLine(true))
					case 3:
						ui.Text(formatFileModified(entry.ModifiedMs)).Style(style.FontSize(kit.CaptionFont), style.FontFeatures("tnum"), style.TextColor(pal.MutedForeground), style.SingleLine(true))
					}
				})
			}).Style(style.Grow(1), style.Width(style.Fill)).SelectMany(b.selected).RowHeight(36)
			table.Key("ssh-files-table")
			table.HeaderCell(func(cell ui.Element, _ int) {
				cell.Style(style.FontSize(kit.CaptionFont), style.TextColor(pal.MutedForeground))
			})
			table.CellMenu(func(m *ui.Menu, row fileRow, _ int) { p.buildFileContextMenu(c, m, b, row.path) })
			table.Rows.EndReached(func(int) {
				if b.next != nil && !b.pending {
					p.loadBrowser(b, b.path, true)
				}
			})
			table.OnActivate(func(row fileRow) {
				if row.entry.Kind == protocol.EntryKindDirectory {
					p.loadBrowser(b, row.path, false)
				} else {
					p.previewRemoteFile(c, b.profile, row.path)
				}
			})
			table.OnShortcut(ui.Cmd, ui.KeyC, func() {
				if paths := b.selectedPaths(); len(paths) > 0 && p.services.WriteClipboard != nil {
					if err := p.services.WriteClipboard(strings.Join(paths, "\n")); err != nil {
						p.toast(c, "clipboard-error", "error", err.Error())
					}
				}
			})
		})
	})
}

func (p *sshPage) buildFileContextMenu(c *ui.Context, m *ui.Menu, b *sftpBrowser, target string) {
	locked := p.locked() || b.pending
	paths := b.selectedPaths()
	if target != "" && !slices.Contains(paths, target) {
		paths = []string{target}
	}
	hasTarget := len(paths) > 0
	canPaste := !locked && b.clipboard != nil && len(b.clipboard.paths) > 0
	canRename := !locked && len(paths) == 1 && target != ""

	m.Item(i18n.T(c, "files_new_file")).Disabled(locked).OnClick(func() {
		p.runFileAction(c, b, "new_file", target)
	})
	m.Item(i18n.T(c, "files_new_directory")).Disabled(locked).OnClick(func() {
		p.runFileAction(c, b, "new_directory", target)
	})
	m.Item(i18n.T(c, "files_upload")).Disabled(locked).OnClick(func() {
		p.runFileAction(c, b, "upload", target)
	})
	m.Item(i18n.T(c, "files_download")).Disabled(locked || !hasTarget).OnClick(func() {
		p.runFileAction(c, b, "download", target)
	})
	m.Separator()
	m.Item(i18n.T(c, "files_copy")).Disabled(locked || !hasTarget).OnClick(func() {
		p.runFileAction(c, b, "copy", target)
	})
	m.Item(i18n.T(c, "files_cut")).Disabled(locked || !hasTarget).OnClick(func() {
		p.runFileAction(c, b, "cut", target)
	})
	m.Item(i18n.T(c, "files_paste")).Disabled(!canPaste).OnClick(func() {
		p.runFileAction(c, b, "paste", target)
	})
	m.Item(i18n.T(c, "files_rename")).Disabled(!canRename).OnClick(func() {
		p.runFileAction(c, b, "rename", target)
	})
	m.Item(i18n.T(c, "settings_delete")).Danger().Disabled(locked || !hasTarget).OnClick(func() {
		p.runFileAction(c, b, "delete", target)
	})
	m.Separator()
	m.Item(i18n.T(c, "files_copy_path")).Disabled(!hasTarget).OnClick(func() {
		p.runFileAction(c, b, "copy_path", target)
	})
	m.Item(i18n.T(c, "refresh")).Disabled(locked).OnClick(func() {
		p.runFileAction(c, b, "refresh", target)
	})
}

func (p *sshPage) renderTransferJob(c *ui.Context, job transferSnapshot) {
	pal := theme.Of(c)
	ui.Column().Key("ssh-transfer-"+job.ID.String()).Style(style.Width(style.Fill), style.Shrink(0), style.Padding(8, 12), style.Gap(4), style.BorderWidth(1, 0, 0, 0), style.BorderColor(pal.Border)).Children(func() {
		ui.Text(job.Source).Style(style.FontSize(kit.CaptionFont), style.TextColor(pal.Foreground), style.SingleLine(true))
		if job.HasProgress {
			jobs := p.bindings().jobs
			ui.ProgressBar(func() float64 {
				for _, current := range jobs.Get() {
					if current.ID == job.ID && current.Size > 0 {
						return min(float64(current.Copied)/float64(current.Size), 1)
					}
				}
				return 1
			}).Key("progress").Style(style.Width(style.Fill), style.Height(4)).Label(i18n.T(c, "ssh_transfer"))
		}
		if job.CanReplace {
			ui.Text(i18n.T(c, "ssh_files_exists")).Style(style.FontSize(kit.CaptionFont), style.TextColor(pal.MutedForeground))
		}
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			if job.CanReplace {
				kit.Secondary(c, i18n.T(c, "ssh_files_replace")).Key("replace").OnClick(func() {
					p.handleTransferAction(c, job.ID, "replace")
				})
			}
			if job.CanCheck {
				kit.Secondary(c, i18n.T(c, "ssh_inspect")).Key("check").OnClick(func() {
					p.handleTransferAction(c, job.ID, "check")
				})
			}
			if job.CanStart {
				kit.Secondary(c, i18n.T(c, "ssh_retry")).Key("retry").OnClick(func() {
					p.handleTransferAction(c, job.ID, "start")
				})
			}
			closeLabel := i18n.T(c, "close")
			closeAction := "dismiss"
			if job.CanCancel {
				closeLabel = i18n.T(c, "settings_cancel")
				closeAction = "cancel"
			}
			kit.Ghost(c, closeLabel, false).Key("close").OnClick(func() {
				p.handleTransferAction(c, job.ID, closeAction)
			}).Children(func() {
				ui.Text(closeLabel).Style(style.FontSize(kit.CaptionFont), style.SingleLine(true))
			})
		})
	})
}

func sanitizeRemoteTargetDir(b *sftpBrowser, target string) string {
	if target == "" {
		return b.path
	}
	if entry, ok := b.entryByPath(target); ok && entry.Kind == protocol.EntryKindDirectory {
		return target
	}
	if dir := path.Dir(target); dir != "" && dir != "." {
		return dir
	}
	return remoteParent(target)
}
