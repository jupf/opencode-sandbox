package oc

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCommandHelp(t *testing.T) {
	for _, c := range ocCommands {
		if commandHelp[c] == "" || !strings.HasPrefix(commandHelp[c], "ocbox "+c) {
			t.Errorf("no help text for %q", c)
		}
	}
	for c := range commandHelp {
		if !slices.Contains(ocCommands, c) {
			t.Errorf("help for %q, which is no command", c)
		}
	}
	// --help behind a command shows its help and does nothing else
	for _, args := range [][]string{{"allow", "--help"}, {"allow", "-g", "-h"}, {"shell", "--help"}, {"doctor", "--help"},
		{"pull", "--help"}, {"project", "init", "--help"}, {"help", "allow"}, {"uninstall", "--help"}} {
		f := newFakeDocker(t)
		a, out := f.app()
		if err := a.Main(args); err != nil {
			t.Errorf("%v: %v", args, err)
		}
		cmd := args[0]
		if cmd == "help" {
			cmd = args[1]
		}
		if !strings.HasPrefix(out.String(), "ocbox "+cmd) {
			t.Errorf("%v: output %q", args, out.String())
		}
		if len(f.calls("")) != 0 {
			t.Errorf("%v: docker was called: %v", args, f.calls(""))
		}
	}
	// shell and open hand later arguments on: only the first one is theirs
	if wantsHelp("shell", []string{"-c", "ls --help"}) || wantsHelp("open", []string{"dir", "--help"}) {
		t.Error("--help further back belongs to bash / OpenCode")
	}
	a, _ := newFakeDocker(t).app()
	if err := a.Main([]string{"help", "alow"}); err == nil || !strings.Contains(err.Error(), "ocbox help allow") {
		t.Errorf("help alow: %v", err)
	}
}

// The overview and every help page fit a terminal of 80 columns.
func TestHelpWidth(t *testing.T) {
	var out strings.Builder
	a := &App{S: defaultSettings(), Stdout: &out, Stderr: &out}
	a.S.ConfigDir = "/home/someone/.config/ocbox"
	a.S.Repo = "/src/opencode-sandbox" // with the command that needs a checkout
	a.usage()
	pages := map[string]string{"ocbox help": out.String()}
	for c, text := range commandHelp {
		pages["ocbox help "+c] = text
	}
	for p, text := range helpPages {
		pages["ocbox help "+p] = text
	}
	for name, text := range pages {
		for i, l := range strings.Split(text, "\n") {
			if n := utf8.RuneCountInString(l); n > 80 {
				t.Errorf("%s, line %d has %d columns: %q", name, i+1, n, l)
			}
			if strings.TrimRight(l, " \t") != l {
				t.Errorf("%s, line %d ends with blanks: %q", name, i+1, l)
			}
		}
	}
	if !strings.Contains(out.String(), "ocbox help warnings") {
		t.Errorf("the overview does not name 'ocbox help warnings':\n%s", out.String())
	}
}

// 'ocbox help warnings' is a page, not a command: it prints, completes and
// stands in nobody's way.
func TestHelpPages(t *testing.T) {
	for page, text := range helpPages {
		if slices.Contains(ocCommands, page) {
			t.Errorf("help page %q has the name of a command", page)
		}
		f := newFakeDocker(t)
		a, out := f.app()
		if err := a.Main([]string{"help", page}); err != nil || out.String() != text+"\n" {
			t.Errorf("ocbox help %s: %v\n%s", page, err, out)
		}
		if len(f.calls("")) != 0 {
			t.Errorf("ocbox help %s called docker: %v", page, f.calls(""))
		}
		if !slices.Contains(helpTopics(false), page) {
			t.Errorf("completion of 'ocbox help' lacks %q", page)
		}
		// as a first word it is no command and starts nothing
		a, _ = f.app()
		if err := a.Main([]string{page}); err == nil {
			t.Errorf("ocbox %s ran", page)
		}
	}
}
