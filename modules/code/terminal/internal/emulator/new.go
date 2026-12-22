// Package emulator starts the MyGo terminal shared by the Host and its mirrors.
package emulator

import (
	"errors"
	"os/exec"

	myterminal "github.com/egoist/mygo/plugins/terminal"
	"github.com/sailry/sailry-harness/sdk/logging"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func NewHost(options myterminal.Options) (*myterminal.Terminal, error) {
	return open(options, "the Host")
}

func NewMirror(options myterminal.Options) (*myterminal.Terminal, error) {
	return open(options, "Sailry Code")
}

func open(options myterminal.Options, app string) (*myterminal.Terminal, error) {
	terminal, err := myterminal.New(options)
	if err == nil {
		return terminal, nil
	}
	// Loader and process errors can contain local paths. Only diagnostics on
	// the machine that failed to start the terminal should include those.
	logging.Warn("terminal", "initialization_failed", logging.ErrorDetail(err))
	if myterminal.Load() != nil {
		return nil, &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "Cannot load the terminal library. Update and restart " + app + "."}
	}
	var lookup *exec.Error
	if errors.As(err, &lookup) {
		return nil, &protocol.Fault{Code: protocol.ErrorCodeNotConfigured, Message: "Cannot run the terminal program. Check the shell or tool configuration."}
	}
	return nil, &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "Cannot initialize the terminal. Check the local logs for " + app + "."}
}
