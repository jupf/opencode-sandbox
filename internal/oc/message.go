package oc

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Message is the one form of everything ocbox says about a state:
//
//	ocbox: warning: new git repositories during this session (2)
//	  vendor/lib/.git
//	  tools/gen/.git
//	  do: check config and hooks there before using git, or delete them
//	  why: ocbox help warnings
//
// The first line says what it is, and its first words tell it apart from
// every other message: a count or a name never comes first, a count goes to
// the end in parentheses. Below it, indented: where (paths, hosts, names),
// then the one thing to do, then where the explanation is. A message that
// needs none of these is one line.
//
// A *Message is an error too: commands return it, and main prints it with
// "error:" in front.
type Message struct {
	What  string
	Where []string
	Do    string
	Why   string // the word behind 'ocbox help'
}

// note starts a message with its first line.
func note(format string, args ...any) *Message {
	return &Message{What: fmt.Sprintf(format, args...)}
}

// at adds the lines that say where: one path, host or name per line.
func (m *Message) at(lines ...string) *Message {
	m.Where = append(m.Where, lines...)
	return m
}

// do sets the one thing to do.
func (m *Message) do(format string, args ...any) *Message {
	m.Do = fmt.Sprintf(format, args...)
	return m
}

// why names the help page that explains the message.
func (m *Message) why(topic string) *Message {
	m.Why = topic
	return m
}

// Error is the message without "ocbox:" and its kind, as main prints it
// behind "ocbox: error: ".
func (m *Message) Error() string { return m.text() }

func (m *Message) text() string {
	var b strings.Builder
	b.WriteString(m.What)
	for _, l := range m.Where {
		b.WriteString("\n  " + l)
	}
	if m.Do != "" {
		b.WriteString("\n  do: " + m.Do)
	}
	if m.Why != "" {
		b.WriteString("\n  why: ocbox help " + m.Why)
	}
	return b.String()
}

// messageOf is err as a message of its own, for a 'do:' line below it: a
// copy of err when it is a message, its text as the first line otherwise.
func messageOf(err error) *Message {
	if m, ok := err.(*Message); ok {
		c := *m
		c.Where = append([]string{}, m.Where...)
		return &c
	}
	return &Message{What: err.Error()}
}

// ErrorText is how an error of a command is shown: "ocbox: error: " and the
// message, without a newline at the end.
func ErrorText(err error) string { return "ocbox: error: " + err.Error() }

// most lists what a message is about, at most max lines of it: a warning
// that scrolls off the screen is not read.
func most(items []string, max int) []string {
	if len(items) <= max {
		return items
	}
	return append(append([]string{}, items[:max]...), fmt.Sprintf("... and %d more", len(items)-max))
}

// usageError is the answer to a command line that does not fit a command:
// what is wrong, and below it how the command is called.
func usageError(cmd, format string, args ...any) *Message {
	return note(format, args...).at(usageLines(cmd)...)
}

// usageLines are the call lines of a command, the first lines of its help.
func usageLines(cmd string) []string {
	head, _, _ := strings.Cut(commandHelp[cmd], "\n\n")
	var out []string
	for i, l := range strings.Split(head, "\n") {
		if i == 0 {
			out = append(out, "usage: "+l)
		} else {
			out = append(out, "       "+l)
		}
	}
	return out
}

// counted is a count with its unit, for the parentheses at the end of a
// first line: "1 container", "2 containers".
func counted(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// unknownVariant is the answer to an image variant ocbox does not have.
func unknownVariant(v string) *Message {
	return note("unknown variant %q", v).at("one of: " + strings.Join(Variants, " "))
}

// shown are paths as a message lists them: below wd without wd in front
// (the user is in that folder), with nothing invisible in them.
func shown(wd string, paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if rel, err := filepath.Rel(wd, p); err == nil && wd != "" && rel != "." && !strings.HasPrefix(rel, "..") {
			p = rel
		}
		out = append(out, visible(p))
	}
	return out
}

// neverMounted refuses a folder as the folder of a session. kind says why,
// without it the folder is simply no project (a home directory, a drive).
func neverMounted(dir, kind string) *Message {
	if kind == "" {
		return note("this folder is never mounted").at(dir).do("cd into a project directory first")
	}
	return note("this folder is never mounted: %s", kind).at(dir)
}

// buildNetworkNote is said before a question that builds a project image.
const buildNetworkNote = "the build runs on your Docker engine, with full network access"
