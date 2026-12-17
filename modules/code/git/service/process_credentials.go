package git

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	gogit "github.com/go-git/go-git/v5"
	native "github.com/sailry/sailry-harness/sdk/native/node/api"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// A private local socket lasts for one Git command. The helper never receives
// an account list; its request must exactly match a repository in that command.
type gitCredentialPipe struct {
	process                     atomic.Int64
	ready                       chan struct{}
	readyOnce                   sync.Once
	directory, endpoint, binary string
	listener                    net.Listener
	done                        chan struct{}
	cancel                      context.CancelFunc
	mu                          sync.Mutex
	redactions                  [][]byte
}

func (p *gitCredentialPipe) markReady() {
	p.readyOnce.Do(func() { close(p.ready) })
}

type gitHelperKey struct{}

func credentialURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Path == "" || u.User != nil || u.Opaque != "" ||
		u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(raw, "\r\n\x00") {
		return ""
	}
	u.Host = strings.ToLower(u.Host)
	return u.String()
}

type worktreeConfigOpener func(context.Context, string) (*gogit.Repository, error)

func transferRepositories(ctx context.Context, root string, args []string, openWT worktreeConfigOpener) map[string]bool {
	urls := map[string]bool{}
	if len(args) == 0 {
		return urls
	}
	if args[0] == "clone" {
		for _, arg := range args[1:] {
			if v := credentialURL(arg); v != "" {
				urls[v] = true
				break
			}
		}
		return urls
	}
	if !slices.Contains([]string{"fetch", "pull", "push", "ls-remote"}, args[0]) {
		return urls
	}
	remote := ""
	for _, arg := range args[1:] {
		if !strings.HasPrefix(arg, "-") {
			remote = arg
			break
		}
	}
	if absolute := credentialURL(remote); absolute != "" {
		urls[absolute] = true
		return urls
	}
	repo, err := plainOpen(root)
	if err != nil && onlyWorktreeConfigUnsupported(err) {
		if openWT == nil {
			openWT = New(Options{}).openWorktreeConfig
		}
		repo, err = openWT(ctx, root)
	}
	if err == nil {
		repo, err = checkWorktree(root, repo)
	}
	if err != nil {
		return urls
	}
	cfg, err := repo.Config()
	if err != nil {
		return urls
	}
	if remote == "" && !slices.Contains(args, "--all") {
		if args[0] == "push" {
			remote = cfg.Raw.Section("remote").Option("pushDefault")
		}
		if head, e := repo.Head(); e == nil {
			name := head.Name().Short()
			if args[0] == "push" {
				if destination := cfg.Raw.Section("branch").Subsection(name).Option("pushRemote"); destination != "" {
					remote = destination
				}
			}
			if branch := cfg.Branches[name]; remote == "" && branch != nil {
				remote = branch.Remote
			}
		}
		if remote == "" && len(cfg.Remotes) == 1 {
			for name := range cfg.Remotes {
				remote = name
			}
		}
		if remote == "" {
			remote = "origin"
		}
	}
	for name, r := range cfg.Remotes {
		if remote != "" && name != remote {
			continue
		}
		locations := r.URLs
		if args[0] == "push" {
			if pushes := cfg.Raw.Section("remote").Subsection(name).OptionAll("pushurl"); len(pushes) > 0 {
				locations = pushes
			}
		}
		for _, location := range locations {
			if v := credentialURL(location); v != "" {
				urls[v] = true
			}
		}
	}
	return urls
}

func openCredentialPipe(ctx context.Context, root string, args []string, lookup native.ProcessCredentialLookup) (*gitCredentialPipe, error) {
	return prepareCredentialPipe(ctx, root, args, nil, lookup, nil)
}

type ownerCredentialLookup func(context.Context, string) *native.ProcessCredential

