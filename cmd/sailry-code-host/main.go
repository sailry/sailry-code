package main

import (
	"fmt"
	"os"

	gitservice "github.com/sailry/sailry-code/modules/code/git/service"

	"github.com/sailry/sailry-code/internal/assembly/codehost"
	"github.com/sailry/sailry-code/internal/product"
	"github.com/sailry/sailry-harness/sdk/host"
)

func main() {
	if handled, err := gitservice.RunCredentialHelper(os.Args[1:], os.Stdin, os.Stdout); handled {
		if err != nil {
			os.Exit(1)
		}
		return
	}
	code, err := run(os.Args[1:], host.Run)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "sailry-host: "+err.Error())
		code = 1
	}
	os.Exit(code)
}

func run(args []string, start func([]string, host.Options) (int, error)) (int, error) {
	return start(args, host.Options{
		Identity: product.Desktop(),
		Assembly: codehost.Assembly(),
	})
}
