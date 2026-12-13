// Command ocbox runs OpenCode in a sandboxed Docker container.
//
//	ocbox [opencode args]   start OpenCode for the current directory
//	ocbox help              all commands
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/jupf/opencode-sandbox/internal/oc"
)

func main() {
	s, warnings, err := oc.LoadSettings(os.LookupEnv)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ocbox: %v\n", err)
		os.Exit(1)
	}
	// no warnings in completion scripts: shells source the output and show
	// stderr on every first <Tab>
	if len(os.Args) > 1 && os.Args[1] == "completion" {
		warnings = nil
	}
	for _, w := range warnings {
		fmt.Fprintf(os.Stderr, "ocbox: warning: %s\n", w)
	}
	app := &oc.App{S: s, Stdout: os.Stdout, Stderr: os.Stderr}
	if err := app.Main(os.Args[1:]); err != nil {
		var code oc.ExitCode
		if errors.As(err, &code) {
			os.Exit(int(code))
		}
		fmt.Fprintf(os.Stderr, "ocbox: %v\n", err)
		os.Exit(1)
	}
}
