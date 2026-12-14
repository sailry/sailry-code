//go:build sailry_no_git

package codehost

import (
	"io"

	node "github.com/sailry/sailry-harness/sdk/native/node/api"
)

func appendGit(modules []node.Module) []node.Module                    { return modules }
func RunCredentialHelper([]string, io.Reader, io.Writer) (bool, error) { return false, nil }
