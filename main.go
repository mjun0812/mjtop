package main

import (
	"fmt"
	"os"
	"runtime"
	"runtime/debug"

	"mjtop/internal/ui"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println("mjtop", ui.Version)
		return
	}
	if runtime.GOOS != "linux" {
		fmt.Fprintln(os.Stderr, "mjtop requires Linux with /proc")
		os.Exit(1)
	}
	// Sampling and drawing are the only CPU-bound tasks. Avoid scaling GC
	// workers to the entire server when monitoring a many-core machine.
	if os.Getenv("GOMAXPROCS") == "" && runtime.GOMAXPROCS(0) > 2 {
		runtime.GOMAXPROCS(2)
	}
	// Short-lived samples and terminal encodings can be collected between ticks.
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(25)
	}
	screen, err := ui.NewScreen()
	if err == nil {
		err = screen.Init()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "mjtop:", err)
		os.Exit(1)
	}
	defer screen.Fini()
	ui.Run(screen)
}
