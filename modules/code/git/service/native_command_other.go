//go:build !linux

package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func prepareGitCommand(ctx context.Context, cmd *exec.Cmd, _ []string, _ map[string]string, _ string) (gitCommand, error) {
	command := directGitCommand(cmd)
	if _, scoped := ctx.Value(gitHelperKey{}).(*gitCredentialPipe); !scoped {
		return command, nil
	}
	// Libcurl can read netrc independently of Git's credential helper. Give
	// the subprocess its own home and ignore machine-wide HTTP credentials.
	home, err := os.MkdirTemp("", "sailry-git-home-")
	if err != nil {
		return gitCommand{}, err
	}
	env := cmd.Env[:0]
	for _, field := range cmd.Env {
		key, _, _ := strings.Cut(field, "=")
		switch strings.ToUpper(key) {
		case "HOME", "USERPROFILE", "XDG_CONFIG_HOME", "CURL_HOME", "NETRC", "SSH_ASKPASS":
			continue
		}
		env = append(env, field)
	}
	cmd.Env = append(env, "HOME="+home, "USERPROFILE="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"), "CURL_HOME="+home, "GIT_CONFIG_NOSYSTEM=1")
	command.close = func() { _ = os.RemoveAll(home) }
	return command, nil
}

func prepareGitWorktree(ctx context.Context, _ string) (context.Context, func(), error) {
	return ctx, func() {}, nil
}

func (s *Service) removeGitWorktree(ctx context.Context, main, root string) error {
	_, err := s.command(ctx, main, []string{"worktree", "remove", "--force", "--", root}, nil, false)
	return err
}
