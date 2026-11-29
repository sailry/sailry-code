package main

import (
	"log"
	"os"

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
	// Harness parses and validates the command line and resolves the real or
	// isolated --demo profile directory; AssemblyForProfile binds Code's local
	// work-item store to that resolved profile path only for live windows.
	return start(args, desktop.Options{
		Identity:           identity,
		Assembly:           codedesktop.Assembly(),
		AssemblyForProfile: codedesktop.ForProfile,
		Host:               codehost.Assembly(),
		DemoSeed:           codedesktop.DemoSeed,
		NativeName:         "Sailry Code",
	})
}
