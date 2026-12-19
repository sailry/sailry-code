//go:build !mygo1

package desktop

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"sync/atomic"
	"time"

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

	listState   ui.ListState
	selected    ui.Selection[string]
	selectedRow int
	clipboard   *fileClipboard
}

func newSFTPBrowser(profile protocol.SshProfile) *sftpBrowser {
	return &sftpBrowser{
		profile:     profile,
		path:        ".",
		pathInput:   ".",
		selectedRow: -1,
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
	if !b.editing || b.pending {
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
	pal := theme.Of(c)
	busy := b.pending
	locked := p.locked()
	loaded := b.currentRevision() > 0
	empty := len(b.entries) == 0
	atRoot := b.path == "" || b.path == "/"

	panel := ui.Column(c.Key("ssh-files-panel")).Fill().MinHeight(0).MinWidth(0)
	if dropped := panel.DroppedFiles(); len(dropped) > 0 && !locked {
		p.uploadDroppedFiles(c, b.profile, b.path, dropped)
	}
	panel.Children(func() {
		// Clean flush 40px toolbar.
		ui.Row(c.Key("ssh-files-path")).FillWidth().Height(40).Shrink(0).Padding(0, 8).Gap(4).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(pal.Border).Children(func() {
			kit.IconButton(c.Key("up"), icons.ArrowUp, i18n.T(c, "ssh_files_parent"), 26, false).
				Shrink(0).Disabled(busy || atRoot).OnClick(func() {
				if !b.pending && !atRoot {
					p.loadBrowser(b, remoteParent(b.path), false)
				}
			})

			pathBox := ui.Row(c.Key("path-row")).Grow(1).MinWidth(0).Height(28).Padding(0, 4).Radius(pal.Radius).AlignItems(ui.Center)
			if b.editing {
				pathBox.Children(func() {
					label := i18n.T(c, "ssh_remote_path")
					in := ui.TextInputBase(c.Key("path-input"), &b.pathInput).
						Grow(1).FontSize(kit.RowFont).TextColor(pal.Foreground).PlaceholderColor(pal.HeadingInk()).
						Label(label).Placeholder(label).Disabled(busy)
					if b.needFocusPath {
						in.Focus()
						b.needFocusPath = false
					}
					in.OnSubmit(func() {
						if !b.pending {
							target := b.pathInput
							b.editing = false
							p.loadBrowser(b, target, false)
						}
					})
					in.HandleInput(func(ev ui.InputEvent) bool {
						if ev.Kind == ui.InputKeyDown && ev.Key == ui.KeyEscape {
							return b.cancelEditPath()
						}
						return false
					})
					if in.FocusLeft() && b.editing && !b.pending {
						b.cancelEditPath()
					}
				})
			} else {
				segs := b.segments()
				labels := make([]string, len(segs))
				for i, seg := range segs {
					labels[i] = seg.label
				}
				pathBox.OnClick(func() { b.beginEditPath() }).Children(func() {
					kit.Breadcrumbs(c, "pathbar", labels, busy, func(idx int) {
						if !b.pending && idx >= 0 && idx < len(segs) {
							p.loadBrowser(b, segs[idx].path, false)
						}
					})
				})
			}

			ui.Box(c).Width(1).Height(16).Shrink(0).Margin(0, 4).Background(pal.Border)

			kit.IconButton(c.Key("edit-path"), icons.Pencil, i18n.T(c, "settings_edit"), 26, false).
				Shrink(0).Disabled(busy).OnClick(func() { b.beginEditPath() })
			kit.IconButton(c.Key("upload"), icons.Upload, i18n.T(c, "files_upload"), 26, false).
				Shrink(0).Disabled(busy || locked).OnClick(func() {
				p.runFileAction(c, b, "upload", "")
			})
			kit.IconButton(c.Key("mkdir"), icons.FolderPlus, i18n.T(c, "files_new_directory"), 26, false).
				Shrink(0).Disabled(busy || locked).OnClick(func() {
				p.runFileAction(c, b, "new_directory", "")
			})
			kit.IconButton(c.Key("refresh"), icons.RotateCw, i18n.T(c, "refresh"), 26, false).
				Shrink(0).Disabled(busy || (!loaded && b.errorKey == "")).OnClick(func() {
				if !b.pending {
					p.loadBrowser(b, b.path, false)
				}
			})
			kit.IconButton(c.Key("close"), icons.Close, i18n.T(c, "close"), 26, false).
				Shrink(0).OnClick(func() {
				if !p.hasTerminal() {
					p.releaseBrowser(b.profile.ID)
					return
				}
				p.sftpOpen = false
			})
		})

		// Body with flat table, empty/error states, context menu, and centered Busy overlay.
		bodyWrap := ui.Box(c.Key("ssh-files-body")).Grow(1).FillWidth().MinHeight(0).MinWidth(0)
		bodyWrap.ContextMenu(func(m *ui.Menu) {
			p.buildFileContextMenu(c, m, b, "")
		})
		bodyWrap.Children(func() {
			switch {
			case empty && !loaded && b.errorKey == "":
				ui.Box(c).Fill()
			case empty && b.errorKey != "":
				ui.Column(c.Key("files-failed")).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(8).Children(func() {
					kit.Result(c, kit.ResultProps{Icon: icons.Folder, Title: i18n.T(c, b.errorKey)})
					kit.Ghost(c.Key("retry"), i18n.T(c, "refresh"), false).Disabled(busy).OnClick(func() {
						p.loadBrowser(b, b.path, false)
					}).Children(func() {
						ui.Text(c, i18n.T(c, "refresh")).FontSize(kit.RowFont).SingleLine()
					})
				})
			case empty && !busy:
				ui.Column(c.Key("files-empty")).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					kit.Result(c, kit.ResultProps{Icon: icons.Folder, Title: i18n.T(c, "files_directory_empty")})
				})
			default:
				p.renderFilesTable(c, b)
			}

			if busy {
				ui.Column(c.Key("ssh-files-loading")).Absolute().Top(0).Left(0).Right(0).Bottom(0).
					Background(pal.Background.Alpha(0.55)).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					kit.Loader(c, 24)
				})
			}
		})

		// Transfer progress jobs for this profile.
		for _, job := range p.jobs {
			if job.Profile == b.profile.ID {
				p.renderTransferJob(c, job)
			}
		}
	})
}

