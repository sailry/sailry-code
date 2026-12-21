package desktop

import (
	"fmt"
	fixtures "github.com/sailry/sailry-harness/sdk/desktop/testing"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	files "github.com/sailry/sailry-code/modules/code/files/desktop"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// The editor labels each split diff's divider. The workspace's own handle
// is unnamed and can be vertical as well as horizontal.
func dividers(tt *ui.Tester) (n int) {
	for _, e := range tt.AccessAll() {
		if e.Role == ui.RoleSplitter && e.Name != "" && e.Bounds.H > handle {
			n++
		}
	}
	return n
}

// toggles are the diff layout buttons showing, by either of their names.
func toggles(tt *ui.Tester) (out []ui.AccessInfo) {
	for _, e := range tt.AccessAll() {
		if e.Role == ui.RoleButton && (e.Name == en("git_diff_side_by_side") || e.Name == en("git_diff_inline")) {
			out = append(out, e)
		}
	}
	return out
}

func splitSnapshotDiff(t *testing.T, tt *ui.Tester, split *bool) {
	t.Helper()
	if buttons := toggles(tt); *split || dividers(tt) != 0 || len(buttons) != 1 || buttons[0].Disabled || buttons[0].Name != en("git_diff_side_by_side") {
		t.Fatalf("expected a unified diff before switching layouts: split=%v dividers=%d buttons=%v", *split, dividers(tt), buttons)
	}
	clickRole(t, tt, ui.RoleButton, en("git_diff_side_by_side"), 0)
	tt.MoveTo(ui.Point{X: 8, Y: 400})
	if buttons := toggles(tt); !*split || dividers(tt) != 1 || len(buttons) != 1 || buttons[0].Name != en("git_diff_inline") {
		t.Fatalf("split=%v dividers=%d layout buttons=%v", *split, dividers(tt), buttons)
	}
}

func testDiffFooter(t *testing.T) {
	pr, tt := pageTester(t, Changes)
	clickRole(t, tt, ui.RoleTreeItem, "README.md", 0)
	split := false
	const width, height = 1100, 760
	tt2 := ui.NewTesterWith(func() {
		c := ui.Current()
		theme.Apply(c, "", theme.Light)
		fixtures.BindWorkspaceLayout(c, &split, nil)
		pageView(c, Changes, pr)
	}, width, height, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	t.Cleanup(tt2.Close)
	tt2.SetLocale("en")
	tt2.Frame()
	tt2.Frame()
	// The shell owns the tabs. The diff starts at the top of the document.
	text, ok := tt2.AccessNamed("New text")
	if !ok || text.Bounds.H <= 0 || text.Bounds.Y != 0 {
		t.Fatalf("the diff starts at %v (%v), under a toolbar's room", text.Bounds, ok)
	}
	edge := width - pr.view.side
	for _, e := range tt2.AccessAll() {
		if (e.Role == ui.RoleRadio || e.Role == ui.RoleTab) && e.Bounds.X < edge {
			t.Fatalf("a diff still has a choice of segments: %+v", e)
		}
	}
	// One button ends the footer, after the counts, one inset from the main
	// area's edge and centred in the bar.
	button := func() ui.AccessInfo {
		t.Helper()
		all := toggles(tt2)
		if len(all) != 1 {
			t.Fatalf("%d diff layout buttons: %q", len(all), tt2.Texts())
		}
		return all[0]
	}
	b := button()
	if b.Name != en("git_diff_side_by_side") || b.Disabled || b.Bounds.W != 24 || b.Bounds.H != 24 ||
		b.Bounds.X+b.Bounds.W != edge-kit.PanelInset || b.Bounds.Y != height-footer+1+float32(footer-1-24)/2 {
		t.Fatalf("the footer's button is %+v, want 24 square ending at %v", b, edge-kit.PanelInset)
	}
	var removed ui.Rect
	found := false
	for _, text := range tt2.Texts() {
		if r, ok := tt2.Find(text); ok && strings.HasPrefix(text, "−") && r.Y >= height-footer {
			removed, found = r, true
		}
	}
	if !found || removed.Y < height-footer || removed.X+removed.W > b.Bounds.X || b.Bounds.X-(removed.X+removed.W) > 12 {
		t.Fatalf("the counts end at %v (%v), the button starts at %v", removed, found, b.Bounds)
	}
	if n := dividers(tt2); n != 0 {
		t.Fatalf("the diff starts with %d sides divided", n)
	}
	press := func() {
		t.Helper()
		b := button().Bounds
		tt2.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
		tt2.Frame()
		tt2.Frame()
	}
	press()
	if n := dividers(tt2); n != 1 || !split || button().Name != en("git_diff_inline") {
		t.Fatalf("the button divides %d diffs (%v) and is named %q", n, split, button().Name)
	}
	// All changes is one document: one footer, one button, every file's
	// diff following it.
	clickRole(t, tt2, ui.RoleButton, en("git_diff"), 0)
	if pr.Git.Change() != allChanges {
		t.Fatalf("shown %q", pr.Git.Change())
	}
	if n := dividers(tt2); n < 2 {
		t.Fatalf("the whole diff divides %d of its files", n)
	}
	if b := button(); b.Bounds.X+b.Bounds.W != edge-kit.PanelInset || b.Bounds.Y != height-footer+1+float32(footer-1-24)/2 {
		t.Fatalf("All changes' button is at %v", b.Bounds)
	}
	press()
	if n := dividers(tt2); n != 0 || split || button().Name != en("git_diff_side_by_side") {
		t.Fatalf("the button leaves %d diffs divided (%v)", n, split)
	}
	// A commit's and a stash's documents end with the same footer; command
	// output and a file's editor show no diff and no button.
	file := native.GitDocumentFile{FileChange: pr.Data.Changes[0]}
	other := native.GitDocumentFile{FileChange: pr.Data.Changes[1]}
	for _, open := range []func() string{
		func() string {
			return pr.SetGitCommit("c0ffee", "Commit", "message", []native.GitDocumentFile{file, other}, false)
		},
		func() string { return pr.SetGitDiff("stash", "Stash", file) },
	} {
		id := open()
		pr.GitSelectionChanged()
		tt2.Frame()
		tt2.Frame()
		if b := button(); pr.Git.Change() != id || b.Bounds.X+b.Bounds.W != edge-kit.PanelInset {
			t.Fatalf("%s: the button is at %v", id, b.Bounds)
		}
	}
	pr.SetGitText("output", "Output", "done")
	pr.GitSelectionChanged()
	tt2.Frame()
	if all := toggles(tt2); len(all) != 0 {
		t.Fatalf("command output shows %d diff layout buttons", len(all))
	}
	_, files := pageTester(t, Files)
	if sites := files.StaticEffects(); len(sites) != 0 {
		t.Errorf("static effects in standalone Files preview: %v", sites)
	}
	if all := toggles(files); len(all) != 0 {
		t.Fatalf("the file viewer shows %d diff layout buttons", len(all))
	}
}

// viewTester shows a project's panel tabs at the panel's width, in English.
func viewTester(t *testing.T, width int, split *bool, share *float32) (*native.PanelState, *repository, *ui.Tester) {
	t.Helper()
	pr := viewOf(fixtures.PreviewProject(false))
	s := native.NewPreview(native.Assemble(Register, files.Register)).Panel
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		theme.Apply(c, "", theme.Light)
		fixtures.BindWorkspaceLayout(c, split, share)
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { fixtures.RenderWorkspacePanel(c, s, pr.Project) })
	}, float32(width), 772, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.Frame()
	return s, pr, tt
}

