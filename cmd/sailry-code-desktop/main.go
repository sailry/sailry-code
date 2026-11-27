package main

import (
	"log"
	"os"
	"strings"

	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	"github.com/sailry/sailry-code/internal/product"
	"github.com/sailry/sailry-harness/sdk/desktop"
)

func main() {
	if err := run(os.Args[1:], desktop.Run); err != nil {
		log.Fatal(err)
	}
}

func run(args []string, start func([]string, desktop.Options) error) error {
	identity := product.Desktop()
	// Harness still parses and validates the command line and owns opening the
	// profile. The Code store uses that same path and opens only in a live page.
	profile, _ := identity.DataDir(dataDirArgument(args))
	return start(args, desktop.Options{
		Identity:   identity,
		Assembly:   codedesktop.ForProfile(profile),
		Host:       codehost.Assembly(),
		NativeName: "Sailry Code",
	})
}

func dataDirArgument(args []string) string {
	var dataDir string
	for i := 0; i < len(args); i++ {
		name, value, inline := strings.Cut(args[i], "=")
		switch name {
		case "--":
			return dataDir
		case "-data-dir", "--data-dir":
			if !inline && i+1 < len(args) {
				i++
				value = args[i]
			}
			dataDir = value
		case "-relay", "--relay", "-acceptance-dir", "--acceptance-dir", "-acceptance-mode", "--acceptance-mode",
			"-acceptance-replay", "--acceptance-replay", "-acceptance-socket", "--acceptance-socket":
			if !inline {
				i++
			}
		}
	}
	return dataDir
}
