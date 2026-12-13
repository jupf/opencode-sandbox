package oc

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// `oc completion bash|zsh|fish` prints a completion script for oc's own
// commands. Everything else on the command line goes to OpenCode, so the
// scripts fall back to file names there.
//
// fish ships completions/oc.fish for the OpenShift CLI, which runs
// `oc completion fish | source`: answering it here makes fish work without
// any setup (before, the unknown command went to OpenCode and fish sourced
// its help text).

// compCmd is one command (or subcommand) of oc for the completion scripts.
type compCmd struct {
	Name, Desc string
	Words      []string  // values for the following arguments
	Dirs       bool      // the following argument is a directory
	Subs       []compCmd // subcommands (second word)
}

func completionTree() []compCmd {
	return []compCmd{
		{Name: "shell", Desc: "bash in the same sandbox"},
		{Name: "open", Desc: "run OpenCode in a directory", Dirs: true},
		{Name: "allow", Desc: "allow egress to a host", Words: []string{"-g", "--global"}},
		{Name: "disallow", Desc: "remove a host from the allowlist", Words: []string{"-g", "--global"}},
		{Name: "allowlist", Desc: "show the global and project allowlist"},
		{Name: "blocked", Desc: "hosts the proxy denied"},
		{Name: "log", Desc: "follow the proxy log"},
		{Name: "fetchlog", Desc: "follow the research fetcher log"},
		{Name: "approvals", Desc: "approve web tool requests in this terminal",
			Subs: []compCmd{{Name: "test", Desc: "show a sample approval dialog"}}},
		{Name: "setup", Desc: "install oc and create missing config", Words: []string{"--no-pull"}},
		{Name: "uninstall", Desc: "undo oc setup"},
		{Name: "build", Desc: "build images locally", Words: append([]string{"--project"}, Variants...)},
		{Name: "project", Desc: "show variant, allowlist and image of this project", Subs: []compCmd{
			{Name: "init", Desc: "create .sandbox/ with templates", Words: Variants},
			{Name: "apply", Desc: "take over the agent's draft"},
		}},
		{Name: "pull", Desc: "pull images from the registry", Words: Variants},
		{Name: "homes", Desc: "list the project homes",
			Subs: []compCmd{{Name: "rm", Desc: "remove a project home", Words: []string{"--gone"}}}},
		{Name: "casedir", Desc: "create a case-sensitive project folder", Dirs: true},
		{Name: "up", Desc: "start proxy and fetcher"},
		{Name: "down", Desc: "stop proxy and fetcher"},
		{Name: "status", Desc: "status of proxy and fetcher"},
		{Name: "doctor", Desc: "check sandbox network isolation"},
		{Name: "version", Desc: "version of this wrapper"},
		{Name: "help", Desc: "all commands"},
		{Name: "completion", Desc: "print a shell completion script", Words: completionShells},
	}
}

var completionShells = []string{"bash", "zsh", "fish"}

// Completion prints the completion script for one shell.
func (a *App) Completion(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: oc completion %s", strings.Join(completionShells, "|"))
	}
	script, err := CompletionScript(args[0])
	if err != nil {
		return err
	}
	_, err = fmt.Fprint(a.Stdout, script)
	return err
}

// CompletionScript returns the completion script for bash, zsh or fish.
func CompletionScript(shell string) (string, error) {
	cmds := completionTree()
	switch shell {
	case "bash":
		return bashCompletion(cmds), nil
	case "zsh":
		return zshCompletion(cmds), nil
	case "fish":
		return fishCompletion(cmds), nil
	}
	return "", fmt.Errorf("unknown shell %q (one of: %s)", shell, strings.Join(completionShells, " "))
}

func names(cmds []compCmd) []string {
	var n []string
	for _, c := range cmds {
		n = append(n, c.Name)
	}
	return n
}