func testLayout(t *testing.T) {
	const height = 772
	access := func(t *testing.T, tt *ui.Tester, role ui.AccessRole, name string) ui.Rect {
		t.Helper()
		e, ok := tt.AccessByRole(role, name)
		if !ok {
			t.Fatalf("no %q: %q", name, tt.Texts())
		}
		return e.Bounds
	}
	text := func(t *testing.T, tt *ui.Tester, name string) ui.Rect {
		t.Helper()
		e, ok := tt.AccessNamed(name)
		if !ok {
			t.Fatalf("no %q: %q", name, tt.Texts())
		}
		return e.Bounds
	}
	// grip is the handle between a stacked list and its document.
	grip := func(tt *ui.Tester) (ui.Rect, bool) {
		for _, e := range tt.AccessAll() {
			if e.Role == ui.RoleSplitter && e.Bounds.W > e.Bounds.H {
				return e.Bounds, true
			}
		}
		return ui.Rect{}, false
	}
	show := func(tt *ui.Tester, s *native.PanelState, tab native.PanelTab) {
		s.Show(tab)
		tt.Frame()
		tt.Frame()
	}
	// At the panel's first width the list is above its document, both the
	// panel's full width; at 900 they sit side by side, the list at its own
	// width on the right.
	t.Run("StacksByWidth", func(t *testing.T) {
		split, share := false, float32(0)
		s, pr, tt := viewTester(t, 560, &split, &share)
		for _, o := range []struct {
			tab       native.PanelTab
			row, text string
		}{
			{native.PanelTab{Kind: Changes, ID: "README.md"}, "README.md", "New text"},
			{native.PanelTab{Kind: Files, ID: "sailry-go/go.mod"}, "go.mod", "Code editor"},
		} {
			tt.Resize(560, height)
			show(tt, s, o.tab)
			row, doc := access(t, tt, ui.RoleTreeItem, o.row), text(t, tt, o.text)
			line, ok := grip(tt)
			if !ok || line.X != 0 || line.W != 560 {
				t.Fatalf("%v at 560: the handle is %v (%v)", o.tab, line, ok)
			}
			maxStart := float32(16)
			if o.tab.Kind == Files {
				maxStart = 22 // go.mod sits one level below the root, past its guide.
			}
			if row.X > maxStart || row.X+row.W < 560-16 || row.Y+row.H > line.Y+handle/2 {
				t.Errorf("%v at 560: the list's row %v is not above the handle %v at full width", o.tab, row, line)
			}
			if doc.X != 0 || doc.W != 560 || doc.Y < line.Y+handle/2 {
				t.Errorf("%v at 560: the document %v is not under the handle %v at full width", o.tab, doc, line)
			}
			// The list is bounded: its share of the height at most.
			at := line.Y + line.H/2
			if o.tab.Kind == Files {
				// Files reserves the full height of its persistent grip.
				at = line.Y
			}
			if (o.tab.Kind == Files && at > ListShare*height+1) || (o.tab.Kind == Changes && at != height/2) || at < 3*rowHeight {
				t.Errorf("%v at 560: the list is %v high of %v", o.tab, at, height)
			}
			tt.Resize(900, height)
			tt.Frame()
			tt.Frame()
			row, doc = access(t, tt, ui.RoleTreeItem, o.row), text(t, tt, o.text)
			side := pr.view.side
			if o.tab.Kind == Files {
				side = float32(sideWidth)
			}
			if _, ok := grip(tt); ok {
				t.Errorf("%v at 900: the list is still stacked", o.tab)
			}
			if row.X < 900-side || doc.X != 0 || doc.W != 900-side-pairGap || doc.Y > 2*barHeight {
				t.Errorf("%v at 900: the row %v and the document %v are not side by side", o.tab, row, doc)
			}
		}
		// Short change lists leave the lower preview anchored at the bottom.
		s, pr, tt = viewTester(t, 560, &split, &share)
		pr.Data.Changes = pr.Data.Changes[:1]
		pr.view.nav.grouping, pr.view.nav.hierarchical = "none", false
		pr.changed(gitNavigation | gitChanges)
		tt.Resize(560, height)
		show(tt, s, native.PanelTab{Kind: Changes, ID: pr.Data.Changes[0].Path})
		tt.Advance(time.Second)
		tt.Frame()
		line, _ := grip(tt)
		if want := float32(height / 2); line.Y+handle/2 != want {
			t.Errorf("one change: the list is %v high, want %v", line.Y+handle/2, want)
		}
		if sites := tt.StaticEffects(); len(sites) != 0 {
			t.Errorf("static effects in flat list: %v", sites)
		}
	})
	t.Run("CommitPreview", func(t *testing.T) {
		split, share := false, float32(0)
		s, pr, tt := viewTester(t, 560, &split, &share)
		file := native.GitDocumentFile{FileChange: pr.Data.Changes[0]}
		id := pr.SetGitCommit("c0ffee", "Commit", "message", []native.GitDocumentFile{file}, false)
		show(tt, s, native.PanelTab{Kind: Changes, ID: id})
		button, ok := tt.AccessByRole(ui.RoleButton, file.Path)
		if !ok || button.Expanded || button.Bounds.Y < height-footer-52 || button.Bounds.X != gitRowInset+1 || button.Bounds.X+button.Bounds.W != 560-gitRowInset-1 {
			t.Fatalf("expected a collapsed, inset file just above the footer: %v", button.Bounds)
		}
		expand := access(t, tt, ui.RoleButton, en("git_expand_commit"))
		tt.MoveTo(ui.Point{X: expand.X + expand.W/2, Y: expand.Y + expand.H/2})
		tt.Frame()
		shot(t, tt, "git-commit-preview")
		clickRole(t, tt, ui.RoleButton, file.Path, 0)
		tt.Frame()
		if b, ok := tt.AccessByRole(ui.RoleButton, file.Path); !ok || !b.Expanded || b.Bounds.Y < height/2 {
			t.Fatalf("expanded preview crossed the midpoint or failed to open: %v", b.Bounds)
		}
		files := make([]native.GitDocumentFile, 30)
		for i := range files {
			files[i] = file
			files[i].Path = fmt.Sprintf("item-%02d.go", i)
		}
		show(tt, s, native.PanelTab{Kind: Changes, ID: pr.SetGitCommit("abcdef", "Large", "message", files, false)})
		first := access(t, tt, ui.RoleButton, files[0].Path)
		if first.Y < height/2 || first.Y > height/2+12 {
			t.Fatalf("long preview starts at %v", first)
		}
		tt.Scroll(ui.Point{X: 100, Y: height - 100}, 0, 240)
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
		if b, ok := tt.AccessByRole(ui.RoleButton, files[0].Path); ok && b.Bounds == first {
			t.Fatal("long preview did not scroll")
		}
		if len(toggles(tt)) != 1 || toggles(tt)[0].Bounds.Y < height-footer {
			t.Fatal("footer scrolled with preview")
		}
		if reads := tt.Untracked(); len(reads) != 0 {
			t.Errorf("untracked commit preview reads: %v", reads)
		}
	})
	// The layout follows the width as it was laid out, with a few DIPs of
	// slack once stacked.
	t.Run("Threshold", func(t *testing.T) {
		split, share := false, float32(0)
		s, _, tt := viewTester(t, stackBelow-1, &split, &share)
		show(tt, s, native.PanelTab{Kind: Changes, ID: "README.md"})
		stacked := func(width int) bool {
			tt.Resize(float32(width), height)
			tt.Frame()
			tt.Frame()
			_, ok := grip(tt)
			return ok
		}
		for _, o := range []struct {
			width int
			want  bool
		}{{stackBelow - 1, true}, {stackBelow + stackSlack - 1, true}, {stackBelow + stackSlack, false}, {stackBelow, false}, {stackBelow - 1, true}} {
			if got := stacked(o.width); got != o.want {
				t.Errorf("at %d the list is stacked %v, want %v", o.width, got, o.want)
			}
		}
	})
	// Dragging the handle gives the list more or less of the height, within
	// its bars and a few rows and the window's share; a double click is not
	// needed to come back, the share is the window's.
	t.Run("Divider", func(t *testing.T) {
		split, share := false, float32(0)
		s, _, tt := viewTester(t, 560, &split, &share)
		show(tt, s, native.PanelTab{Kind: Files, ID: "sailry-go/go.mod"})
		before, ok := grip(tt)
		if !ok || share != ListShare {
			t.Fatalf("no handle (%v), share %v", ok, share)
		}
		drag := func(dy float32) ui.Rect {
			at, _ := grip(tt)
			x, y := at.X+at.W/2, at.Y+at.H/2
			tt.Press(ui.Point{X: x, Y: y}, 0)
			tt.Frame()
			tt.MoveTo(ui.Point{X: x, Y: y + dy/2})
			tt.Frame()
			tt.MoveTo(ui.Point{X: x, Y: y + dy})
			tt.Frame()
			tt.Release(ui.Point{X: x, Y: y + dy})
			tt.Frame()
			tt.Frame()
			at, _ = grip(tt)
			return at
		}
		// Each pointer move starts at the previous laid-out height. Percent
		// lengths are quantized by the renderer, unlike the stored preference.
		mid, _ := style.Percent(100 * ((before.Y - 40) / height)).Resolve(height)
		wantShare := (mid - 40) / height
		wantY, _ := style.Percent(100 * wantShare).Resolve(height)
		if after := drag(-80); after.Y != wantY || share != wantShare || share >= ListShare {
			t.Fatalf("dragging up 80 moved the handle from %v to %v, share %v; want %v, share %v", before.Y, after.Y, share, wantY, wantShare)
		}
		if after := drag(-600); after.Y+handle/2 < filesLeast-1 || share < listShareMin {
			t.Fatalf("dragged to the top the list is %v high, share %v", after.Y+handle/2, share)
		}
		// Git caps the preview without rewriting the Files preference.
		kept := share
		show(tt, s, native.PanelTab{Kind: Changes, ID: "README.md"})
		if at, _ := grip(tt); share != kept || at.Y+handle/2 != height/2 {
			t.Fatalf("Git's list is %v high with share %v, kept %v", at.Y+handle/2, share, kept)
		}
	})
	// A stacked document is too narrow for two columns: the diff shows
	// unified whatever the window's choice, which stays, and the footer's
	// button is disabled and says why.
	t.Run("NarrowSplit", func(t *testing.T) {
		split, share := true, float32(0)
		s, _, tt := viewTester(t, 560, &split, &share)
		show(tt, s, native.PanelTab{Kind: Changes, ID: "README.md"})
		all := toggles(tt)
		if len(all) != 1 || !all[0].Disabled || all[0].Name != en("git_diff_side_by_side") || all[0].Description != en("git_diff_needs_width") {
			t.Fatalf("the narrow panel's button: %+v", all)
		}
		if n := dividers(tt); n != 0 || !split {
			t.Fatalf("the narrow panel divides %d diffs, the choice is %v", n, split)
		}
		b := all[0].Bounds
		tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
		tt.Frame()
		if !split {
			t.Fatal("the disabled button changed the window's choice")
		}
		tt.Resize(900, height)
		tt.Frame()
		tt.Frame()
		tt.Frame()
		all = toggles(tt)
		if len(all) != 1 || all[0].Disabled || all[0].Name != en("git_diff_inline") || dividers(tt) != 1 {
			t.Fatalf("at 900 the button is %+v and %d diffs are divided", all, dividers(tt))
		}
	})
}

