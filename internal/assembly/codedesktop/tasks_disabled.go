//go:build sailry_no_tasks || sailry_no_bot || sailry_no_projects

package codedesktop

import "github.com/egoist/mygo/ui"

const LongTasks = false

// A nil override leaves the default composer placeholder intact.
var ComposerPlaceholder func(*ui.Context) string
