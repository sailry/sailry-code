package tasksnode

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const acceptanceCommandTimeout = 5 * time.Minute

// Run only the administrator's configured argv. A check runs trusted project
// code with the local user's OS privileges. The reduced environment prevents
// accidental forwarding of Node secrets, but is not a sandbox.
func runAcceptanceProcess(ctx context.Context, dir string, argv []string) error {
	if !filepath.IsAbs(dir) || len(argv) == 0 || argv[0] == "" {
		return errors.New("invalid acceptance command or working directory")
	}
	ctx, cancel := context.WithTimeout(ctx, acceptanceCommandTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = []string{"GIT_TERMINAL_PROMPT=0"}
	for _, key := range []string{
		"PATH", "HOME", "TMPDIR", "TMP", "TEMP", "LANG", "LC_ALL", "LC_CTYPE",
		"SystemRoot", "SystemDrive", "USERPROFILE", "LOCALAPPDATA", "PATHEXT", "COMSPEC",
		"GOCACHE", "GOMODCACHE", "GOPATH", "GOTOOLCHAIN", "CGO_ENABLED",
	} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	// Nil streams use the null device. Do not copy potentially sensitive
	// arguments, diagnostics or file paths into persistent task reports.
	err := runAcceptanceCommand(cmd)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		return nil
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		if code := exit.ExitCode(); code >= 0 {
			return fmt.Errorf("acceptance command exited with code %d", code)
		}
		return errors.New("acceptance command was terminated")
	}
	return errors.New("could not start acceptance command")
}