// closeItems closes every open file and diff of the project and shows none.
func closeItems(pr *repository) {
	pr.Files.Show(pr.Files.File())
	pr.Git.Show(pr.Git.Change())
	for _, id := range slices.Clone(pr.Files.Open()) {
		pr.Files.Close(id)
	}
	for _, id := range slices.Clone(pr.Git.Open()) {
		pr.Git.Close(id)
	}
}

// An empty state standing for a document is centred both ways in the
// document's region: beside the list, or under it when stacked, never the
// whole panel and never at the region's top.
func testEmptyCentred(t *testing.T) {
	const height = 772
	grip := func(tt *ui.Tester) ui.Rect {
		t.Helper()
		for _, e := range tt.AccessAll() {
			if e.Role == ui.RoleSplitter && e.Bounds.H == handle && e.Bounds.W > handle {
				return e.Bounds
			}
		}
		t.Fatalf("no handle under the list: %q", tt.Texts())
		return ui.Rect{}
	}
	split, share := false, float32(0)
	s, pr, tt := viewTester(t, 560, &split, &share)
	for _, o := range []struct {
		tab  native.PanelTab
		key  string
		side float32
	}{
		{native.PanelTab{Kind: Changes}, "git_diff_empty", pr.view.side},
		{native.PanelTab{Kind: Files}, "file_empty", float32(sideWidth)},
	} {
		closeItems(pr)
		pr.GitSelectionChanged()
		tt.Resize(560, height)
		s.Tabs, s.Active = []native.PanelTab{o.tab}, o.tab
		s.Refresh()
		tt.Frame()
		tt.Frame()
		if o.tab.Kind == Files {
			if tt.HasText(en(o.key)) {
				t.Fatal("empty stacked file browser reserved a document area")
			}
			for _, entry := range tt.AccessAll() {
				if entry.Role == ui.RoleSplitter {
					t.Fatalf("unexpected empty file splitter: %v", entry.Bounds)
				}
			}
		} else {
			top := grip(tt).Y + handle/2
			fixtures.AssertCentered(t, tt, en(o.key), ui.Rect{Y: top, W: 560, H: height - top})
		}
		tt.Resize(900, height)
		tt.Frame()
		tt.Frame()
		fixtures.AssertCentered(t, tt, en(o.key), ui.Rect{W: 900 - o.side - pairGap, H: height})
	}
	// Shell tabs no longer take space inside the document.
	for _, o := range []struct {
		kind native.PanelKind
		key  string
	}{{Files, "file_empty"}, {Changes, "git_diff_empty"}} {
		pr, tt := pageTester(t, o.kind)
		closeItems(pr)
		pr.GitSelectionChanged()
		tt.Frame()
		tt.Frame()
		side := float32(sideWidth)
		if o.kind == Changes {
			side = pr.view.side
		}
		fixtures.AssertCentered(t, tt, en(o.key), ui.Rect{W: 1100 - side, H: 760})
	}
}

