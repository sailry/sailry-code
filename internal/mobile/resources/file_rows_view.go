package resources

import (
	"fmt"
	"path"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func (v *View) breadcrumb(c *ui.Context, folder string) {
	var parts []string
	if v.projectName != "" {
		parts = append(parts, v.projectName)
	}
	for _, tree := range v.trees {
		if tree["id"] == v.tree {
			name := path.Base(strings.ReplaceAll(wire.String(tree, "path"), "\\", "/"))
			if name != "" && name != "." && name != v.projectName {
				parts = append(parts, name)
			}
			break
		}
	}
	if v.sample != nil && len(parts) == 1 && v.project == "atlas" {
		parts = append(parts, "harbor-api")
	}
	root := len(parts)
	if folder != "" && folder != "." {
		parts = append(parts, strings.Split(folder, "/")...)
	}
	if len(parts) == 0 {
		return
	}
	t := &s.Palette
	viewport.Strip(c).Style(s.Height(44), s.MarginY(-7), s.Width(s.Fill), s.Shrink(0)).Children(func() {
		ui.Row().Style(s.Gap(6), s.Height(44), s.Align(s.Center)).Children(func() {
			for i, item := range parts {
				if i > 0 {
					ui.Icon(backIcon).Style(s.Size(14, 14), s.Pose(s.Transform{Rotate: 180}), s.TextColor(t.TextMuted))
				}
				if i == len(parts)-1 || len(parts) == root {
					ink := t.Accent
					if i >= root {
						ink = t.TextMuted
					}
					text(c, item, 14, ink)
					continue
				}
				// The project and worktree labels both refer to the browser root.
				dir := strings.Join(parts[root:max(root, i+1)], "/")
				ui.Box().Key(i).Style(s.Height(44), s.MinWidth(44), centered).Role(ui.RoleButton).Label(item).Disabled(v.signals.busy).OnClick(v.event(func() {
					v.directory(dir, nil)
				})).Children(func() { text(c, item, 14, t.Accent) })
			}
		})
	})
}
func fileGlyph(c *ui.Context, name string, dir bool) {
	t := &s.Palette
	if dir {
		tile(c, folderIcon, t.Accent)
		return
	}
	// Palette colors must be resolved before mixing. Only the icon changes
	// when the native theme switches, not the row or its hit target.
	ui.DynamicOn(c.Theme, func(theme *ui.Theme) { fileIconLabel(c, name, theme) })
}

func fileIconLabel(c *ui.Context, name string, t *ui.Theme) {
	ink := t.Accent
	purple := t.Accent.Mix(t.Danger, .30)
	ext := strings.ToUpper(strings.TrimPrefix(path.Ext(name), "."))
	switch ext {
	case "SVG", "PNG", "JPG", "JPEG", "WEBP", "GIF", "HEIC":
		tile(c, pictureIcon, purple)
		return
	case "MOD", "SUM":
		if name == "go.mod" || name == "go.sum" {
			ext = "GO"
			ink = t.Success
		}
	case "GO", "JS", "TS", "SH", "PY", "RS", "C", "CPP", "H", "CS":
		ink = t.Success
	case "MD", "CSS", "SQL", "PDF":
	case "YAML", "YML":
		ink = purple
		ext = "YML"
	case "JSON", "XML", "TOML":
		ink = purple
	default:
		ink = t.TextMuted
		ext = "TXT"
	}
	ui.Box().Style(s.Size(38, 40), s.Shrink(0), centered).Children(func() {
		ui.Icon(pageShape).Style(s.Size(36, 40), s.Position(s.Absolute), s.Left(1), s.Top(0), s.TextColor(ink.Alpha(.11)))
		ui.Icon(pageFold).Style(s.Size(36, 40), s.Position(s.Absolute), s.Left(1), s.Top(0), s.TextColor(ink.Alpha(.25)))
		text(c, ext, 12, ink).Style(s.MarginTop(6))
	})
}

func (v *View) fileRow(c *ui.Context, name, tag string, dir bool, tap func()) {
	t := &s.Palette
	ui.Row().Style(s.Width(s.Fill), s.Height(62), s.Align(s.Center), s.Gap(10), s.PaddingX(16)).Role(ui.RoleButton).Label(name).OnClick(v.event(tap)).Children(func() {
		fileGlyph(c, name, dir)
		text(c, name, 16, t.Text).Style(s.Grow(1), s.Basis(0), s.Ellipsis("…"))
		if !dir && tag != "" {
			text(c, tag, 14, t.TextMuted).Style(s.Shrink(0))
		}
		arrow(c)
	})
}

func (v *View) matchRows(c *ui.Context, rows *ui.Memo[*browserRows], count int) {
	if v.refreshFailed {
		note(c, i18n.T("resource_request_failed"))
		return
	}
	t := &s.Palette
	if v.matches["truncated"] == true || v.matches["partial"] == true {
		note(c, i18n.T("file_showing_partial_results"))
	}
	viewport.Frame(c).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(52), s.PaddingX(16), s.Align(s.Center), s.Gap(10)).Children(func() {
			text(c, v.treeName(), 14, t.TextMuted).Style(s.Grow(1), s.Basis(0), s.Ellipsis("…"))
			badge(c, i18n.Count("file_match_count", count), t.TextMuted)
		})
		if count == 0 {
			ui.Box().Style(s.Width(s.Fill), s.Grow(1), centered).Children(func() { note(c, i18n.T("file_no_matches")) })
			return
		}
		v.list.mount(c, count, func(i int) {
			type match struct {
				name, text, lineLabel string
				line                  int64
			}
			ui.DynamicOn(func() match {
				item := rows.Get().at(i)
				line, _ := wire.Integer(item["line_number"])
				return match{wire.String(item, "path"), strings.TrimSpace(wire.String(item, "line")), fmt.Sprint(item["line_number"]), line}
			}, func(hit match) {
				name := hit.name
				ui.Column().Style(s.Width(s.Fill)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Height(70), s.PaddingX(16), s.Gap(10), s.Align(s.Center)).Role(ui.RoleButton).Label(name).OnClick(v.event(func() {
						v.openFileAt(name, hit.line)
					})).Children(func() {
						fileGlyph(c, path.Base(name), false)
						ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(5)).Children(func() {
							text(c, name, 15, t.Text).Style(s.Width(s.Fill), s.Ellipsis("…"))
							line := hit.text
							spans := []ui.Span{colorSpan(hit.lineLabel+"  ", t.TextMuted)}
							if v.highlight != nil {
								if loc := v.highlight.FindStringIndex(line); loc != nil {
									spans = append(spans, colorSpan(line[:loc[0]], t.TextMuted), colorSpan(line[loc[0]:loc[1]], t.Accent))
									line = line[loc[1]:]
								}
							}
							spans = append(spans, colorSpan(line, t.TextMuted))
							ui.RichText(func() { ui.Spans(spans) }).Style(s.Font("monospace"), s.FontSize(14), s.Width(s.Fill), s.SingleLine(true), s.Ellipsis("…"))
						})
						arrow(c)
					})
					if i < count-1 {
						divider(c)
					}
				})
			})
		}).Style(s.Width(s.Fill), s.Grow(1), s.Basis(0))
	})
}