func (p *sshPage) renderFilesTable(c *ui.Context, b *sftpBrowser) {
	pal := theme.Of(c)
	cols := []ui.TableColumn{
		{ID: "name", Title: i18n.T(c, "ssh_col_name"), Width: 0, MinWidth: 240, Align: ui.Start},
		{ID: "size", Title: i18n.T(c, "ssh_col_size"), Width: 88, Align: ui.End},
		{ID: "mode", Title: i18n.T(c, "ssh_col_mode"), Width: 112, Align: ui.Start},
		{ID: "modified", Title: i18n.T(c, "ssh_col_modified"), Width: 148, Align: ui.End},
	}
	b.listState.Key = func(row int) any {
		if row >= 0 && row < len(b.entries) {
			return remoteJoin(b.path, b.entries[row].Name)
		}
		return row
	}
	b.listState.Selected = &b.selectedRow
	b.listState.Selection = &b.selected
	b.listState.HeaderCell = func(cell ui.Element, _ int) {
		cell.FontSize(kit.CaptionFont).TextColor(pal.MutedForeground)
	}
	b.listState.CellMenu = func(m *ui.Menu, row, _ int) {
		target := ""
		if row >= 0 && row < len(b.entries) {
			target = remoteJoin(b.path, b.entries[row].Name)
		}
		p.buildFileContextMenu(c, m, b, target)
	}
	b.listState.EndReached = func(_ int) {
		if b.next != nil && !b.pending {
			p.loadBrowser(b, b.path, true)
		}
	}

	frame := ui.Column(c.Key("ssh-files-table-frame")).Fill().MinWidth(0).MinHeight(0)
	kit.TableFlush(c, frame)
	frame.Children(func() {
		var table ui.Element
		ui.Themed(c.Key("neutral"), theme.Neutral(c)).Background(ui.Transparent).Grow(1).FillWidth().MinHeight(0).Children(func() {
			table = ui.Table(c.Key("ssh-files-table"), &b.listState, cols, len(b.entries), func(row, col int) {
				entry := b.entries[row]
				cell := kit.TableCell(c, 36, row+1 == len(b.entries))
				if col == 1 || col == 3 {
					cell.AlignItems(ui.End)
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
						ui.Row(c).FillWidth().MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, icon).FontSize(15).Shrink(0).TextColor(pal.MutedForeground)
							ui.Text(c, entry.Name).FontSize(kit.RowFont).TextColor(textColor).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
						})
					case 1:
						ui.Text(c, formatFileSize(entry)).FontSize(kit.CaptionFont).FontFeatures("tnum").TextColor(pal.MutedForeground).SingleLine()
					case 2:
						ui.Text(c, formatFileMode(entry.Mode)).FontSize(kit.CaptionFont).Font("monospace").FontFeatures("tnum").TextColor(pal.MutedForeground).SingleLine()
					case 3:
						ui.Text(c, formatFileModified(entry.ModifiedMs)).FontSize(kit.CaptionFont).FontFeatures("tnum").TextColor(pal.MutedForeground).SingleLine()
					}
				})
			}).Grow(1).FillWidth()
		})

		if table.Submitted() && b.selectedRow >= 0 && b.selectedRow < len(b.entries) {
			entry := b.entries[b.selectedRow]
			target := remoteJoin(b.path, entry.Name)
			if entry.Kind == protocol.EntryKindDirectory {
				p.loadBrowser(b, target, false)
			} else {
				p.previewRemoteFile(c, b.profile, target)
			}
		}
		if table.Shortcut(ui.Cmd, ui.KeyC) {
			if paths := b.selectedPaths(); len(paths) > 0 && p.services.WriteClipboard != nil {
				if err := p.services.WriteClipboard(strings.Join(paths, "\n")); err != nil {
					p.toast(c, "clipboard-error", "error", err.Error())
				}
			}
		}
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

	if m.Item(i18n.T(c, "files_new_file")).Disabled(locked).Chosen() {
		p.runFileAction(c, b, "new_file", target)
	}
	if m.Item(i18n.T(c, "files_new_directory")).Disabled(locked).Chosen() {
		p.runFileAction(c, b, "new_directory", target)
	}
	if m.Item(i18n.T(c, "files_upload")).Disabled(locked).Chosen() {
		p.runFileAction(c, b, "upload", target)
	}
	if m.Item(i18n.T(c, "files_download")).Disabled(locked || !hasTarget).Chosen() {
		p.runFileAction(c, b, "download", target)
	}
	m.Separator()
	if m.Item(i18n.T(c, "files_copy")).Disabled(locked || !hasTarget).Chosen() {
		p.runFileAction(c, b, "copy", target)
	}
	if m.Item(i18n.T(c, "files_cut")).Disabled(locked || !hasTarget).Chosen() {
		p.runFileAction(c, b, "cut", target)
	}
	if m.Item(i18n.T(c, "files_paste")).Disabled(!canPaste).Chosen() {
		p.runFileAction(c, b, "paste", target)
	}
	if m.Item(i18n.T(c, "files_rename")).Disabled(!canRename).Chosen() {
		p.runFileAction(c, b, "rename", target)
	}
	if m.Item(i18n.T(c, "settings_delete")).Danger().Disabled(locked || !hasTarget).Chosen() {
		p.runFileAction(c, b, "delete", target)
	}
	m.Separator()
	if m.Item(i18n.T(c, "files_copy_path")).Disabled(!hasTarget).Chosen() {
		p.runFileAction(c, b, "copy_path", target)
	}
	if m.Item(i18n.T(c, "refresh")).Disabled(locked).Chosen() {
		p.runFileAction(c, b, "refresh", target)
	}
}

