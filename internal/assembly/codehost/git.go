//go:build !sailry_no_git

package codehost

import (
	"io"

	feature "github.com/sailry/sailry-code/modules/code/git/node"
	gitservice "github.com/sailry/sailry-code/modules/code/git/service"
	node "github.com/sailry/sailry-harness/sdk/native/node/api"
)

func appendGit(modules []node.Module) []node.Module {
	return append(modules, gitWithLegacyIndexCleanup{feature.Module()})
}

// RunCredentialHelper delegates the Git subprocess entry point to the installed service.
func RunCredentialHelper(args []string, input io.Reader, output io.Writer) (bool, error) {
	return gitservice.RunCredentialHelper(args, input, output)
}
