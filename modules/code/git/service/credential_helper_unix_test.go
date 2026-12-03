//go:build !windows

package git

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	if handled, err := RunCredentialHelper(os.Args[1:], os.Stdin, os.Stdout); handled {
		if err != nil {
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}
