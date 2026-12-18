package oc

import (
	"os"
	"time"
)

// The terminal after a session.
//
// During a session the terminal belongs to the container: every byte the
// agent prints reaches it, control sequences included. What ocbox says after
// the session (new git repositories, an unfinished rebase, denied hosts) is
// what the user relies on, so it must not depend on the state the session
// left behind: text in the colour of the background, an alternate screen
// that disappears with the next program, a scroll region of one line, a
// character set that turns letters into line graphics, a string that never
// ended and swallows everything that follows. ocbox puts the terminal back
// before its first own line and discards input that is waiting: a terminal
// answers some sequences by "typing" the answer, and that answer must not be
// read as the user's Enter.
//
// The sequences do not clear the screen and do not move the cursor on a
// terminal that is in its normal state. A terminal that does not know one
// of them ignores it.
const termReset = "\x1b\\" + // ST: ends a string the session left open (OSC, DCS, APC)
	"\x1b%G" + // UTF-8
	"\x1b(B\x1b)B\x0f" + // ASCII in G0 and G1, G0 active
	"\x1b[!p" + // DECSTR, soft reset: attributes, scroll region, origin and insert mode, cursor visible
	"\x1b7\x1b[?1049l" + // main screen (the cursor saved first: on the main screen it stays where it is)
	"\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1004l\x1b[?1005l\x1b[?1006l\x1b[?1015l" + // no mouse and focus reports
	"\x1b[?2004l" + // no bracketed paste
	"\x1b[?5l\x1b[?7h\x1b[?25h" + // normal video, autowrap, cursor visible
	"\x1b[>4;0m\x1b[0m" + // keys as usual (modifyOtherKeys), no attributes
	"\x1b]104\x1b\\\x1b]110\x1b\\\x1b]111\x1b\\\x1b]112\x1b\\" // palette, text, background and cursor colour as configured

// termSettle is how long ocbox waits for answers of the terminal to arrive
// before it discards the input.
var termSettle = 50 * time.Millisecond

// resetTerminal puts the terminal back after a session: the first of outs
// that is a terminal gets termReset, and input waiting on in is discarded.
// Without a terminal it does nothing.
func resetTerminal(in *os.File, outs ...*os.File) {
	for _, out := range outs {
		if isTerminal(out) {
			termWrite(out, termReset)
			break
		}
	}
	if isTerminal(in) {
		time.Sleep(termSettle)
		flushInput(in)
	}
}
