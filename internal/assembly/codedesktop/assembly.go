// Package codedesktop selects the native pages shipped with Sailry Code.
package codedesktop

import (
	"github.com/sailry/sailry-code/internal/product"
	"github.com/sailry/sailry-harness/sdk/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/harness"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
)

func Assembly() desktop.Assembly {
	return ForProfile("")
}

// ForProfile assembles the native pages for a desktop profile. Task data flows
// exclusively through the Node's native tasks module RPC boundary.
func ForProfile(_ string) desktop.Assembly {
	product.RegisterPortraits()
	modules := appendProjects(nil)
	modules = appendWelcome(modules)
	modules, botModule := appendTasks(modules)
	modules = appendDatabases(modules)
	modules = appendSSH(modules)
	modules = appendFiles(modules)
	modules = appendGit(modules)
	modules = appendWorktrees(modules)
	modules = appendTerminal(modules)
	if botModule != nil {
		modules = append(modules, botModule)
	}
	modules = append(modules, harness.SupplementalModules()...)
	modules = append(modules, desktop.DefaultPage(native.ConversationPage))
	a := desktop.Assemble(modules...)
	a.RequireDraftTarget = true
	// Code keeps dictation. Continuous voice chat is for hosts that select it.
	a.SetComposerEndControl(native.ComposerEndControl{ID: native.VoiceChatControlID})
	return a
}
