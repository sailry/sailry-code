package git

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	native "github.com/sailry/sailry-harness/sdk/native/node/api"
)

// BindProcess uses the native credential pipe for a literal network transfer.
// Shell programs keep their own command semantics and never inherit that pipe.
func (s *Service) BindProcess(ctx context.Context, directory, command string) (*native.ProcessCommandBinding, error) {
	if s.credentials == nil {
		return nil, nil
	}
	remote := !native.IsLocalProcessOwner(ctx)
	args := literalTransfer(command)
	var pipe *gitCredentialPipe
	var err error
	if len(args) != 0 {
		pipe, err = prepareCredentialPipe(ctx, directory, args, s.openWorktreeConfig, s.credentials, nil)
		if err != nil {
			return nil, err
		}
	}
	if !remote && pipe == nil {
		return nil, nil
	}
	// A literal transfer uses a private home so libcurl cannot load the
	// machine owner's netrc. The socket and home share the command lifetime.
	var home string
	var release func()
	if pipe != nil {
		home, release = pipe.directory, pipe.close
	} else if len(args) != 0 {
		home, err = os.MkdirTemp("", "sg-")
		if err != nil {
			return nil, err
		}
		release = func() { _ = os.RemoveAll(home) }
	}
	binding := &native.ProcessCommandBinding{Environment: func(env map[string]string) {
		for key := range env {
			k := strings.ToUpper(key)
			if strings.HasPrefix(k, "GIT_") || k == "SSH_ASKPASS" || remote && strings.HasPrefix(k, "SSH_") {
				delete(env, key)
			}
		}
		env["GIT_TERMINAL_PROMPT"] = "0"
		if home != "" {
			env["HOME"], env["USERPROFILE"], env["XDG_CONFIG_HOME"] = home, home, filepath.Join(home, ".config")
			env["CURL_HOME"], env["NETRC"] = home, os.DevNull
			env["GIT_CONFIG_NOSYSTEM"] = "1"
		}
		if remote {
			env["GIT_CONFIG_NOSYSTEM"], env["GIT_CONFIG_GLOBAL"] = "1", os.DevNull
			env["GIT_ALLOW_PROTOCOL"] = "file:git:http:https"
			settings := append(helperArguments(nil), "-c", "core.hooksPath="+os.DevNull)
			env["GIT_CONFIG_COUNT"] = strconv.Itoa(len(settings) / 2)
			for i := 1; i < len(settings); i += 2 {
				key, value, _ := strings.Cut(settings[i], "=")
				index := strconv.Itoa(i / 2)
				env["GIT_CONFIG_KEY_"+index], env["GIT_CONFIG_VALUE_"+index] = key, value
			}
		}
	}, Close: release}
	if len(args) == 0 {
		return binding, nil
	}
	cmd, err := nativeGitCommand(append(helperArguments(pipe), args...)...)
	if err == nil {
		err = cmd.Err
	}
	if err != nil {
		release()
		return nil, err
	}
	binding.Argv = append([]string{cmd.Path}, cmd.Args[1:]...)
	if pipe != nil {
		binding.Redactions = pipe.redactions
		binding.Started = func(pid int) {
			pipe.process.Store(int64(pid))
			pipe.markReady()
		}
	}
	return binding, nil
}

// Credential scopes come from literal Git arguments. Redirection, expansion,
// executable overrides and compound commands must stay with the original shell.
var literalGitWord = regexp.MustCompile(`^(?:[a-zA-Z0-9._/@:%+=,-]+|'[a-zA-Z0-9 ._/@:%+=,-]*'|"[a-zA-Z0-9 ._/@:%+=,-]*")`)

func literalTransfer(command string) []string {
	if runtime.GOOS == "windows" && strings.ContainsAny(command, "%'") {
		return nil
	}
	var words []string
	for rest := strings.Trim(command, " \t"); rest != ""; {
		word := literalGitWord.FindString(rest)
		if word == "" {
			return nil
		}
		rest = rest[len(word):]
		if rest != "" && rest[0] != ' ' && rest[0] != '\t' {
			return nil
		}
		rest = strings.TrimLeft(rest, " \t")
		words = append(words, strings.Trim(word, `"'`))
	}
	if len(words) < 2 || words[0] != "git" || !isGitTransfer(words[1:]) {
		return nil
	}
	for _, word := range words[2:] {
		if strings.HasPrefix(word, "-") {
			switch word {
			case "--", "--all", "--tags", "--follow-tags", "--prune", "--force-with-lease", "--force", "--atomic", "--set-upstream", "-u", "--dry-run", "--progress", "--quiet", "-q", "--verbose", "-v", "--ff-only", "--rebase", "--no-rebase", "--no-tags", "--heads", "--refs", "--bare", "--mirror", "--single-branch":
			case "--depth", "-b", "--branch":
				if words[1] != "clone" {
					return nil
				}
			default:
				return nil
			}
		}
	}
	return words[1:]
}
