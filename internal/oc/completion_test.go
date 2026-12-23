package oc

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

// `ocbox completion` must answer itself: before, it went to OpenCode, and
// fish's own ocbox.fish (`ocbox completion fish | source`) sourced OpenCode's help.
func TestCompletionDoesNotStartASandbox(t *testing.T) {
	f := newFakeDocker(t)
	a, out := f.app()
	for _, sh := range completionShells {
		out.Reset()
		if err := a.Main([]string{"completion", sh}); err != nil {
			t.Fatalf("%s: %v", sh, err)
		}
		if !strings.Contains(out.String(), "ocbox completion "+sh) {
			t.Errorf("%s: no script: %q", sh, out)
		}
	}
	if n := len(f.calls("")); n != 0 {
		t.Errorf("docker called %d times", n)
	}
	if err := a.Main([]string{"completion", "tcsh"}); err == nil {
		t.Error("unknown shell accepted")
	}
	if err := a.Main([]string{"completion"}); err == nil {
		t.Error("missing shell accepted")
	}
}

// every command in `ocbox help` is completed, and nothing else: with a repo
// checkout and without one
func TestCompletionCoversUsage(t *testing.T) {
	for _, repo := range []string{"", "/src/opencode-sandbox"} {
		completionCoversUsage(t, repo)
	}
}

