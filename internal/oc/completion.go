package oc

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// `ocbox completion bash|zsh|fish|powershell` prints a completion script for
// ocbox's own commands, and for `--variant <variant>` in front of them. Everything after `--` goes to OpenCode, so the
// scripts fall back to file names there.
//
// compCmd is one command (or subcommand) of ocbox for the completion scripts.
type compCmd struct {
	Name, Desc string
	Words      []string  // values for the following arguments
	Dirs       bool      // the following argument is a directory
	Subs       []compCmd // subcommands (second word)
}

// completionTree are the commands of commandsFor(checkout).
func completionTree(checkout bool) []compCmd {
	commands := commandsFor(checkout)
	return slices.DeleteFunc([]compCmd{
		{Name: "shell", Desc: "bash in the same sandbox"},
		{Name: "open", Desc: "run OpenCode in a directory", Dirs: true},
		{Name: "allow", Desc: "allow egress to a host", Words: []string{"-g", "--global"}},
		{Name: "disallow", Desc: "remove a host from the allowlist", Words: []string{"-g", "--global"}},
		{Name: "allowlist", Desc: "show the global and project allowlist"},
		{Name: "forward", Desc: "bring ports of this computer's localhost into the sandbox"},
		{Name: "unforward", Desc: "remove forwarded host ports"},
		{Name: "blocked", Desc: "hosts the proxy denied for this project", Words: []string{"-a", "--all"}},
		{Name: "log", Desc: "follow the proxy log"},
		{Name: "fetchlog", Desc: "follow the log of the web tools"},
		{Name: "approvals", Desc: "approve web tool requests in this terminal",
			Subs: []compCmd{{Name: "test", Desc: "show a sample approval dialog"}}},
		{Name: "setup", Desc: "install ocbox and create missing config", Words: []string{"--no-pull"}},
		{Name: "uninstall", Desc: "undo ocbox setup", Words: []string{"--all"}},
		{Name: "build", Desc: "build images locally", Words: Variants},
		{Name: "project", Desc: "show variant, allowlist and image of this project", Subs: []compCmd{
			{Name: "init", Desc: "create .sandbox/ with templates", Words: Variants},
			{Name: "apply", Desc: "take over the agent's draft"},
			{Name: "build", Desc: "rebuild the image of this project"},
		}},
		{Name: "pull", Desc: "pull images from the registry", Words: Variants},
		{Name: "update", Desc: "install the newest release of ocbox", Words: []string{"--check", "--no-pull"}},
		{Name: "homes", Desc: "list the project homes",
			Subs: []compCmd{{Name: "rm", Desc: "remove a project home", Words: []string{"--gone"}}}},
		{Name: "casedir", Desc: "create a case-sensitive project folder", Dirs: true},
		{Name: "up", Desc: "start proxy, fetcher and LLM gateway"},
		{Name: "down", Desc: "stop proxy, fetcher and LLM gateway"},
		{Name: "restart", Desc: "restart proxy, fetcher and LLM gateway"},
		{Name: "status", Desc: "proxy, fetcher, LLM gateway and the running sessions"},
		{Name: "doctor", Desc: "check isolation, LLM server, images and dialog"},
		{Name: "version", Desc: "version of ocbox and of the images"},
		{Name: "help", Desc: "all commands, or one in detail", Words: helpTopics(checkout)},
		{Name: "completion", Desc: "print a shell completion script", Words: completionShells},
	}, func(c compCmd) bool { return !slices.Contains(commands, c.Name) })
}

// helpTopics are the commands `ocbox help <command>` explains.
func helpTopics(checkout bool) []string {
	var t []string
	for _, c := range commandsFor(checkout) {
		if c != "help" {
			t = append(t, c)
		}
	}
	for page := range helpPages {
		t = append(t, page)
	}
	return t
}

// variantDesc describes the option --variant in the completion lists.
const variantDesc = "use another image variant for this start"

var completionShells = []string{"bash", "zsh", "fish", "powershell"}