func prepareCredentialPipe(ctx context.Context, root string, args []string, openWT worktreeConfigOpener, lookup native.ProcessCredentialLookup, fallback ownerCredentialLookup) (*gitCredentialPipe, error) {
	if lookup == nil {
		return nil, nil
	}
	targets := transferRepositories(ctx, root, args, openWT)
	if len(targets) == 0 {
		return nil, nil
	}
	values := map[string]*native.ProcessCredential{}
	for target := range targets {
		// Public GitHub and Bitbucket repository endpoints use the same
		// service account as their declared API origin.
		destination, _ := url.Parse(target)
		kinds := []protocol.ConnectorKind{protocol.ConnectorKindGitHub, protocol.ConnectorKindGitLab, protocol.ConnectorKindGitee, protocol.ConnectorKindGitea, protocol.ConnectorKindBitbucket}
		switch destination.Host {
		case "github.com":
			destination.Host, kinds = "api.github.com", []protocol.ConnectorKind{protocol.ConnectorKindGitHub}
		case "bitbucket.org":
			destination.Host, kinds = "api.bitbucket.org", []protocol.ConnectorKind{protocol.ConnectorKindBitbucket}
		}
		credential, err := lookup(ctx, destination.String(), kinds)
		if err != nil {
			return nil, err
		}
		if credential != nil || fallback != nil {
			values[target] = credential
		}
	}
	if len(values) == 0 {
		return nil, nil
	}
	binary, err := os.Executable()
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "sg-")
	if err != nil {
		return nil, err
	}
	socket := filepath.Join(dir, "c.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	lifetime, cancel := context.WithCancel(ctx)
	p := &gitCredentialPipe{ready: make(chan struct{}), directory: dir, endpoint: socket, binary: binary, listener: l, done: make(chan struct{}), cancel: cancel}
	for _, value := range values {
		if value != nil {
			p.remember(value)
		}
	}
	go func() {
		defer close(p.done)
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			if !p.ownsPeer(conn) {
				_ = conn.Close()
				continue
			}
			_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			scope, err := bufio.NewReader(io.LimitReader(conn, 8192)).ReadString('\n')
			if err == nil {
				target := strings.TrimSuffix(scope, "\n")
				c, allowed := values[target]
				if allowed && c == nil && fallback != nil {
					c = fallback(lifetime, target)
					if c != nil {
						values[target] = c
						p.remember(c)
					}
				}
				if c != nil {
					_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
					_, _ = fmt.Fprintf(conn, "username=%s\npassword=%s\n", c.Username, c.Password.Expose())
				}
			}
			// Half-close write side and wait briefly for client EOF so Windows
			// AF_UNIX closesocket does not reset unread response bytes in flight.
			if uc, ok := conn.(*net.UnixConn); ok {
				_ = uc.CloseWrite()
				_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
				_, _ = io.Copy(io.Discard, io.LimitReader(conn, 64))
			}
			_ = conn.Close()
		}
	}()
	return p, nil
}

func (p *gitCredentialPipe) ownsPeer(conn net.Conn) bool {
	socket, ok := conn.(*net.UnixConn)
	if !ok {
		return false
	}
	raw, err := socket.SyscallConn()
	if err != nil {
		return false
	}
	pid := 0
	if err := raw.Control(func(fd uintptr) { pid = localCredentialPeer(fd) }); err != nil {
		return false
	}
	<-p.ready
	owner := int(p.process.Load())
	for depth := 0; pid > 1 && owner > 1 && depth < 64; depth++ {
		if pid == owner {
			return true
		}
		pid = credentialParent(pid)
	}
	return false
}

func (p *gitCredentialPipe) close() {
	p.cancel()
	p.markReady()
	_ = p.listener.Close()
	<-p.done
	_ = os.RemoveAll(p.directory)
}

func isGitTransfer(args []string) bool {
	return len(args) > 0 && slices.Contains([]string{"clone", "fetch", "push", "pull", "ls-remote"}, args[0])
}

func helperArguments(p *gitCredentialPipe) []string {
	args := []string{"-c", "credential.helper=", "-c", "core.askPass=", "-c", "http.extraHeader=", "-c", "credential.useHttpPath=true", "-c", "http.followRedirects=false"}
	if p == nil {
		return args
	}
	quote := func(value string) string {
		return "'" + strings.ReplaceAll(filepath.ToSlash(value), "'", "'\"'\"'") + "'"
	}
	helper := "!" + quote(p.binary) + " --git-credential " + quote(p.endpoint)
	return append(args, "-c", "credential.helper="+helper)
}

func (p *gitCredentialPipe) redactOutput(value []byte) []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, secret := range p.redactions {
		value = bytes.ReplaceAll(value, secret, []byte("<redacted>"))
	}
	return value
}

func (p *gitCredentialPipe) remember(c *native.ProcessCredential) {
	if pass := c.Password.Expose(); pass != "" {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.redactions = append(p.redactions, []byte(base64.StdEncoding.EncodeToString([]byte(c.Username+":"+pass))), []byte(pass))
	}
}

// RunCredentialHelper handles private Git helper invocations before the desktop
// or host starts. Git passes only the destination on stdin and reads the result
// on stdout. Store and erase must never reach another credential helper.
func RunCredentialHelper(args []string, input io.Reader, output io.Writer) (bool, error) {
	if len(args) == 0 || args[0] != "--git-credential" {
		return false, nil
	}
	if len(args) != 3 {
		return true, errors.New("invalid credential helper arguments")
	}
	if args[2] != "get" {
		return true, nil
	}
	fields := map[string]string{}
	scanner := bufio.NewScanner(io.LimitReader(input, 8193))
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			break
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return true, nil
		}
		if k == "protocol" || k == "host" || k == "path" {
			if _, exists := fields[k]; exists {
				return true, nil
			}
			fields[k] = v
		}
	}
	if err := scanner.Err(); err != nil {
		return true, err
	}
	if fields["protocol"] != "https" || fields["host"] == "" || fields["path"] == "" || strings.ContainsAny(fields["host"], "/@?#\\") {
		return true, nil
	}
	u := url.URL{Scheme: "https", Host: fields["host"], Path: "/" + fields["path"]}
	target := credentialURL(u.String())
	if target == "" {
		return true, nil
	}
	conn, err := net.DialTimeout("unix", args[1], 2*time.Second)
	if err != nil {
		return true, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	if _, err = io.WriteString(conn, target+"\n"); err != nil {
		return true, err
	}
	_, err = io.Copy(output, io.LimitReader(conn, 64*1024))
	return true, err
}