func completionCoversUsage(t *testing.T, repo string) {
	t.Helper()
	var out bytes.Buffer
	a := &App{S: &Settings{ConfigDir: "/cfg", DefaultVariant: "base", Repo: repo}, Stdout: &out, Stderr: &out}
	a.usage()
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^  ocbox ([a-z]+)`).FindAllStringSubmatch(out.String(), -1) {
		seen[m[1]] = true
	}
	for _, m := range regexp.MustCompile(`\| ([a-z]+)`).FindAllStringSubmatch(out.String(), -1) {
		seen[m[1]] = true // ocbox up | down | status
	}
	delete(seen, "run") // an OpenCode command, shown as an example
	var want, got []string
	for k := range seen {
		want = append(want, k)
	}
	for _, c := range completionTree(repo != "") {
		if c.Name != "help" {
			got = append(got, c.Name)
		}
	}
	sort.Strings(want)
	sort.Strings(got)
	if strings.Join(want, " ") != strings.Join(got, " ") {
		t.Errorf("checkout %q: usage has %v\ncompletion has %v", repo, want, got)
	}
	// 'ocbox build' is offered only where it works, also as a help topic
	if seen["build"] != (repo != "") || slices.Contains(helpTopics(repo != ""), "build") != (repo != "") {
		t.Errorf("checkout %q: build in the overview: %v, help topics %v", repo, seen["build"], helpTopics(repo != ""))
	}
}

func completionScriptFile(t *testing.T, shell string) string {
	t.Helper()
	script, err := CompletionScript(shell, true)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "ocbox."+shell)
	if err := os.WriteFile(p, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func needShell(t *testing.T, shell string) string {
	t.Helper()
	p, err := exec.LookPath(shell)
	if err != nil {
		t.Skipf("%s not installed", shell)
	}
	return p
}

func TestCompletionSyntax(t *testing.T) {
	for _, sh := range completionShells {
		if sh == "powershell" {
			continue // has no -n; TestPowerShellCompletion loads the script
		}
		t.Run(sh, func(t *testing.T) {
			bin := needShell(t, sh)
			if out, err := exec.Command(bin, "-n", completionScriptFile(t, sh)).CombinedOutput(); err != nil {
				t.Errorf("%v: %s", err, out)
			}
		})
	}
}

func TestBashCompletion(t *testing.T) {
	bash := needShell(t, "bash")
	script := completionScriptFile(t, "bash")
	cases := map[string]string{
		"ocbox pro":                           "project",
		"ocbox project ":                      "init apply build",
		"ocbox project init j":                "java",
		"ocbox build j":                       "java",
		"ocbox completion f":                  "fish",
		"ocbox approvals ":                    "test",
		"ocbox run x":                         "", // OpenCode arguments: bash's file names
		"ocbox --v":                           "--variant",
		"ocbox --variant ":                    strings.Join(Variants, " "),
		"ocbox --variant n":                   "node",
		"ocbox --variant node sta":            "status",
		"ocbox --variant node project init j": "java",
		"ocbox --variant node --variant b":    "base browser",
		"ocbox --variant node build j":        "java",
		"ocbox --variant node -- --variant ":  "",
	}
	for line, want := range cases {
		words := strings.Fields(line)
		if strings.HasSuffix(line, " ") {
			words = append(words, "")
		}
		var quoted []string
		for _, w := range words {
			quoted = append(quoted, shQuote(w))
		}
		cmd := `source "$1"; COMP_WORDS=(` + strings.Join(quoted, " ") + `); COMP_CWORD=$((${#COMP_WORDS[@]}-1)); _ocbox; echo "${COMPREPLY[*]}"`
		out, err := exec.Command(bash, "-c", cmd, "bash", script).CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != want {
			t.Errorf("%q: got %q, want %q (%v)", line, out, want, err)
		}
	}
}

func TestFishCompletion(t *testing.T) {
	fish := needShell(t, "fish")
	script := completionScriptFile(t, "fish")
	cases := map[string]string{
		"ocbox pro":                           "project",
		"ocbox project ":                      "apply build init",
		"ocbox project init j":                "java",
		"ocbox homes ":                        "rm",
		"ocbox completion ":                   "bash fish powershell zsh",
		"ocbox --v":                           "--variant",
		"ocbox --variant ":                    "base browser dotnet full java node",
		"ocbox --variant n":                   "node",
		"ocbox --variant node sta":            "status",
		"ocbox --variant node project ":       "apply build init",
		"ocbox --variant node project init j": "java",
		"ocbox --variant node homes ":         "rm",
	}
	for line, want := range cases {
		out, err := exec.Command(fish, "--no-config", "-c", `source $argv[1]; complete -C $argv[2]`, script, line).CombinedOutput()
		var got []string
		for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if w, _, _ := strings.Cut(l, "\t"); w != "" {
				got = append(got, w)
			}
		}
		sort.Strings(got)
		if err != nil || strings.Join(got, " ") != want {
			t.Errorf("%q: got %q, want %q (%v)", line, out, want, err)
		}
	}
}

// zsh's completion system is not loaded here: compadd and _describe are
// stand-ins that print the candidates the script offers (zsh itself then
// keeps those that fit the word).
func TestZshCompletion(t *testing.T) {
	zsh := needShell(t, "zsh")
	script := completionScriptFile(t, "zsh")
	all := strings.Join(append(names(completionTree(true)), "--variant"), " ")
	cases := map[string]string{
		"ocbox ":                             all,
		"ocbox project ":                     "init apply build",
		"ocbox project init ":                strings.Join(Variants, " "),
		"ocbox --variant ":                   strings.Join(Variants, " "),
		"ocbox --variant node ":              all,
		"ocbox --variant node project ":      "init apply build",
		"ocbox --variant node project init ": strings.Join(Variants, " "),
		"ocbox --variant node --variant ":    strings.Join(Variants, " "),
		"ocbox --variant node pull ":         strings.Join(Variants, " "),
	}
	stubs := `compdef() { }
compadd() { shift; print -r -- "$@" }
_describe() { local name=${@[-1]}; local -a n; n=(${${(P)name}%%:*}); print -r -- $n }
_files() { }
_directories() { }
source "$1"
words=("${@:2}")
CURRENT=$#words
_ocbox
`
	for line, want := range cases {
		words := append(strings.Fields(line), "")
		out, err := exec.Command(zsh, append([]string{"-f", "-c", stubs, "zsh", script}, words...)...).CombinedOutput()
		if got := strings.Join(strings.Fields(string(out)), " "); err != nil || got != want {
			t.Errorf("%q: got %q, want %q (%v)", line, got, want, err)
		}
	}
}

func TestInstallCompletions(t *testing.T) {
	dir := t.TempDir()
	var log bytes.Buffer
	a := &App{S: &Settings{}, Stdout: &log, Stderr: &log}
	fresh := filepath.Join(dir, "bash-completion", "completions", "ocbox")
	empty := filepath.Join(dir, "fish", "completions", "ocbox.fish") // the old workaround
	mine := filepath.Join(dir, "mine", "ocbox")
	os.MkdirAll(filepath.Dir(empty), 0o755)
	os.WriteFile(empty, nil, 0o644)
	os.MkdirAll(filepath.Dir(mine), 0o755)
	os.WriteFile(mine, []byte("complete -F _my ocbox\n"), 0o644)
	files := map[string]string{fresh: "# x (opencode-sandbox)\n", empty: fishLoader, mine: "# y (opencode-sandbox)\n"}

	a.installCompletions(files)
	read := func(p string) string { data, _ := os.ReadFile(p); return string(data) }
	if read(fresh) != files[fresh] || read(empty) != fishLoader {
		t.Errorf("not written: %q %q", read(fresh), read(empty))
	}
	if read(mine) != "complete -F _my ocbox\n" || !strings.Contains(log.String(), "left alone") {
		t.Errorf("user's file touched: %q\n%s", read(mine), log.String())
	}
	// again (update): ours are replaced
	files[fresh] = "# z (opencode-sandbox)\n"
	a.installCompletions(files)
	if read(fresh) != files[fresh] {
		t.Errorf("not updated: %q", read(fresh))
	}

	a.removeCompletions(files)
	if fileExists(fresh) || fileExists(empty) || !fileExists(mine) {
		t.Errorf("remove: %v %v %v", fileExists(fresh), fileExists(empty), fileExists(mine))
	}
}

// The PowerShell script, asked through PowerShell's own completion
// (TabExpansion2): in pwsh (PowerShell 7, also on the Linux runner) and in
// Windows PowerShell 5.1 where they are installed.
func TestPowerShellCompletion(t *testing.T) {
	script := completionScriptFile(t, "powershell") + ".ps1"
	if err := os.Rename(strings.TrimSuffix(script, ".ps1"), script); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"ocbox pro":                   "project",
		"ocbox project ":              "apply build init",
		"ocbox project init j":        "java",
		"ocbox homes ":                "rm",
		"ocbox homes rm ":             "--gone",
		"ocbox allow -":               "--global -g",
		"ocbox completion ":           "bash fish powershell zsh",
		"ocbox --variant n":           "node",
		"ocbox --variant node sta":    "status",
		"ocbox.exe blocked ":          "--all -a",
		"ocbox approvals test ":       "",
		"ocbox -- completion nothing": "",
	}
	ran := false
	for _, shell := range []string{"pwsh", "powershell"} {
		bin, err := exec.LookPath(shell)
		if err != nil {
			continue
		}
		ran = true
		for line, want := range cases {
			if shell == "powershell" && strings.HasSuffix(line, " -") {
				// Windows PowerShell 5.1 does not ask a native completer
				// about a word that starts with "-"
				continue
			}
			// a directory without files: where the script returns nothing,
			// PowerShell's file names are nothing too
			cmd := exec.Command(bin, "-NoProfile", "-NonInteractive", "-Command",
				`$ErrorActionPreference = 'Stop'; . $env:OCBOX_TEST_SCRIPT; $l = $env:OCBOX_TEST_LINE; (TabExpansion2 -inputScript $l -cursorColumn $l.Length).CompletionMatches | ForEach-Object { $_.CompletionText }`)
			cmd.Env = append(os.Environ(), "OCBOX_TEST_SCRIPT="+script, "OCBOX_TEST_LINE="+line)
			cmd.Dir = t.TempDir()
			out, err := cmd.CombinedOutput()
			got := strings.Fields(string(out))
			sort.Strings(got)
			if err != nil || strings.Join(got, " ") != want {
				t.Errorf("%s %q: got %q, want %q (%v)", shell, line, out, want, err)
			}
		}
	}
	if !ran {
		t.Skip("no PowerShell installed")
	}
}
