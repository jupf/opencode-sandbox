package oc

import (
	"bytes"
	"strings"
	"testing"
)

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
