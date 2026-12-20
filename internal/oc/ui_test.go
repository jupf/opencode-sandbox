package oc

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

// The overview and every help page fit a terminal of 80 columns.
func TestHelpWidth(t *testing.T) {
	var out strings.Builder
	a := &App{S: defaultSettings(), Stdout: &out, Stderr: &out}
	a.S.ConfigDir = "/home/someone/.config/ocbox"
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
		if !slices.Contains(helpTopics(), page) {
			t.Errorf("completion of 'ocbox help' lacks %q", page)
		}
		// as a first word it is no command and starts nothing
		a, _ = f.app()
		if err := a.Main([]string{page}); err == nil {
			t.Errorf("ocbox %s ran", page)
		}
	}
}

// A message that says 'why: ocbox help <page>' sends the reader to a page
// that exists and that names the message by its first words.
func TestWhyLeadsToThePage(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	seen := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		tree, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(tree, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "why" || len(call.Args) != 1 {
				return true
			}
			where := f + ":" + strconv.Itoa(fset.Position(call.Pos()).Line)
			topic, ok := stringLit(call.Args[0])
			if !ok {
				t.Errorf("%s: why() without a fixed page", where)
				return true
			}
			page, ok := helpPages[topic]
			if !ok {
				t.Errorf("%s: why(%q), but there is no such help page", where, topic)
				return true
			}
			what, ok := firstLineOf(sel.X)
			if !ok {
				t.Errorf("%s: why() on a message whose first line the test cannot read", where)
				return true
			}
			seen++
			if key := firstWords(what, 3); !strings.Contains(page, key) {
				t.Errorf("%s: 'ocbox help %s' does not name the message %q (looked for %q)", where, topic, what, key)
			}
			return true
		})
	}
	if seen < 15 {
		t.Errorf("only %d messages with a why line found: does the test still read the source?", seen)
	}
}

func stringLit(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	return s, err == nil
}

// firstLineOf walks a chain like note("...").at(...).do(...) back to its
// note and returns the text of it.
func firstLineOf(e ast.Expr) (string, bool) {
	for {
		call, ok := e.(*ast.CallExpr)
		if !ok {
			return "", false
		}
		switch fn := call.Fun.(type) {
		case *ast.Ident:
			if fn.Name == "note" && len(call.Args) > 0 {
				return stringLit(call.Args[0])
			}
			return "", false
		case *ast.SelectorExpr:
			e = fn.X
		default:
			return "", false
		}
	}
}

// firstWords are the first n words of a first line, cut where a value or
// the count in parentheses begins.
func firstWords(s string, n int) string {
	if i := strings.IndexAny(s, "%("); i >= 0 {
		s = s[:i]
	}
	words := strings.Fields(s)
	if len(words) > n {
		words = words[:n]
	}
	return strings.TrimRight(strings.Join(words, " "), ":,")
}

// What a command was asked for goes to the standard output, so that
// 'ocbox doctor > file' has the verdict in the file. What ocbox says on the
// way (notes, warnings, questions, errors) goes to the other one.
func TestResultsGoToStdout(t *testing.T) {
	split := func(f *fakeDocker) (*App, *bytes.Buffer, *bytes.Buffer) {
		a, _ := f.app()
		var out, errOut bytes.Buffer
		a.Stdout, a.Stderr = &out, &errOut
		// what docker itself prints, like the lines of doctor's check container
		f.d.Stdout, f.d.Stderr = &out, &errOut
		return a, &out, &errOut
	}

	// doctor: the line with variant and image, the check lines and the verdict
	f := newFakeDocker(t).on("run --rm", 0, "LLM server:   https://llm BLOCKED by the proxy (!) – allow it\n")
	a, out, errOut := split(f)
	writeFile(t, filepath.Join(a.S.ConfigDir, "env"), "OCBOX_LLM_API_KEY=sk-1\n")
	if err := a.Doctor(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ocbox: variant: ", "BLOCKED by the proxy (!)", "ocbox: problems found ("} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("doctor: standard output lacks %q:\n%s", want, out)
		}
		if strings.Contains(errOut.String(), want) {
			t.Errorf("doctor: %q is on the error output:\n%s", want, errOut)
		}
	}
	if !strings.HasSuffix(out.String(), "\n  do: see the lines marked (!) above\n") {
		t.Errorf("doctor: the verdict is not the end of the standard output:\n%s", out)
	}

	// forward without a port: heading and "none" on the same output
	f = newFakeDocker(t)
	a, out, errOut = split(f)
	t.Chdir(t.TempDir())
	if err := a.Main([]string{"forward"}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "# host ports of project ") ||
		!strings.HasSuffix(out.String(), "\nocbox: none (add one: ocbox forward <port>)\n") || errOut.Len() != 0 {
		t.Errorf("forward:\nstdout: %q\nstderr: %q", out, errOut)
	}

	// an error is returned, not printed: main puts it on the error output
	a, out, errOut = split(f)
	if err := a.Main([]string{"doctor", "--fix"}); err == nil || out.Len() != 0 || errOut.Len() != 0 {
		t.Errorf("doctor --fix: %v\nstdout: %q\nstderr: %q", err, out, errOut)
	}
}

// The end of a session belongs to the session: its lines go to the error
// output like everything around a start, the standard output is OpenCode's.
func TestSessionEndGoesToStderr(t *testing.T) {
	var out, errOut bytes.Buffer
	a := &App{S: defaultSettings(), Stdout: &out, Stderr: &errOut}
	hosts := []HostCount{{Host: "registry.npmjs.org", Count: 3}}
	a.printBlocked(a.Stderr, hosts)
	a.printAllowHints(a.Stderr, hosts)
	if out.Len() != 0 || !strings.Contains(errOut.String(), "registry.npmjs.org") {
		t.Errorf("stdout: %q\nstderr: %q", out.String(), errOut.String())
	}
}
