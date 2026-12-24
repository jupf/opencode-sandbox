package oc

import "testing"

// A parser directive looks like a comment and is an instruction to the
// builder: "# syntax=<image>" has that image read the Dockerfile. The diff
// marks its name like an instruction instead of dimming the line.
func TestHighlightMarksParserDirectives(t *testing.T) {
	mark := func(before, name, after, base string) string {
		return before + ansiBold + ansiCyan + name + ansiReset + base + after
	}
	dim := func(text string) string { return ansiDim + text + ansiReset }
	for _, c := range []struct{ file, text, base, want string }{
		{"Dockerfile", "# syntax=docker/dockerfile:1", "", mark("# ", "syntax", "=docker/dockerfile:1", "")},
		{"Dockerfile", "# syntax=docker/dockerfile:1", ansiGreen, mark("# ", "syntax", "=docker/dockerfile:1", ansiGreen)},
		{"Dockerfile", "#escape=`", ansiRed, mark("#", "escape", "=`", ansiRed)},
		{"Dockerfile", "#\t Check = skip=all ", "", mark("#\t ", "Check", " = skip=all ", "")},
		// the first line of the template of 'ocbox project init'
		{"Dockerfile", "# check=skip=InvalidDefaultArgInFrom", "", mark("# ", "check", "=skip=InvalidDefaultArgInFrom", "")},
		{"tools.Dockerfile", "# syntax=a", "", mark("# ", "syntax", "=a", "")},
		// with "//" the builder only looks for the image
		{"Dockerfile", "//syntax=a", ansiGreen, mark("//", "syntax", "=a", ansiGreen)},
		{"Dockerfile", "// check=skip=all", "", "// check=skip=all"},
		// comments stay comments
		{"Dockerfile", "# tools", "", dim("# tools")},
		{"Dockerfile", "# NODE_VERSION=22", "", dim("# NODE_VERSION=22")},
		{"Dockerfile", "  # syntax=a", "", dim("  # syntax=a")},
		{"Dockerfile", "# syntax=", "", dim("# syntax=")},
		// and other files have no directives
		{"config", "# syntax=a", "", dim("# syntax=a")},
		{"setup.sh", "# check=x", ansiGreen, "# check=x"},
	} {
		if got := highlight(c.file, c.text, c.base); got != c.want {
			t.Errorf("highlight(%q, %q, %q) = %q, want %q", c.file, c.text, c.base, got, c.want)
		}
	}
}