func demoPanel(t *testing.T, mode theme.Mode, split *bool) (*native.PanelState, *repository, *ui.Tester) {
	t.Helper()
	pr := viewOf(fixtures.PreviewProject(true))
	s := native.NewPreview(native.Assemble(Register, files.Register)).Panel
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		theme.Apply(c, "", mode)
		fixtures.BindWorkspaceLayout(c, split, nil)
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(func() style.Color { return theme.Of(c).Background })).Children(func() { fixtures.RenderWorkspacePanel(c, s, pr.Project) })
	}, 560, 772, ui.TesterOptions{Dark: mode == theme.Dark, Preferences: ui.Preferences{ReduceTransparency: true}})
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.SetScale(2)
	return s, pr, tt
}

func TestChangeTreeViewport(t *testing.T) {
	for _, mode := range []theme.Mode{theme.Light, theme.Dark} {
		t.Run(map[theme.Mode]string{theme.Light: "light", theme.Dark: "dark"}[mode], func(t *testing.T) {
			split := false
			s, pr, tt := demoPanel(t, mode, &split)
			var sent []GitAction
			pr.Actions = &Actions{Git: func(_ *ui.Context, a GitAction) { sent = append(sent, a) }}
			pr.SetGitState(GitState{Known: true, Kind: "repository", Head: true})
			s.Show(native.PanelTab{Kind: Changes, ID: "internal/booking/reserve.go"})
			tt.Frame()
			tt.Frame()
			label := en("git_commit_message")
			msg, ok := tt.AccessNamed(label)
			if !ok {
				t.Fatal("missing commit editor")
			}
			var more ui.Rect
			for _, e := range tt.AccessAll() {
				if e.Role == ui.RoleMenuButton && e.Name == en("more") && e.Bounds.Y >= msg.Bounds.Y {
					more = e.Bounds
				}
			}
			if more.W == 0 {
				t.Fatal("missing commit menu button")
			}
			// The last folder's checkbox used to paint through this corner.
			at := ui.Point{X: more.X + more.W - 8, Y: more.Y + more.H - 8}
			// The inset above the button must stay clear across its width.
			img := tt.Image()
			y := int(2 * (more.Y - 3))
			for x := int(2 * more.X); x < int(2*(more.X+more.W)); x++ {
				if img.RGBAAt(x, y) != img.RGBAAt(int(2*more.X), y) {
					t.Errorf("tree painted into the commit inset at pixel (%d,%d)", x, y)
					break
				}
			}
			tt.ClickAt(at)
			tt.Frame()
			if !tt.HasText(en("git_commit_amend")) || len(sent) != 0 {
				t.Errorf("commit dropdown did not receive click: actions=%v", sent)
			}
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
			tt.ClickAt(ui.Point{X: msg.Bounds.X + 50, Y: msg.Bounds.Y + 16})
			tt.Type("draft")
			tt.Frame()
			if !tt.Focused(label) || pr.view.commit != "draft" {
				t.Fatal("click did not focus the commit editor")
			}
			scroll := func() {
				t.Helper()
				tree, ok := tt.AccessByRole(ui.RoleTree, "")
				if !ok || tree.Bounds.H <= 0 {
					t.Fatal("missing changes tree")
				}
				b := tree.Bounds
				tt.Scroll(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}, 0, 1000)
				tt.Frame()
				tt.Advance(300 * time.Millisecond)
				tt.Frame()
				last, ok := tt.AccessByRole(ui.RoleTreeItem, "ratelimit.go")
				r := last.Bounds
				if !ok || r.H < rowHeight || r.Y < b.Y || r.Y+r.H > b.Y+b.H {
					t.Errorf("last change %v not fully visible in %v", r, b)
				}
			}
			scroll()
			tt.Type(" preserved")
			if !tt.Focused(label) || pr.view.commit != "draft preserved" {
				t.Fatal("scrolling stole the commit draft or focus")
			}
			for _, tall := range []bool{true, false} {
				clickRole(t, tt, ui.RoleButton, en("git_expand_commit"), 0)
				if pr.view.tall != tall || pr.view.commit != "draft preserved" {
					t.Fatal("commit resize lost its state")
				}
				scroll()
			}
			clickRole(t, tt, ui.RoleTreeItem, "ratelimit.go", 0)
			if s.Active.ID != "internal/middleware/ratelimit.go" || len(sent) != 0 {
				t.Fatalf("last change click: active %v, actions %v", s.Active, sent)
			}
		})
	}
}

