package desktop

import (
	"path"
	"slices"

	"github.com/sailry/sailry-harness/sdk/desktop/native"
)

type treeSelection struct {
	Paths     []string
	Directory string
	File      bool
}

func (t *fileTree) rebuild() {
	if !t.dirty {
		return
	}
	t.dirty = false
	t.layout++
	clear(t.entries)
	if t.entries == nil {
		t.entries = map[string]treeEntry{}
	}
	t.visible = t.visible[:0]
	if t.host.Read != nil {
		clear(t.drafts)
		for _, draft := range t.project.Unsaved() {
			if t.drafts == nil {
				t.drafts = map[string][]treeEntry{}
			}
			for name, folder := draft, false; name != ""; name, folder = parentDir(name), true {
				parent := parentDir(name)
				if !slices.ContainsFunc(t.drafts[parent], func(entry treeEntry) bool { return entry.path == name }) {
					t.drafts[parent] = append(t.drafts[parent], treeEntry{name, path.Base(name), folder})
				}
			}
		}
	}
	var walk func(treeEntry, *native.FileNode)
	walk = func(entry treeEntry, sample *native.FileNode) {
		t.visible = append(t.visible, entry.path)
		t.entries[entry.path] = entry
		if entry.directory {
			open := *t.folder(entry.path)
			if t.expansions == nil {
				t.expansions = map[string]bool{}
			}
			t.expansions[entry.path] = open
			if open {
				t.children(entry, sample, walk)
			}
		}
	}
	walk(t.root(), t.project.Data.Files)
	if t.reveal != nil {
		if _, present := t.entries[*t.reveal]; present {
			t.sel.pick(t.visible, *t.reveal, false, false)
			t.reveal = nil
		}
	}
}

func (t *fileTree) children(entry treeEntry, sample *native.FileNode, each func(treeEntry, *native.FileNode)) {
	if t.host.Read == nil {
		if sample != nil {
			for _, child := range sample.Children {
				each(sampleEntry(child), child)
			}
		}
		return
	}
	var children []treeEntry
	if page := t.pages[entry.path]; page != nil {
		if page.denied {
			return
		}
		children = page.entries
	}
	for _, child := range children {
		each(child, nil)
	}
	for _, draft := range t.drafts[entry.path] {
		if !slices.ContainsFunc(children, func(child treeEntry) bool { return child.path == draft.path }) {
			each(draft, nil)
		}
	}
}

func (t *fileTree) directory(name string) string {
	if entry, exists := t.entries[name]; exists && entry.directory {
		return entry.path
	}
	return parentDir(name)
}

func (t *fileTree) selection(path string) treeSelection {
	targets := t.sel.targets(t.visible, path)
	file := false
	if len(targets) == 1 {
		entry, exists := t.entries[targets[0]]
		file = exists && !entry.directory
	}
	return treeSelection{targets, t.directory(path), file}
}

func (t *fileTree) recordExpansion(path string, open bool) {
	if t.expansions == nil {
		t.expansions = map[string]bool{}
	}
	if old, seen := t.expansions[path]; !seen || old != open {
		t.expansions[path] = open
		t.dirty = true
		if seen && !open {
			t.removePages(path)
			// Live folders default to closed. Hidden descendants with that state
			// can be recreated when the parent opens again.
			if t.host.Read != nil {
				for folder, expanded := range t.folders {
					if folder != path && (path == "" || within(folder, path)) && !*expanded {
						delete(t.folders, folder)
						delete(t.expansions, folder)
					}
				}
			}
		}
	}
}
