//go:build unix

package tasksnode

import (
	"os"
	"os/exec"
	"syscall"
)

func runAcceptanceCommand(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		// Build tools typically launch a compiler and one or more test binaries.
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
			if err == syscall.ESRCH {
				return os.ErrProcessDone
			}
			return cmd.Process.Kill()
		}
		return nil
	}
	return cmd.Run()
}
