package oc

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestMessageLayout(t *testing.T) {
	m := note("new git repositories %s (%d)", "during this session", 2).
		at("vendor/lib/.git", "tools/gen/.git").
		do("check config and hooks there before using git, or delete them").
		why("warnings")
	want := "new git repositories during this session (2)\n" +
		"  vendor/lib/.git\n" +
		"  tools/gen/.git\n" +
		"  do: check config and hooks there before using git, or delete them\n" +
		"  why: ocbox help warnings"
	if m.text() != want || m.Error() != want {
		t.Errorf("layout:\n%s\nwant:\n%s", m.text(), want)
	}
	// a message that needs nothing below its first line is one line
	if got := note("no host given").text(); got != "no host given" {
		t.Errorf("one line: %q", got)
	}
	// main prints every error the same way, a message or not
	if got := ErrorText(note("proxy not running").do("ocbox up")); got != "ocbox: error: proxy not running\n  do: ocbox up" {
		t.Errorf("ErrorText of a message: %q", got)
	}
	if got := ErrorText(errors.New("no such file")); got != "ocbox: error: no such file" {
		t.Errorf("ErrorText: %q", got)
	}
	// a message stays a message behind %w
	var back *Message
	if err := fmt.Errorf("start: %w", m); !errors.As(err, &back) || back != m {
		t.Errorf("errors.As does not find the message")
	}
	// a hint below an error that came from elsewhere: on a copy, the
	// message of the other place stays as it was
	withDo := messageOf(m).do("something else").at("one more")
	if m.Do != "check config and hooks there before using git, or delete them" || len(m.Where) != 2 ||
		withDo.What != m.What || len(withDo.Where) != 3 {
		t.Errorf("messageOf changed the message it got: %q", m.text())
	}
	if got := messageOf(errors.New("docker exec: exit status 1")).do("ocbox restart").text(); got != "docker exec: exit status 1\n  do: ocbox restart" {
		t.Errorf("messageOf of a plain error: %q", got)
	}
}

func TestMessageHelpers(t *testing.T) {
	if got := most([]string{"a", "b"}, 2); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("most, all fit: %v", got)
	}
	all := []string{"a", "b", "c", "d"}
	if got := most(all, 2); !slices.Equal(got, []string{"a", "b", "... and 2 more"}) {
		t.Errorf("most: %v", got)
	}
	if !slices.Equal(all, []string{"a", "b", "c", "d"}) {
		t.Errorf("most changed its input: %v", all)
	}
	if counted(1, "container") != "1 container" || counted(2, "container") != "2 containers" || counted(0, "host") != "0 hosts" {
		t.Errorf("counted: %q %q %q", counted(1, "container"), counted(2, "container"), counted(0, "host"))
	}
	wd := filepath.Join(string(filepath.Separator), "home", "me", "shop")
	got := shown(wd, []string{filepath.Join(wd, "vendor", ".git"), wd, filepath.Join(filepath.Dir(wd), "other"), filepath.Join(wd, "a\x1b[2Jb")})
	want := []string{filepath.Join("vendor", ".git"), wd, filepath.Join(filepath.Dir(wd), "other"), visible("a\x1b[2Jb")}
	if !slices.Equal(got, want) {
		t.Errorf("shown: %q, want %q", got, want)
	}
	if strings.ContainsRune(got[3], 0x1b) {
		t.Errorf("shown lets an escape character through: %q", got[3])
	}
	if got := neverMounted("/home/me", "").text(); got != "this folder is never mounted\n  /home/me\n  do: cd into a project directory first" {
		t.Errorf("neverMounted: %q", got)
	}
	if got := neverMounted("/home/me/.ssh", "it holds keys").text(); got != "this folder is never mounted: it holds keys\n  /home/me/.ssh" {
		t.Errorf("neverMounted with a kind: %q", got)
	}
	if got := unknownVariant("nope").text(); got != `unknown variant "nope"`+"\n  one of: "+strings.Join(Variants, " ") {
		t.Errorf("unknownVariant: %q", got)
	}
}

// A command line that does not fit a command is answered with what is wrong
// and how the command is called.
func TestUsageError(t *testing.T) {
	got := usageError("doctor", "unexpected argument %q", "--fix").text()
	if !strings.HasPrefix(got, "unexpected argument \"--fix\"\n  usage: ocbox doctor") {
		t.Errorf("usageError: %q", got)
	}
	for _, c := range ocCommands {
		lines := usageLines(c)
		if len(lines) == 0 || !strings.HasPrefix(lines[0], "usage: ocbox "+c) {
			t.Errorf("%s: usage lines %q", c, lines)
		}
		for _, l := range lines[1:] {
			if !strings.HasPrefix(l, "       ocbox "+c) {
				t.Errorf("%s: the first block of its help is not only call lines: %q", c, l)
			}
		}
	}
}

