//go:build mygo1

package service

import (
	"github.com/egoist/mygo/style"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func terminalColor(value protocol.TerminalRgb) style.Color {
	return style.RGB(value.Red, value.Green, value.Blue)
}