func bashCompletion(cmds []compCmd) string {
	var b strings.Builder
	b.WriteString(`# bash completion for oc (opencode-sandbox), from: oc completion bash
_oc() {
  local cur=${COMP_WORDS[COMP_CWORD]}
  local cmd=${COMP_WORDS[1]} sub=${COMP_WORDS[2]}
  local words=""
  COMPREPLY=()
  if (( COMP_CWORD == 1 )); then
`)
	fmt.Fprintf(&b, "    words=%q\n", strings.Join(names(cmds), " "))
	b.WriteString(`  else
    case $cmd in
`)
	for _, c := range cmds {
		switch {
		case c.Dirs:
			fmt.Fprintf(&b, "      %s) if (( COMP_CWORD == 2 )); then compopt -o filenames 2>/dev/null; COMPREPLY=($(compgen -d -- \"$cur\")); return; fi ;;\n", c.Name)
		case len(c.Subs) > 0:
			fmt.Fprintf(&b, "      %s)\n        if (( COMP_CWORD == 2 )); then words=%q\n        else case $sub in\n", c.Name, strings.Join(names(c.Subs), " "))
			for _, s := range c.Subs {
				fmt.Fprintf(&b, "          %s) words=%q ;;\n", s.Name, strings.Join(s.Words, " "))
			}
			b.WriteString("        esac; fi ;;\n")
		default:
			fmt.Fprintf(&b, "      %s) words=%q ;;\n", c.Name, strings.Join(c.Words, " "))
		}
	}
	b.WriteString(`      *) return ;; # OpenCode arguments: file names (-o default)
    esac
  fi
  [[ -n $words ]] && COMPREPLY=($(compgen -W "$words" -- "$cur"))
}
complete -o default -F _oc oc
`)
	return b.String()
}

// zshDescribe: name:description items for _describe (colons escaped).
func zshDescribe(cmds []compCmd) string {
	var items []string
	for _, c := range cmds {
		items = append(items, shQuote(strings.ReplaceAll(c.Name, ":", `\:`)+":"+c.Desc))
	}
	return strings.Join(items, " ")
}

func zshWords(words []string) string {
	var q []string
	for _, w := range words {
		q = append(q, shQuote(w))
	}
	return strings.Join(q, " ")
}

func zshCompletion(cmds []compCmd) string {
	var b strings.Builder
	b.WriteString(`#compdef oc
# zsh completion for oc (opencode-sandbox), from: oc completion zsh
_oc() {
  local -a items
  if (( CURRENT == 2 )); then
`)
	fmt.Fprintf(&b, "    items=(%s)\n    _describe -t commands 'oc command' items\n    return\n  fi\n  case $words[2] in\n", zshDescribe(cmds))
	for _, c := range cmds {
		switch {
		case c.Dirs:
			fmt.Fprintf(&b, "    %s) (( CURRENT == 3 )) && _directories || _files ;;\n", c.Name)
		case len(c.Subs) > 0:
			fmt.Fprintf(&b, "    %s)\n      if (( CURRENT == 3 )); then\n        items=(%s)\n        _describe -t commands 'subcommand' items\n      else\n        case $words[3] in\n", c.Name, zshDescribe(c.Subs))
			for _, s := range c.Subs {
				if len(s.Words) > 0 {
					fmt.Fprintf(&b, "          %s) compadd -- %s ;;\n", s.Name, zshWords(s.Words))
				}
			}
			b.WriteString("        esac\n      fi ;;\n")
		case len(c.Words) > 0:
			fmt.Fprintf(&b, "    %s) compadd -- %s ;;\n", c.Name, zshWords(c.Words))
		default:
			fmt.Fprintf(&b, "    %s) return 1 ;;\n", c.Name)
		}
	}
	b.WriteString(`    *) _files ;; # OpenCode arguments
  esac
}
if [[ ${zsh_eval_context[-1]} == loadautofunc ]]; then
  _oc "$@"
else
  compdef _oc oc
fi
`)
	return b.String()
}

