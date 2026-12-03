package git

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestTerminalTransferPreservesLiteralArgumentsAndPrincipal(t *testing.T) {
	got := literalTransfer(`git clone --depth 1 "https://example.invalid/org/repo" "work tree"`)
	want := []string{"clone", "--depth", "1", "https://example.invalid/org/repo", "work tree"}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("quoted transfer arguments", got)
	}
	for _, command := range []string{"git push && git status", "git push $remote", "git push --receive-pack=custom", "git push\norigin"} {
		if literalTransfer(command) != nil {
			t.Fatalf("shell expression was rewritten: %q", command)
		}
	}
	service := newService(t.Context(), Options{}, func(context.Context, string, []protocol.ConnectorKind) (*native.ProcessCredential, error) {
		return nil, nil
	})
	binding, err := service.BindProcess(t.Context(), t.TempDir(), "git push origin main")
	if err != nil || binding == nil {
		t.Fatal("missing binding for a non-owner transfer", err)
	}
	env := map[string]string{"HOME": t.TempDir(), "SSH_ASKPASS": "fixture", "GIT_ASKPASS": "fixture"}
	ownerHome := env["HOME"]
	binding.Environment(env)
	if env["HOME"] == ownerHome || env["CURL_HOME"] != env["HOME"] || env["NETRC"] != os.DevNull || env["GIT_CONFIG_GLOBAL"] != os.DevNull || env["SSH_ASKPASS"] != "" || env["GIT_ASKPASS"] != "" {
		t.Fatal("executor transfer inherited the machine account")
	}
	binding.Close()
	if _, err := os.Stat(env["HOME"]); !os.IsNotExist(err) {
		t.Fatal("temporary Git home outlived its transfer", err)
	}
}

func TestOwnerCredentialUsesAccountHelperOutsideWorkspace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Linux account helper uses a POSIX shell")
	}
	home := t.TempDir()
	helper := filepath.Join(home, "helper")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\npwd > \"$HOME/location\"\nprintf 'username=fixture\\npassword=owner-fixture\\n'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[credential]\nhelper =\nhelper = "+helper+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c := readOwnerCredential(t.Context(), []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}, "https://example.invalid/team/repo.git")
	where, err := os.ReadFile(filepath.Join(home, "location"))
	if err != nil || c == nil || c.Username != "fixture" || c.Password.Expose() != "owner-fixture" || strings.TrimSpace(string(where)) != "/" {
		t.Fatal("owner credential helper did not run from the neutral directory", err)
	}
}