// Commands that do not look at every argument refuse one too many. Before,
// 'ocbox doctor --fix' ran as if nothing stood behind it.
func TestExtraArguments(t *testing.T) {
	for _, args := range [][]string{{"doctor", "--fix"}, {"version", "foo"}, {"up", "extra"}, {"down", "now"},
		{"restart", "x"}, {"status", "-v"}, {"allowlist", "x"}, {"log", "a", "b"}, {"fetchlog", "a", "b"},
		{"pull", "a", "b"}, {"approvals", "on", "x"}, {"help", "allow", "x"}, {"completion", "bash", "x"}} {
		f := newFakeDocker(t)
		a, out := f.app()
		err := a.Main(args)
		var m *Message
		if !errors.As(err, &m) {
			t.Errorf("%v: no error (%v)\n%s", args, err, out)
			continue
		}
		last := args[len(args)-1]
		if m.What != fmt.Sprintf("unexpected argument %q", last) || len(m.Where) == 0 || !strings.HasPrefix(m.Where[0], "usage: ocbox "+args[0]) {
			t.Errorf("%v: %q", args, m.text())
		}
		if len(f.calls("")) != 0 {
			t.Errorf("%v: docker was called: %v", args, f.calls(""))
		}
		if out.Len() != 0 {
			t.Errorf("%v: output before the error: %q", args, out)
		}
	}
	for c := range maxArgs {
		if !slices.Contains(ocCommands, c) {
			t.Errorf("maxArgs names %q, which is no command", c)
		}
	}
	// a word 'ocbox approvals' does not know
	f := newFakeDocker(t)
	a, _ := f.app()
	var m *Message
	if err := a.Main([]string{"approvals", "foo"}); !errors.As(err, &m) || m.What != `unknown word "foo"` {
		t.Errorf("approvals foo: %v", err)
	}
}

// What a step that takes long is called appears after slowAfter, and never
// for a step that is done before.
func TestSlow(t *testing.T) {
	old := slowAfter
	defer func() { slowAfter = old }()

	var errOut bytes.Buffer
	a := &App{Stdout: &bytes.Buffer{}, Stderr: &errOut}
	slowAfter = time.Hour
	ran := false
	a.slow("looking around", func() { ran = true })
	if !ran || errOut.Len() != 0 {
		t.Errorf("fast step: ran %v, output %q", ran, errOut.String())
	}
	slowAfter = time.Millisecond
	a.slow("looking around", func() { time.Sleep(200 * time.Millisecond) })
	if errOut.String() != "ocbox: looking around …\n" {
		t.Errorf("slow step: %q", errOut.String())
	}
}

// The search for git repositories runs once per phase: the result of the
// first run serves the later ones, until again asks for a fresh look.
func TestGitWalkKeepsResult(t *testing.T) {
	wd := t.TempDir()
	gitInit(t, wd)
	w := &gitWalk{a: &App{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}}
	dirs, _ := w.find(wd)
	if len(dirs) != 1 {
		t.Fatalf("dirs: %v", dirs)
	}
	gitInit(t, filepath.Join(wd, "sub"))
	if dirs, _ = w.find(wd); len(dirs) != 1 {
		t.Errorf("second find looked again: %v", dirs)
	}
	w.again()
	if dirs, _ = w.find(wd); len(dirs) != 2 {
		t.Errorf("find after again: %v", dirs)
	}
}

// messageCalls are the calls whose first text is the first line of a
// message, with the width that is left for the text itself: 80 columns less
// what ocbox puts in front ("ocbox: warning: ", "ocbox: error: ", "ocbox: ").
var messageCalls = map[string]struct{ arg, width int }{
	"note": {0, 64}, "usageError": {1, 66}, "info": {0, 73}, "say": {0, 73},
	"fmt.Errorf": {0, 66}, "errors.New": {0, 66},
}

var formatVerb = regexp.MustCompile(`%[-+# 0-9.]*[a-zA-Z]`)

// Every first line says what it is before it names a count, a path or a
// host, fits a terminal of 80 columns without its values, and has no hint
// behind a dash: the hint is the line 'do:'. The test reads the source,
// so a new message is held to the same form.
func TestMessageFirstLines(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no source files: %v", err)
	}
	fset := token.NewFileSet()
	seen := 0
	starts := map[string][]string{} // first three words -> the first lines that begin with them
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
			name := ""
			switch fn := call.Fun.(type) {
			case *ast.Ident:
				name = fn.Name
			case *ast.SelectorExpr:
				name = fn.Sel.Name
				if x, ok := fn.X.(*ast.Ident); ok && (x.Name == "fmt" || x.Name == "errors") {
					name = x.Name + "." + name
				}
			}
			c, ok := messageCalls[name]
			if !ok || len(call.Args) <= c.arg {
				return true
			}
			lit, ok := call.Args[c.arg].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			seen++
			where := fmt.Sprintf("%s:%d: %s(%q)", f, fset.Position(call.Pos()).Line, name, s)
			first, _, _ := strings.Cut(s, "\n")
			if n := utf8.RuneCountInString(formatVerb.ReplaceAllString(first, "")); n > c.width {
				t.Errorf("%s\n\tfirst line has %d characters without its values, more than %d", where, n, c.width)
			}
			// "%s …" is the line of slow, "%s: %w" hands on an error of the
			// system with the path in front, and info hands on a line of the
			// proxy as it is
			passedOn := first == "%s …" || first == "%s: %w" || (name == "info" && first == "%s")
			if !passedOn && regexp.MustCompile(`^(%[-+# 0-9.]*[a-zA-Z]|[0-9])`).MatchString(first) {
				t.Errorf("%s\n\tstarts with a value: the first words say what it is, a count goes to the end in parentheses", where)
			}
			if strings.Contains(s, " – ") {
				t.Errorf("%s\n\thint behind a dash: it is the line 'do:'", where)
			}
			if name == "note" || name == "usageError" {
				if key := firstWords(first, 3); !slices.Contains(starts[key], first) {
					starts[key] = append(starts[key], first)
				}
			}
			return true
		})
	}
	if seen < 150 {
		t.Errorf("only %d message texts found: does the test still read the source?", seen)
	}
	// Two messages are told apart by their first three words at the latest.
	// The same message with and without a reason behind it is one message.
	for key, lines := range starts {
		slices.Sort(lines)
		for i := 1; i < len(lines); i++ {
			if !strings.HasPrefix(lines[i], lines[0]) {
				t.Errorf("messages that begin alike (%q): %q", key, lines)
				break
			}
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
