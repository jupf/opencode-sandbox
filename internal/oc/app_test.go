package oc

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// Everything in front of -- belongs to ocbox: an unknown word or option never
// starts a session, whether it looks like a typo, an OpenCode command, an
// OpenCode option or a path.
func TestUnknownWordIsAnError(t *testing.T) {
	for word, want := range map[string]string{
		"run":           "command of OpenCode, not of ocbox: run\n  do: pass it on with: ocbox -- run x",
		"models":        "ocbox -- models",
		"frobnicate":    "'ocbox help' lists the commands",
		"../other/repo": "ocbox -- ../other/repo",
		"statsu":        "unknown command \"statsu\"\n  do: ocbox status (",
		"-c":            "options of OpenCode go behind --: ocbox -- -c x",
		"--model":       `unknown option "--model"`,
	} {
		f := newFakeDocker(t)
		a, _ := f.app()
		err := a.Main([]string{word, "x"})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", word, err, want)
		}
		if len(f.calls("")) != 0 {
			t.Errorf("%s: docker was called: %v", word, f.calls(""))
		}
	}
}

func TestVariantOption(t *testing.T) {
	a, out := newFakeDocker(t).app()
	if err := a.Main([]string{"--variant", "node", "help", "up"}); err != nil || a.S.Variant != "node" || !strings.HasPrefix(out.String(), "ocbox up") {
		t.Errorf("--variant node: %v, variant %q, out %q", err, a.S.Variant, out.String())
	}
	a, _ = newFakeDocker(t).app()
	if err := a.Main([]string{"--variant=java", "help", "up"}); err != nil || a.S.Variant != "java" {
		t.Errorf("--variant=java: %v %q", err, a.S.Variant)
	}
	for _, args := range [][]string{{"--variant"}, {"--variant", "cobol"}, {"--variant=", "shell"}} {
		a, _ = newFakeDocker(t).app()
		if err := a.Main(args); err == nil || !strings.Contains(err.Error(), "base node java") {
			t.Errorf("%v: %v", args, err)
		}
	}
}

func TestNearCommand(t *testing.T) {
	for word, want := range map[string]string{
		"statsu": "status", "alow": "allow", "allwo": "allow", "docter": "doctor", "blocke": "blocked",
		"pul": "", "run": "", "stats": "", "models": "", "serve": "", "-c": "", "./x": "", "status": "",
		"sessions": "", "upgrade": "", "export": "", "shel": "shell", "aprovals": "approvals",
	} {
		if got := nearCommand(word, ocCommands); got != want {
			t.Errorf("nearCommand(%q) = %q, want %q", word, got, want)
		}
	}
	// every command of the completion tree is one ocbox handles itself
	for _, c := range completionTree(true) {
		found := false
		for _, k := range ocCommands {
			found = found || k == c.Name
		}
		if !found {
			t.Errorf("%s is missing in ocCommands", c.Name)
		}
	}
}

func TestTypoDoesNotStartASession(t *testing.T) {
	f := newFakeDocker(t)
	a, _ := f.app()
	err := a.Main([]string{"statsu"})
	if err == nil || !strings.Contains(err.Error(), "ocbox status") || !strings.Contains(err.Error(), "ocbox -- statsu") {
		t.Errorf("err = %v", err)
	}
	if len(f.calls("")) != 0 {
		t.Errorf("docker was called: %v", f.calls(""))
	}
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

// The environment can move the data folder to one that somebody prepared.
// A record of confirmed warnings in it does not count: the start waits, and
// what the user confirms then is recorded with the account.
func TestConfirmedWarningsStayWithTheAccount(t *testing.T) {
	a, _ := newFakeDocker(t).app()
	a.warn(note("a warning before the start"))
	_, confirmed := a.unseenWarnings("key")
	confirmed() // the record as a start writes it into its data folder
	if unseen, _ := a.unseenWarnings("key"); unseen {
		t.Fatal("the confirmed warning asks again")
	}
	prepared := filepath.Join(a.S.DataDir, "warnings-seen", "key.txt")
	a.S.AccountDataDir = t.TempDir() // the data folder came with the environment
	unseen, confirmed := a.unseenWarnings("key")
	if !unseen {
		t.Fatal("a record in the folder that the environment chose counts")
	}
	confirmed()
	if unseen, _ := a.unseenWarnings("key"); unseen {
		t.Error("the confirmed warning asks again")
	}
	if !fileExists(filepath.Join(a.S.AccountDataDir, "warnings-seen", "key.txt")) {
		t.Error("not recorded in the data folder of the account")
	}
	// a start without warnings drops the record of the account, not a file
	// in the other folder
	a.startWarnings = nil
	a.unseenWarnings("key")
	if fileExists(filepath.Join(a.S.AccountDataDir, "warnings-seen", "key.txt")) || !fileExists(prepared) {
		t.Error("the record of the account stays, or the other folder was touched")
	}
}
