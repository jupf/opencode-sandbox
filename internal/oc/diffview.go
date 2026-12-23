package oc

import (
	"fmt"
	"os"
	"strings"
)

// The diff of a project image or a draft in colour.
//
// DescribeChanges writes plain text (every byte of the project already
// passed through visible, so the text holds no control characters). In a
// terminal that shows colours, showChanges adds them: file headers stand out,
// added lines are green, removed lines red, and Dockerfile instructions and
// comments are marked. The colours are added after visible, so a file of the
// project can never bring its own sequences into them. A header can not be
// faked by a line of a file either: content lines always begin with "+ ",
// "- " or two spaces, headers with three equal marks and a space.

const (
	ansiReset  = "\x1b[0m"
	ansiBold   = "\x1b[1m"
	ansiDim    = "\x1b[2m"
	ansiRed    = "\x1b[31m"
	ansiGreen  = "\x1b[32m"
	ansiYellow = "\x1b[33m"
	ansiCyan   = "\x1b[36m"
	ansiHeader = "\x1b[1;7m" // bold, reversed: a bar across the name
)

// dockerInstructions are the instructions of a Dockerfile (upper case, as
// the Dockerfiles of ocbox write them).
var dockerInstructions = map[string]bool{
	"ADD": true, "ARG": true, "CMD": true, "COPY": true, "ENTRYPOINT": true, "ENV": true,
	"EXPOSE": true, "FROM": true, "HEALTHCHECK": true, "LABEL": true, "MAINTAINER": true,
	"ONBUILD": true, "RUN": true, "SHELL": true, "STOPSIGNAL": true, "USER": true,
	"VOLUME": true, "WORKDIR": true,
}

// showChanges prints the output of DescribeChanges, in colour where the
// terminal shows colours.
func (a *App) showChanges(changes string) {
	if a.Stderr == os.Stderr && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" {
		if restore, ok := colorConsole(os.Stderr); ok {
			defer restore()
			fmt.Fprintf(a.Stderr, "\n%s\n", colorizeChanges(changes))
			return
		}
	}
	fmt.Fprintf(a.Stderr, "\n%s\n", changes)
}

// colorizeChanges adds colours to the output of DescribeChanges.
func colorizeChanges(s string) string {
	lines := strings.Split(s, "\n")
	file := ""
	for i, l := range lines {
		switch {
		case isChangeHeader(l):
			// the name between the mark and " (new)" etc.
			name := l[4:]
			if k := strings.LastIndex(name, " ("); k >= 0 {
				name = name[:k]
			}
			file = name
			color := ansiYellow
			switch l[0] {
			case '+':
				color = ansiGreen
			case '-':
				color = ansiRed
			}
			lines[i] = ansiHeader + color + " " + l + " " + ansiReset
		case strings.HasPrefix(l, "!!!"):
			lines[i] = ansiBold + ansiYellow + l + ansiReset
		case strings.HasPrefix(l, "Files ("):
			file = ""
			lines[i] = ansiBold + l + ansiReset
		case strings.HasPrefix(l, "+ "):
			lines[i] = ansiGreen + "+ " + highlight(file, l[2:], ansiGreen) + ansiReset
		case strings.HasPrefix(l, "- "):
			lines[i] = ansiRed + "- " + highlight(file, l[2:], ansiRed) + ansiReset
		case l == "  ..." || strings.HasPrefix(l, "  ("):
			lines[i] = ansiDim + l + ansiReset
		case strings.HasPrefix(l, "  ") && file != "":
			lines[i] = "  " + highlight(file, l[2:], "")
		}
	}
	return strings.Join(lines, "\n")
}

// isChangeHeader reports whether l starts the part of one file.
func isChangeHeader(l string) bool {
	return len(l) > 4 && l[3] == ' ' && (strings.HasPrefix(l, "+++") || strings.HasPrefix(l, "***") || strings.HasPrefix(l, "---"))
}

// highlight marks the instruction of a Dockerfile line and comments of
// Dockerfiles, shell scripts and the files of .sandbox (allowlist.txt,
// config). base is the colour of the line, put back after a mark.
func highlight(file, text, base string) string {
	trimmed := strings.TrimLeft(text, " \t")
	indent := text[:len(text)-len(trimmed)]
	dockerfile := file == "Dockerfile" || strings.HasSuffix(file, ".Dockerfile") || strings.HasSuffix(file, ".dockerfile")
	if dockerfile {
		// a parser directive looks like a comment and is an instruction to
		// the builder. Marked by its form alone: a diff shows the lines
		// that changed, not where in the file they are.
		for _, comment := range []string{"#", "//"} {
			before, name, _, ok := parserDirective(text, comment)
			// with "//" the builder only looks for the image that reads the file
			if ok && (comment == "#" || strings.EqualFold(name, "syntax")) {
				return before + ansiBold + ansiCyan + name + ansiReset + base + text[len(before)+len(name):]
			}
		}
	}
	if strings.HasPrefix(trimmed, "#") && hashComments(file) {
		if base != "" {
			return text // added or removed: the line keeps its colour
		}
		return ansiDim + text + ansiReset
	}
	if !dockerfile {
		return text
	}
	word, rest, _ := strings.Cut(trimmed, " ")
	if !dockerInstructions[strings.ToUpper(word)] {
		return text
	}
	if rest != "" || strings.HasSuffix(trimmed, " ") {
		rest = " " + rest
	}
	return indent + ansiBold + ansiCyan + word + ansiReset + base + rest
}

// hashComments reports whether lines starting with # are comments in file.
func hashComments(file string) bool {
	switch {
	case file == "Dockerfile", file == "config", file == projectRequestName,
		strings.HasSuffix(file, ".sh"), strings.HasSuffix(file, ".bash"),
		strings.HasSuffix(file, ".Dockerfile"), strings.HasSuffix(file, ".dockerfile"),
		strings.HasSuffix(file, ".txt"), strings.HasSuffix(file, ".conf"),
		strings.HasSuffix(file, ".yml"), strings.HasSuffix(file, ".yaml"), strings.HasSuffix(file, ".toml"):
		return true
	}
	return false
}