func (p *sshPage) renderTransferJob(c *ui.Context, job transferSnapshot) {
	pal := theme.Of(c)
	ui.Column(c.Key("ssh-transfer-"+job.ID.String())).FillWidth().Shrink(0).Padding(8, 12).Gap(4).
		BorderWidth(1, 0, 0, 0).BorderColor(pal.Border).Children(func() {
		ui.Text(c, job.Source).FontSize(kit.CaptionFont).TextColor(pal.Foreground).SingleLine()
		if job.HasProgress {
			frac := 1.0
			if job.Size > 0 {
				frac = min(max(float64(job.Copied)/float64(job.Size), 0), 1)
			}
			ui.Progress(c.Key("progress"), frac).FillWidth().Height(4).Label(i18n.T(c, "ssh_transfer"))
		}
		if job.CanReplace {
			ui.Text(c, i18n.T(c, "ssh_files_exists")).FontSize(kit.CaptionFont).TextColor(pal.MutedForeground)
		}
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			if job.CanReplace {
				kit.Secondary(c.Key("replace"), i18n.T(c, "ssh_files_replace")).OnClick(func() {
					p.handleTransferAction(c, job.ID, "replace")
				})
			}
			if job.CanCheck {
				kit.Secondary(c.Key("check"), i18n.T(c, "ssh_inspect")).OnClick(func() {
					p.handleTransferAction(c, job.ID, "check")
				})
			}
			if job.CanStart {
				kit.Secondary(c.Key("retry"), i18n.T(c, "ssh_retry")).OnClick(func() {
					p.handleTransferAction(c, job.ID, "start")
				})
			}
			closeLabel := i18n.T(c, "close")
			closeAction := "dismiss"
			if job.CanCancel {
				closeLabel = i18n.T(c, "settings_cancel")
				closeAction = "cancel"
			}
			kit.Ghost(c.Key("close"), closeLabel, false).OnClick(func() {
				p.handleTransferAction(c, job.ID, closeAction)
			}).Children(func() {
				ui.Text(c, closeLabel).FontSize(kit.CaptionFont).SingleLine()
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