func fishCompletion(cmds []compCmd) string {
	var b strings.Builder
	b.WriteString(`# fish completion for oc (opencode-sandbox), from: oc completion fish
# (replaces fish's own oc.fish, which is for the OpenShift CLI)
complete -c oc -e
`)
	for _, c := range cmds {
		fmt.Fprintf(&b, "complete -c oc -f -n __fish_use_subcommand -a %s -d %s\n", shQuote(c.Name), shQuote(c.Desc))
	}
	for _, c := range cmds {
		seen := "__fish_seen_subcommand_from " + c.Name
		switch {
		case c.Dirs:
			fmt.Fprintf(&b, "complete -c oc -f -n %s -a '(__fish_complete_directories (commandline -ct))'\n", shQuote(seen))
		case len(c.Subs) > 0:
			subs := strings.Join(names(c.Subs), " ")
			cond := seen + "; and not __fish_seen_subcommand_from " + subs
			for _, s := range c.Subs {
				fmt.Fprintf(&b, "complete -c oc -f -n %s -a %s -d %s\n", shQuote(cond), shQuote(s.Name), shQuote(s.Desc))
			}
			for _, s := range c.Subs {
				cond := seen + "; and __fish_seen_subcommand_from " + s.Name
				if len(s.Words) > 0 {
					fmt.Fprintf(&b, "complete -c oc -f -n %s -a %s\n", shQuote(cond), shQuote(strings.Join(s.Words, " ")))
				} else {
					fmt.Fprintf(&b, "complete -c oc -f -n %s\n", shQuote(cond))
				}
			}
		case len(c.Words) > 0:
			fmt.Fprintf(&b, "complete -c oc -f -n %s -a %s\n", shQuote(seen), shQuote(strings.Join(c.Words, " ")))
		default:
			fmt.Fprintf(&b, "complete -c oc -f -n %s\n", shQuote(seen))
		}
	}
	return b.String()
}

// shQuote quotes s in single quotes for sh, zsh and fish.
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// fishLoader is the fish completion file oc setup writes: it loads the
// script from the installed oc, so it never goes stale.
const fishLoader = "# from oc setup (opencode-sandbox)\noc completion fish | source\n"

// completionFiles: where oc setup puts the completion files on Linux, with
// their content. bash-completion loads the bash file on demand; the fish
// file is only written if fish is installed (fish's own oc.fish already
// runs `oc completion fish`; ours also replaces an empty one a user created
// to silence the old error). zsh needs a line in .zshrc, see the docs.
func completionFiles() map[string]string {
	if runtime.GOOS != "linux" {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(home, ".local", "share")
	}
	script, _ := CompletionScript("bash")
	files := map[string]string{filepath.Join(data, "bash-completion", "completions", "oc"): script}
	if _, err := exec.LookPath("fish"); err == nil {
		conf := os.Getenv("XDG_CONFIG_HOME")
		if conf == "" {
			conf = filepath.Join(home, ".config")
		}
		files[filepath.Join(conf, "fish", "completions", "oc.fish")] = fishLoader
	}
	return files
}

// ownCompletionFile: the file at p is missing, empty or was written by oc.
func ownCompletionFile(p string) bool {
	data, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return true
	}
	if err != nil {
		return false
	}
	data = bytes.TrimSpace(data)
	return len(data) == 0 || bytes.Contains(data, []byte("(opencode-sandbox)"))
}

// installCompletions writes the completion files; a file of the user's own
// stays untouched.
func (a *App) installCompletions(files map[string]string) {
	for p, content := range files {
		if !ownCompletionFile(p) {
			a.info("left alone (not from oc): %s – 'oc completion %s' prints the script", p, shellOf(p))
			continue
		}
		err := os.MkdirAll(filepath.Dir(p), 0o755)
		if err == nil {
			err = os.WriteFile(p, []byte(content), 0o644)
		}
		if err != nil {
			a.info("warning: shell completion %s: %v", p, err)
			continue
		}
		a.info("shell completion: %s", p)
	}
}

func (a *App) removeCompletions(files map[string]string) {
	for p := range files {
		data, err := os.ReadFile(p)
		if err == nil && bytes.Contains(data, []byte("(opencode-sandbox)")) && os.Remove(p) == nil {
			a.info("removed %s", p)
		}
	}
}

func shellOf(p string) string {
	if strings.HasSuffix(p, ".fish") {
		return "fish"
	}
	return "bash"
}
