package resources

import (
	"fmt"
	"path"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

var folderIcon = ui.MustParseSVG([]byte("<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='currentColor' stroke-width='1.8' stroke-linejoin='round'><path d='M3 7V6a2 2 0 0 1 2-2h5l3 3h6a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2Z'/></svg>"))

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
	t := c.Theme()
	viewport.Strip(c).Height(44).MarginY(-7).FillWidth().Shrink(0).Children(func() {
		ui.Row(c).Gap(6).Height(44).AlignItems(ui.Center).Children(func() {
			for i, item := range parts {
				if i > 0 {
					ui.Icon(c, backIcon).Size(14, 14).Rotate(180).TextColor(t.TextMuted)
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
				ui.Box(c.Key(i)).Height(44).MinWidth(44).Center().Role(ui.RoleButton).Label(item).Disabled(v.busy).OnClick(func() {
					v.directory(dir, nil)
				}).Children(func() { text(c, item, 14, t.Accent) })
			}
		})
	})
}

var (
	pageShape = ui.MustParseSVG([]byte(`<svg viewBox="0 0 36 40" xmlns="http://www.w3.org/2000/svg"><path fill="currentColor" d="M7 0H23L35 12V33Q35 40 28 40H7Q0 40 0 33V7Q0 0 7 0Z"/></svg>`))
	pageFold  = ui.MustParseSVG([]byte(`<svg viewBox="0 0 36 40" xmlns="http://www.w3.org/2000/svg"><path fill="currentColor" d="M23 0L35 12H27Q23 12 23 8Z"/></svg>`))
)

func fileGlyph(c *ui.Context, name string, dir bool) {
	t := c.Theme()
	if dir {
		tile(c, folderIcon, t.Accent)
		return
	}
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
	ui.Box(c).Size(38, 40).Shrink(0).Center().Children(func() {
		ui.Icon(c, pageShape).Size(36, 40).Absolute().Left(1).Top(0).TextColor(ink.Alpha(.11))
		ui.Icon(c, pageFold).Size(36, 40).Absolute().Left(1).Top(0).TextColor(ink.Alpha(.25))
		text(c, ext, 12, ink).MarginTop(6)
	})
}

func fileRow(c *ui.Context, name, tag string, dir bool, tap func()) {
	t := c.Theme()
	ui.Row(c).FillWidth().Height(62).AlignItems(ui.Center).Gap(10).PaddingX(16).Role(ui.RoleButton).Label(name).OnClick(tap).Children(func() {
		fileGlyph(c, name, dir)
		text(c, name, 16, t.Text).Grow(1).Basis(0).Ellipsis("…")
		if !dir && tag != "" {
			text(c, tag, 14, t.TextMuted).Shrink(0)
		}
		arrow(c)
	})
}

func (v *View) matchRows(c *ui.Context) {
	if v.refreshFailed {
		note(c, i18n.T("resource_request_failed"))
		return
	}
	t := c.Theme()
	list := wire.Objects(v.matches, "matches")
	if v.matches["truncated"] == true || v.matches["partial"] == true {
		note(c, i18n.T("file_showing_partial_results"))
	}
	viewport.Frame(c).Children(func() {
		ui.Row(c).FillWidth().Height(52).PaddingX(16).AlignItems(ui.Center).Gap(10).Children(func() {
			text(c, v.treeName(), 14, t.TextMuted).Grow(1).Basis(0).Ellipsis("…")
			badge(c, i18n.Count("file_match_count", len(list)), t.TextMuted)
		})
		if len(list) == 0 {
			ui.Box(c).FillWidth().Grow(1).Center().Children(func() { note(c, i18n.T("file_no_matches")) })
			return
		}
		viewport.List(c, &v.list, len(list), func(i int) {
			item := list[i]
			name := wire.String(item, "path")
			ui.Column(c).FillWidth().Children(func() {
				ui.Row(c).FillWidth().Height(70).PaddingX(16).Gap(10).AlignItems(ui.Center).Role(ui.RoleButton).Label(name).OnClick(func() {
					line, _ := wire.Integer(item["line_number"])
					v.openFileAt(name, line)
				}).Children(func() {
					fileGlyph(c, path.Base(name), false)
					ui.Column(c).Grow(1).Basis(0).Gap(5).Children(func() {
						text(c, name, 15, t.Text).FillWidth().Ellipsis("…")
						line := strings.TrimSpace(wire.String(item, "line"))
						spans := []ui.Span{{Text: fmt.Sprint(item["line_number"]) + "  ", Color: t.TextMuted}}
						if v.highlight != nil {
							if loc := v.highlight.FindStringIndex(line); loc != nil {
								spans = append(spans, ui.Span{Text: line[:loc[0]], Color: t.TextMuted}, ui.Span{Text: line[loc[0]:loc[1]], Color: t.Accent})
								line = line[loc[1]:]
							}
						}
						spans = append(spans, ui.Span{Text: line, Color: t.TextMuted})
						ui.RichText(c, spans...).Font("monospace").FontSize(14).FillWidth().SingleLine().Ellipsis("…")
					})
					arrow(c)
				})
				if i < len(list)-1 {
					divider(c)
				}
			})
		}).FillWidth().Grow(1).Basis(0)
	})
}
