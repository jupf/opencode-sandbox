// Command oc runs OpenCode in a sandboxed Docker container.
//
//	oc [opencode args]   start OpenCode for the current directory
//	oc help              all commands
package main

import (
	"fmt"
	"os"

	"github.com/jupf/opencode-sandbox/internal/oc"
)

func main() {
	s, warnings, err := oc.LoadSettings(os.LookupEnv)
	if err != nil {
		fmt.Fprintf(os.Stderr, "oc: %v\n", err)
		os.Exit(1)
	}
	for _, w := range warnings {
		fmt.Fprintf(os.Stderr, "oc: warning: %s\n", w)
	}
	app := &oc.App{S: s, Stdout: os.Stdout, Stderr: os.Stderr}
	if err := app.Main(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "oc: %v\n", err)
		os.Exit(1)
	}
}
