//go:build sailry_no_tasks || sailry_no_bot || sailry_no_projects

package codedesktop

import "github.com/sailry/sailry-harness/sdk/desktop"

// The product demo fixture requires both projects and the task board.
var DemoSeed desktop.DemoSeed
