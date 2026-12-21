package main

import (
	"crypto/subtle"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Who may use the gateway, and how much.
//
// Every session has a token of its own and a network of its own. ocbox
// writes both into one file per session, "<token> <subnet>", when the
// session starts, and removes the file when it ends. A token counts only
// for a request from that network: taken along to another session, to
// another container or to the host it is worth nothing, and after the
// session it is gone.
//
// A session that runs without anyone watching gets limits, as further
// fields of the same line:
//
//	requests=<n>      at most n requests to the model (POST), counted by
//	                  the gateway (limits.go)
//	until=<time>      nothing at all after this moment (RFC 3339)
//	server-tools=0    never forward what makes the LLM server act itself,
//	                  even if the image was built with LLM_SERVER_TOOLS=1
//
// A session without these fields has no limit. A field this gateway does
// not know stops the session instead of being ignored: a limit that ocbox
// set must not get lost because the gateway is older than ocbox.

// session is what the file of a session says.
type session struct {
	name     string // the file name without .txt: the container of the session
	token    string
	subnet   *net.IPNet
	requests int       // 0: no limit
	until    time.Time // zero: none
	noTools  bool      // server-tools=0
	unknown  string    // name of a field the gateway does not understand
}

// sessions finds the session a token belongs to, for a request from this
// address (nil: none).
type sessions interface {
	find(token string, from net.IP) *session
}

// minToken: shorter than this is no token of ocbox (an empty or cut file).
const minToken = 32

// sessionDir is a directory of session files. It is read for every request:
// a handful of small files, and a session that started a moment ago counts
// at once, as does a limit that changed.
type sessionDir string

func (dir sessionDir) find(token string, from net.IP) *session {
	if len(token) < minToken || from == nil {
		return nil
	}
	files, _ := filepath.Glob(filepath.Join(string(dir), "*.txt"))
	var found *session
	for _, f := range files {
		s := readSession(f)
		// every file is compared, in constant time: how long the answer
		// takes says nothing about a token
		if s != nil && len(s.token) >= minToken && subtle.ConstantTimeCompare([]byte(token), []byte(s.token)) == 1 && s.subnet.Contains(from) {
			found = s
		}
	}
	return found
}

// readSession reads the file of a session (nil: no session in it).
func readSession(path string) *session {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	data, _ := io.ReadAll(io.LimitReader(f, 1024))
	return parseSession(strings.TrimSuffix(filepath.Base(path), ".txt"), string(data))
}

// parseSession reads "<token> <subnet> [field=value ...]".
func parseSession(name, line string) *session {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return nil
	}
	_, subnet, err := net.ParseCIDR(fields[1])
	if err != nil {
		return nil
	}
	s := &session{name: name, token: fields[0], subnet: subnet}
	for _, f := range fields[2:] {
		key, value, _ := strings.Cut(f, "=")
		ok := false
		switch key {
		case "requests":
			n, err := strconv.Atoi(value)
			s.requests, ok = n, err == nil && n > 0
		case "until":
			t, err := time.Parse(time.RFC3339, value)
			s.until, ok = t, err == nil
		case "server-tools":
			s.noTools, ok = true, value == "0"
		}
		if !ok && s.unknown == "" {
			// only the name goes into the answer, never the value
			s.unknown = key
			if len(key) > 40 || key == "" {
				s.unknown = "?"
			}
		}
	}
	return s
}
