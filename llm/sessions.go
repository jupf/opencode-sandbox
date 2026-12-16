package main

import (
	"crypto/subtle"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
)

// Who may use the gateway.
//
// Every session has a token of its own and a network of its own. ocbox
// writes both into one file per session, "<token> <subnet>", when the
// session starts, and removes the file when it ends. A token counts only
// for a request from that network: taken along to another session, to
// another container or to the host it is worth nothing, and after the
// session it is gone.

// sessions says whether a token is the one of the session that a request
// from this address belongs to.
type sessions interface {
	accepts(token string, from net.IP) bool
}

// minToken: shorter than this is no token of ocbox (an empty or cut file).
const minToken = 32

// sessionDir is a directory of session files. It is read for every request:
// a handful of small files, and a session that started a moment ago counts
// at once.
type sessionDir string

func (dir sessionDir) accepts(token string, from net.IP) bool {
	if len(token) < minToken || from == nil {
		return false
	}
	files, _ := filepath.Glob(filepath.Join(string(dir), "*.txt"))
	ok := false
	for _, f := range files {
		want, subnet := readSession(f)
		// every file is compared, in constant time: how long the answer
		// takes says nothing about a token
		if len(want) >= minToken && subtle.ConstantTimeCompare([]byte(token), []byte(want)) == 1 && subnet != nil && subnet.Contains(from) {
			ok = true
		}
	}
	return ok
}

// readSession reads "<token> <subnet>" from a session file.
func readSession(path string) (token string, subnet *net.IPNet) {
	f, err := os.Open(path)
	if err != nil {
		return "", nil
	}
	defer f.Close()
	data, _ := io.ReadAll(io.LimitReader(f, 1024))
	fields := strings.Fields(string(data))
	if len(fields) < 2 {
		return "", nil
	}
	if _, subnet, err = net.ParseCIDR(fields[1]); err != nil {
		return "", nil
	}
	return fields[0], subnet
}
