package oc

import (
	"os"
	"strings"
	"testing"
)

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
