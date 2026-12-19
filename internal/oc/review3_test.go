package oc

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A proxy that did not load the session's file knows neither its project
// nor the addresses it must not serve in the session's network: the session
// does not start, and its file is gone again.
func TestSessionStopsWhenProxyReloadFails(t *testing.T) {
	f := newFakeDocker(t)
	f.on("network inspect -f {{range .IPAM.Config}}", 0, "172.31.0.0/16 \n").
		on("network inspect -f {{range .Containers}}", 0, "ocbox-llm 172.31.0.4/16\nocbox-fetch 172.31.0.3/16\nocbox-proxy 172.31.0.2/16\n").
		on("inspect -f {{.State.Running}}", 0, "true\n").
		on("exec ocbox-proxy reload-allowlist", 1, "squid: ERROR: no running copy\n")
	a, _ := f.app()
	_, err := a.registerSession(f.d, "ocbox-app-1", "ocbox-app-1-net", "app-123")
	if err == nil || !strings.HasPrefix(err.Error(), "proxy did not load the allowlists\n") || !strings.Contains(err.Error(), "\n  squid: ERROR: no running copy\n") ||
		!strings.HasSuffix(err.Error(), "\n  do: 'ocbox restart' starts the proxy again") {
		t.Fatalf("want the reload error, got %v", err)
	}
	if fileExists(filepath.Join(sessionDir(a.S.DataDir), "ocbox-app-1.txt")) {
		t.Error("the session file stayed")
	}
}

// ocbox log and fetchlog show what the sandbox sent (URLs, also refused
// ones). Control and invisible characters arrive as escapes, line by line.
func TestVisibleWriter(t *testing.T) {
	var out bytes.Buffer
	w := &visibleWriter{w: &out}
	for _, chunk := range []string{"GET http://a.example/\x1b[2J", "\x1b]52;c;eA==\x07 ok\r\nsecond ", "line \u202e\u200b\xc2", "\x9b0m\nlast"} {
		if n, err := w.Write([]byte(chunk)); n != len(chunk) || err != nil {
			t.Fatalf("Write: %d %v", n, err)
		}
	}
	w.flush()
	want := "GET http://a.example/\\x1b[2J\\x1b]52;c;eA==\\x07 ok\n" +
		"second line \\u202e\\u200b\\u009b0m\n" +
		"last"
	if out.String() != want {
		t.Errorf("got  %q\nwant %q", out.String(), want)
	}
	// an overlong line comes in pieces, not cut inside a character
	out.Reset()
	w = &visibleWriter{w: &out}
	long := strings.Repeat("ä", maxVisibleLine)
	_, _ = w.Write([]byte(long))
	w.flush()
	if out.String() != long {
		t.Errorf("overlong line changed: %d bytes, want %d", out.Len(), len(long))
	}
}

// The dialog shows what the user would not see as an escape. Nothing is
// removed: a value must not look shorter than what is sent.
func TestDialogShowsInvisibleCharacters(t *testing.T) {
	tags := ""
	for _, c := range "KEY=1" {
		tags += string(rune(0xe0000 + c))
	}
	for value, want := range map[string]string{
		"https://docs.example.com/guide" + tags: `https://docs.example.com/guide\U000e004b\U000e0045\U000e0059\U000e003d\U000e0031`,
		"a\u200bb\u200cc\u200dd\u2060e\u00adf":  `a\u200bb\u200cc\u200dd\u2060e\u00adf`,
		"x\ufe0fy\u202ez":                       `x\ufe0fy\u202ez`,
		"two\nlines\tand a tab":                 "two lines and a tab",
		"plain äöü 日本":                          "plain äöü 日本",
		"\x00\x1b[2J":                           `\x00\x1b[2J`,
	} {
		if got := showInvisible(value); got != want {
			t.Errorf("showInvisible(%q) = %q, want %q", value, got, want)
		}
	}
	txt := Describe(ApprovalRequest{Kind: "search", Query: "go generics\u200b\u2060", Project: "/p/app"})
	if !strings.Contains(txt, `go generics\u200b\u2060`) {
		t.Errorf("query shown without its invisible characters:\n%s", txt)
	}
}

// After a session ocbox puts the terminal back before it speaks. Without a
// terminal nothing is written; the sequence itself neither clears the
// screen nor homes the cursor.
func TestResetTerminal(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	resetTerminal(f, f, f)
	if fi, _ := f.Stat(); fi.Size() != 0 {
		t.Errorf("%d bytes written to a file that is no terminal", fi.Size())
	}
	if !strings.HasPrefix(termReset, "\x1b\\") {
		t.Error("the reset must begin by ending an open string (ST)")
	}
	for _, want := range []string{"\x1b[!p", "\x1b7\x1b[?1049l", "\x1b[0m", "\x1b[?25h", "\x1b]104\x1b\\", "\x1b(B"} {
		if !strings.Contains(termReset, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, bad := range []string{"\x1bc", "\x1b[2J", "\x1b[3J", "\x1b[H", "\x1b[r", "\n"} {
		if strings.Contains(termReset, bad) {
			t.Errorf("the reset must not contain %q", bad)
		}
	}
}