// layoutShots writes the review's frames of the panel's two layouts, only
// when $SAILRY_SNAPSHOTS names a folder: Git stacked at the panel's first
// width with a diff, Git side by side at 900 with the diff split, and Files
// stacked with a file open, at 2x in both appearances.
func layoutShots(t *testing.T) {
	if os.Getenv("SAILRY_SNAPSHOTS") == "" {
		t.Skip("SAILRY_SNAPSHOTS is not set")
	}
	for _, mode := range []theme.Mode{theme.Light, theme.Dark} {
		name := map[theme.Mode]string{theme.Light: "light", theme.Dark: "dark"}[mode]
		split := false
		s, pr, tt := demoPanel(t, mode, &split)
		rest := func() {
			tt.Frame()
			tt.Advance(2 * time.Second)
			tt.Frame()
		}
		s.Show(native.PanelTab{Kind: Changes, ID: "internal/booking/reserve.go"})
		rest()
		shot(t, tt, "git-stacked-560-"+name)
		pr.view.view = 1
		pr.changed(gitNavigation)
		rest()
		shot(t, tt, "git-history-stacked-560-"+name)
		pr.view.view = 0
		pr.changed(gitNavigation)
		s.Show(native.PanelTab{Kind: Files, ID: "harbor-api/internal/booking/reserve.go"})
		rest()
		shot(t, tt, "files-stacked-560-"+name)
		tt.Resize(900, 772)
		s.Show(native.PanelTab{Kind: Changes, ID: "internal/booking/reserve.go"})
		rest()
		splitSnapshotDiff(t, tt, &split)
		rest()
		shot(t, tt, "git-side-900-split-"+name)
		// Nothing chosen: the empty state centred in the document's region.
		closeItems(pr)
		pr.GitSelectionChanged()
		for _, o := range []struct {
			kind      native.PanelKind
			name, key string
		}{{Changes, "git", "git_diff_empty"}, {Files, "files", "file_empty"}} {
			s.Tabs, s.Active = []native.PanelTab{{Kind: o.kind}}, native.PanelTab{Kind: o.kind}
			s.Refresh()
			tt.Resize(900, 772)
			rest()
			rest()
			if !tt.HasText(en(o.key)) || len(toggles(tt)) != 0 {
				t.Fatalf("expected empty %s document: %q", o.name, tt.Texts())
			}
			shot(t, tt, o.name+"-empty-side-900-"+name)
			tt.Resize(560, 772)
			rest()
			rest()
			if tt.HasText(en(o.key)) != (o.kind == Changes) || len(toggles(tt)) != 0 {
				t.Fatalf("unexpected stacked %s document: %q", o.name, tt.Texts())
			}
			shot(t, tt, o.name+"-empty-stacked-560-"+name)
		}
	}
}

func TestGitLayout(t *testing.T) {
	t.Run("DiffFooter", testDiffFooter)
	t.Run("Panel", testLayout)
	t.Run("EmptyCentred", testEmptyCentred)
	t.Run("Snapshots", layoutShots)
}

const (
	handle       = 6
	footer       = 32
	ListShare    = 0.38
	pairGap      = 10
	stackBelow   = sideWidth + 500
	stackSlack   = 8
	filesLeast   = barHeight + 3*rowHeight
	listShareMin = 0.2
)
