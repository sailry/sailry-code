package main

import (
	"log"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile"
	"golang.org/x/image/font/gofont/gomono"
)

func main() {
	mygo.App.WhenReady(func() {
		// Some Android vendors replace monospace with a low-contrast
		// typewriter face. Use one set of metrics for source, diffs and PTYs.
		if runtime.GOOS == "android" {
			if err := ui.RegisterFont(gomono.TTF, "monospace"); err != nil {
				log.Printf("Using the system monospace font: %v", err)
			}
		}
		mobile.Start()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
