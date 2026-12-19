//go:build !mygo1

package service

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func terminalColor(value protocol.TerminalRgb) ui.Color {
	return ui.RGB(value.Red, value.Green, value.Blue)
}
