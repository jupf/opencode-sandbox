package oc

import (
	"bytes"
	"errors"
	"io"
	"os/exec"
	"strings"
	"unicode/utf8"
)

// runFiltered runs a program and passes its output on line by line, each
// line through visible: for output that holds text from a sandbox.
func runFiltered(path string, args []string, stdout, stderr io.Writer) error {
	cmd := exec.Command(path, args...)
	out, errOut := &visibleWriter{w: stdout}, &visibleWriter{w: stderr}
	cmd.Stdout, cmd.Stderr = out, errOut
	err := cmd.Run()
	out.flush()
	errOut.flush()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ExitCode(ee.ExitCode())
	}
	return err
}

// visibleWriter passes text on line by line, each line through visible.
type visibleWriter struct {
	w   io.Writer
	buf []byte
}

// maxVisibleLine: a longer line is passed on in pieces.
const maxVisibleLine = 64 << 10

func (v *visibleWriter) Write(p []byte) (int, error) {
	v.buf = append(v.buf, p...)
	for {
		i, end := bytes.IndexByte(v.buf, '\n'), "\n"
		if i < 0 {
			if len(v.buf) < maxVisibleLine {
				return len(p), nil
			}
			// a piece of an overlong line; not cut inside a character
			i, end = len(v.buf), ""
			for k := 1; k <= utf8.UTFMax && k <= len(v.buf); k++ {
				if utf8.RuneStart(v.buf[len(v.buf)-k]) {
					if !utf8.FullRune(v.buf[len(v.buf)-k:]) {
						i = len(v.buf) - k
					}
					break
				}
			}
		}
		line := strings.TrimSuffix(string(v.buf[:i]), "\r")
		if _, err := io.WriteString(v.w, visible(line)+end); err != nil {
			return len(p), err
		}
		v.buf = v.buf[i+len(end):]
	}
}

// flush passes on a last line without a line end.
func (v *visibleWriter) flush() {
	if len(v.buf) > 0 {
		_, _ = io.WriteString(v.w, visible(string(v.buf)))
		v.buf = nil
	}
}