// Completion prints the completion script for one shell.
func (a *App) Completion(args []string) error {
	if len(args) != 1 {
		return usageError("completion", "ocbox completion needs one shell")
	}
	script, err := CompletionScript(args[0], a.checkout() != "")
	if err != nil {
		return err
	}
	_, err = fmt.Fprint(a.Stdout, script)
	return err
}

// CompletionScript returns the completion script for one shell; checkout: with
// the commands that need a checkout of the repo.
func CompletionScript(shell string, checkout bool) (string, error) {
	cmds := completionTree(checkout)
	switch shell {
	case "bash":
		return bashCompletion(cmds), nil
	case "zsh":
		return zshCompletion(cmds), nil
	case "fish":
		return fishCompletion(cmds), nil
	case "powershell":
		return powershellCompletion(cmds), nil
	}
	return "", note("unknown shell %q", shell).at("one of: " + strings.Join(completionShells, " "))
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
	b.WriteString(`# bash completion for ocbox (opencode-sandbox), from: ocbox completion bash
_ocbox() {
  local cur=${COMP_WORDS[COMP_CWORD]}
  local words="" first=1
  COMPREPLY=()
  # "--variant <variant>" in front of the command
  while [[ ${COMP_WORDS[first]} == --variant ]] && (( first < COMP_CWORD )); do
    if (( COMP_CWORD == first + 1 )); then
`)
	fmt.Fprintf(&b, "      COMPREPLY=($(compgen -W %q -- \"$cur\"))\n", strings.Join(Variants, " "))
	b.WriteString(`      return
    fi
    (( first += 2 ))
  done
  local cmd=${COMP_WORDS[first]} sub=${COMP_WORDS[first+1]}
  local pos=$(( COMP_CWORD - first + 1 ))
  if (( pos == 1 )); then
`)
	fmt.Fprintf(&b, "    words=%q\n", strings.Join(append(names(cmds), "--variant"), " "))
	b.WriteString(`  else
    case $cmd in
`)
	for _, c := range cmds {
		switch {
		case c.Dirs:
			fmt.Fprintf(&b, "      %s) if (( pos == 2 )); then compopt -o filenames 2>/dev/null; COMPREPLY=($(compgen -d -- \"$cur\")); return; fi ;;\n", c.Name)
		case len(c.Subs) > 0:
			fmt.Fprintf(&b, "      %s)\n        if (( pos == 2 )); then words=%q\n        else case $sub in\n", c.Name, strings.Join(names(c.Subs), " "))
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
complete -o default -F _ocbox ocbox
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
	b.WriteString(`#compdef ocbox
# zsh completion for ocbox (opencode-sandbox), from: ocbox completion zsh
_ocbox() {
  local -a items
  # "--variant <variant>" in front of the command
  while [[ $words[2] == --variant ]] && (( CURRENT > 2 )); do
    if (( CURRENT == 3 )); then
`)
	fmt.Fprintf(&b, "      compadd -- %s\n", zshWords(Variants))
	b.WriteString(`      return
    fi
    words=("$words[1]" "${(@)words[4,-1]}")
    (( CURRENT -= 2 ))
  done
  if (( CURRENT == 2 )); then
`)
	fmt.Fprintf(&b, "    items=(%s)\n    _describe -t commands 'ocbox command' items\n", zshDescribe(cmds))
	fmt.Fprintf(&b, "    items=(%s)\n    _describe -t options 'option' items\n    return\n  fi\n  case $words[2] in\n",
		shQuote("--variant:"+variantDesc))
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
  _ocbox "$@"
else
  compdef _ocbox ocbox
fi
`)
	return b.String()
}

func fishCompletion(cmds []compCmd) string {
	var b strings.Builder
	b.WriteString(`# fish completion for ocbox (opencode-sandbox), from: ocbox completion fish
complete -c ocbox -e
# the words after ocbox, without "--variant <variant>" in front of the command
function __ocbox_words
    set -l w (commandline -opc)
    set -e w[1]
    while test (count $w) -ge 2; and test "$w[1]" = --variant
        set -e w[1..2]
    end
    test (count $w) -gt 0; and printf '%s\n' $w
end
# the word to complete is the variant of --variant
function __ocbox_wants_variant
    set -l w (__ocbox_words)
    test (count $w) -eq 1; and test "$w[1]" = --variant
end
# the word to complete is the command
function __ocbox_wants_command
    test (count (__ocbox_words)) -eq 0
end
`)
	fmt.Fprintf(&b, "complete -c ocbox -f -n __ocbox_wants_variant -a %s\n", shQuote(strings.Join(Variants, " ")))
	fmt.Fprintf(&b, "complete -c ocbox -f -n __ocbox_wants_command -a --variant -d %s\n", shQuote(variantDesc))
	for _, c := range cmds {
		fmt.Fprintf(&b, "complete -c ocbox -f -n __ocbox_wants_command -a %s -d %s\n", shQuote(c.Name), shQuote(c.Desc))
	}
	for _, c := range cmds {
		seen := "not __ocbox_wants_variant; and __fish_seen_subcommand_from " + c.Name
		switch {
		case c.Dirs:
			fmt.Fprintf(&b, "complete -c ocbox -f -n %s -a '(__fish_complete_directories (commandline -ct))'\n", shQuote(seen))
		case len(c.Subs) > 0:
			subs := strings.Join(names(c.Subs), " ")
			cond := seen + "; and not __fish_seen_subcommand_from " + subs
			for _, s := range c.Subs {
				fmt.Fprintf(&b, "complete -c ocbox -f -n %s -a %s -d %s\n", shQuote(cond), shQuote(s.Name), shQuote(s.Desc))
			}
			for _, s := range c.Subs {
				cond := seen + "; and __fish_seen_subcommand_from " + s.Name
				if len(s.Words) > 0 {
					fmt.Fprintf(&b, "complete -c ocbox -f -n %s -a %s\n", shQuote(cond), shQuote(strings.Join(s.Words, " ")))
				} else {
					fmt.Fprintf(&b, "complete -c ocbox -f -n %s\n", shQuote(cond))
				}
			}
		case len(c.Words) > 0:
			fmt.Fprintf(&b, "complete -c ocbox -f -n %s -a %s\n", shQuote(seen), shQuote(strings.Join(c.Words, " ")))
		default:
			fmt.Fprintf(&b, "complete -c ocbox -f -n %s\n", shQuote(seen))
		}
	}
	return b.String()
}

// powershellCompletion is the script for Windows PowerShell 5.1 and
// PowerShell 7. The user loads it in the profile ($PROFILE); ocbox never
// starts PowerShell itself. Windows PowerShell 5.1 does not ask such a
// script about a word that starts with "-", so options complete there only
// from an empty word. Where it returns nothing (a directory, the
// arguments behind --), PowerShell completes file names.
func powershellCompletion(cmds []compCmd) string {
	list := func(words []string) string {
		q := make([]string, len(words))
		for i, w := range words {
			q[i] = psQuote(w)
		}
		return "@(" + strings.Join(q, ", ") + ")"
	}
	var b strings.Builder
	b.WriteString(`# PowerShell completion for ocbox (opencode-sandbox), from: ocbox completion powershell
Register-ArgumentCompleter -Native -CommandName ocbox, ocbox.exe -ScriptBlock {
    param($wordToComplete, $commandAst, $cursorPosition)
    $cmds = [ordered]@{
`)
	for _, c := range cmds {
		fmt.Fprintf(&b, "        %s = %s\n", psQuote(c.Name), psQuote(c.Desc))
	}
	b.WriteString("    }\n    $subs = @{\n")
	for _, c := range cmds {
		if len(c.Subs) == 0 {
			continue
		}
		fmt.Fprintf(&b, "        %s = [ordered]@{", psQuote(c.Name))
		for i, s := range c.Subs {
			if i > 0 {
				b.WriteString("; ")
			}
			fmt.Fprintf(&b, "%s = %s", psQuote(s.Name), psQuote(s.Desc))
		}
		b.WriteString("}\n")
	}
	// the words behind a command, or behind "command subcommand"
	b.WriteString("    }\n    $words = @{\n")
	var dirs []string
	for _, c := range cmds {
		if c.Dirs {
			dirs = append(dirs, c.Name)
		}
		if len(c.Words) > 0 {
			fmt.Fprintf(&b, "        %s = %s\n", psQuote(c.Name), list(c.Words))
		}
		for _, s := range c.Subs {
			if len(s.Words) > 0 {
				fmt.Fprintf(&b, "        %s = %s\n", psQuote(c.Name+" "+s.Name), list(s.Words))
			}
		}
	}
	fmt.Fprintf(&b, "    }\n    $dirs = %s\n    $variants = %s\n", list(dirs), list(Variants))
	b.WriteString(`    # the words in front of the one being completed, without the command itself
    $prev = @($commandAst.CommandElements | Select-Object -Skip 1 |
        Where-Object { $_.Extent.EndOffset -lt $cursorPosition } | ForEach-Object { $_.ToString() })
    if ($prev -contains '--') { return }
    $found = [ordered]@{}
    if ($prev.Count -gt 0 -and $prev[$prev.Count - 1] -eq '--variant') {
        foreach ($v in $variants) { $found[$v] = $v }
    } else {
        if ($prev.Count -ge 2 -and $prev[0] -eq '--variant') { $prev = @($prev | Select-Object -Skip 2) }
        if ($prev.Count -eq 0) {
            $found = $cmds
        } elseif ($dirs -contains $prev[0]) {
            return
        } elseif ($subs.Contains($prev[0]) -and $prev.Count -eq 1) {
            $found = $subs[$prev[0]]
        } else {
            $key = $prev[0]
            if ($subs.Contains($key)) { $key = $key + ' ' + $prev[1] }
            foreach ($w in $words[$key]) { $found[$w] = $w }
        }
    }
    foreach ($name in $found.Keys) {
        if ($name -like "$wordToComplete*") {
            [System.Management.Automation.CompletionResult]::new($name, $name, 'ParameterValue', $found[$name])
        }
    }
}
`)
	return b.String()
}

// psQuote quotes s in single quotes for PowerShell.
func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// shQuote quotes s in single quotes for sh, zsh and fish.
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// fishLoader is the fish completion file ocbox setup writes: it loads the
// script from the installed ocbox, so it never goes stale.
const fishLoader = "# from ocbox setup (opencode-sandbox)\nocbox completion fish | source\n"

// completionFiles: where ocbox setup puts the completion files on Linux, with
// their content. bash-completion loads the bash file on demand; the fish
// file is only written if fish is installed (fish's own ocbox.fish already
// runs `ocbox completion fish`; ours also replaces an empty one a user created
// to silence the old error). zsh needs a line in .zshrc, see the docs.
func completionFiles(checkout bool) map[string]string {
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
	script, _ := CompletionScript("bash", checkout)
	files := map[string]string{filepath.Join(data, "bash-completion", "completions", "ocbox"): script}
	if _, err := exec.LookPath("fish"); err == nil {
		conf := os.Getenv("XDG_CONFIG_HOME")
		if conf == "" {
			conf = filepath.Join(home, ".config")
		}
		files[filepath.Join(conf, "fish", "completions", "ocbox.fish")] = fishLoader
	}
	return files
}

// ownCompletionFile: the file at p is missing, empty or was written by ocbox.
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
			a.tell(note("completion file left alone: it is not from ocbox").at(p).do("'ocbox completion %s' prints the script", shellOf(p)))
			continue
		}
		err := os.MkdirAll(filepath.Dir(p), 0o755)
		if err == nil {
			err = os.WriteFile(p, []byte(content), 0o644)
		}
		if err != nil {
			a.caution(note("shell completion not installed").at(p, err.Error()))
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
