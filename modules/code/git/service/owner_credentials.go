package git

import (
	"context"
	"os/exec"
	"strings"
	"time"

	native "github.com/sailry/sailry-harness/sdk/native/node/api"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// Linux runs repository Git and its hooks in a mount namespace. On an HTTPS
// challenge the verified local owner's helper can answer from outside that
// namespace, using the owner's configuration and a directory outside the repo.
func readOwnerCredential(ctx context.Context, environment []string, target string) *native.ProcessCredential {
	git, err := nativeGitCommand()
	if err != nil || git.Err != nil {
		return nil
	}
	request, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(request, git.Path, "credential", "fill")
	cmd.Dir = "/"
	cmd.Env = []string{"GIT_TERMINAL_PROMPT=0"}
	for _, entry := range environment {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "HOME", "PATH", "USER", "LOGNAME", "LANG", "XDG_CONFIG_HOME", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS", "GIT_ASKPASS", "SSH_ASKPASS", "DISPLAY", "WAYLAND_DISPLAY":
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Stdin = strings.NewReader("url=" + target + "\n\n")
	var output captureWriter
	cmd.Stdout = &output
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil || output.truncated {
		return nil
	}
	var username, password string
	for line := range strings.SplitSeq(string(output.data), "\n") {
		key, value, _ := strings.Cut(line, "=")
		if strings.ContainsAny(value, "\r\x00") {
			return nil
		}
		switch key {
		case "username":
			username = value
		case "password":
			password = value
		}
	}
	if username == "" || password == "" {
		return nil
	}
	return &native.ProcessCredential{Username: username, Password: protocol.NewSecret(password)}
}
