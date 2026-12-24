package oc

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The token of a session for the LLM gateway.
//
// The sandbox must not hold the key of the LLM server, so it holds a token
// that only the gateway accepts. Every session gets its own: ocbox makes it
// up when the session starts, tells the gateway which network it belongs to
// (one file per session in llmSessionDir, mounted read-only into the
// gateway) and hands it to the session as its LLM key. The gateway accepts
// it from that network only. When the session ends, the file goes and the
// token with it. A token that an agent wrote into a project, sent to a web
// page or passed to another session is worth nothing there.

// llmSessionDir holds "<container>.txt" with "<token> <subnet>" per session,
// followed by the limits of the session, if it has any (LLMLimits).
func llmSessionDir(dataDir string) string { return filepath.Join(dataDir, "run", "llm-sessions") }

// llmTokenDir holds "<container>.env", the token as an env file for the
// session's container.
func llmTokenDir(dataDir string) string { return filepath.Join(dataDir, "run", "llm-tokens") }

// llmTokenFile is the env file with the token of the session in container.
func llmTokenFile(dataDir, container string) string {
	return filepath.Join(llmTokenDir(dataDir), container+".env")
}

// llmCountDir holds "<container>.txt" with the number of requests a session
// has sent to the model: the gateway writes it (llm/limits.go), so that a
// limit holds when the gateway starts again. It is the only directory the
// gateway writes to, and ocbox only removes files there.
func llmCountDir(dataDir string) string { return filepath.Join(dataDir, "run", "llm-counts") }

// LLMCountsMount is where the gateway finds llmCountDir (llm/main.go).
const LLMCountsMount = "/run/ocbox-llm/counts"

// LLMSessionsMount is where the gateway finds llmSessionDir (llm/main.go).
const LLMSessionsMount = "/run/ocbox-llm/sessions"

// LLMLimits are the limits of a session at the LLM gateway, for a session
// that runs without anyone watching. The zero value has none: an
// interactive session. The gateway reads them from the file of the session
// (llm/sessions.go) and refuses a field it does not know.
type LLMLimits struct {
	Requests      int       // requests to the model; 0: no limit
	Until         time.Time // nothing after this moment; zero: no time limit
	NoServerTools bool      // never the tools of the LLM server, whatever the build says
}

// fields is the part of the session line after "<token> <subnet>".
func (l LLMLimits) fields() string {
	var f []string
	if l.Requests > 0 {
		f = append(f, fmt.Sprintf("requests=%d", l.Requests))
	}
	if !l.Until.IsZero() {
		f = append(f, "until="+l.Until.UTC().Format(time.RFC3339))
	}
	if l.NoServerTools {
		f = append(f, "server-tools=0")
	}
	return strings.Join(f, " ")
}

// readLLMLimits reads the limits from the session file of a container (none
// when it has none or the file is gone).
func readLLMLimits(dataDir, container string) LLMLimits {
	data, err := os.ReadFile(filepath.Join(llmSessionDir(dataDir), container+".txt"))
	if err != nil {
		return LLMLimits{}
	}
	var l LLMLimits
	fields := strings.Fields(string(data))
	for i, f := range fields {
		if i < 2 {
			continue
		}
		key, value, _ := strings.Cut(f, "=")
		switch key {
		case "requests":
			l.Requests, _ = strconv.Atoi(value)
		case "until":
			l.Until, _ = time.Parse(time.RFC3339, value)
		case "server-tools":
			l.NoServerTools = value == "0"
		}
	}
	return l
}

// llmSession makes up the token of a session in subnet and returns the env
// file that gives it to the container. done ends it.
func (a *App) llmSession(container, subnet string, limits LLMLimits) (tokenFile string, done func(), err error) {
	if !subnetRe.MatchString(subnet) {
		return "", nil, errors.New("session network has no subnet to bind the LLM gateway token to")
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", nil, err
	}
	token := "ocbox-" + hex.EncodeToString(buf)
	session := filepath.Join(llmSessionDir(a.S.DataDir), container+".txt")
	tokenFile = llmTokenFile(a.S.DataDir, container)
	done = func() {
		_ = os.Remove(session)
		_ = os.Remove(tokenFile)
		_ = os.Remove(filepath.Join(llmCountDir(a.S.DataDir), container+".txt"))
	}
	for p, content := range map[string]string{
		session:   strings.TrimSpace(token+" "+subnet+" "+limits.fields()) + "\n",
		tokenFile: "OCBOX_LLM_API_KEY=" + token + "\n",
	} {
		if err := writePrivate(p, content); err != nil {
			done()
			return "", nil, err
		}
	}
	return tokenFile, done, nil
}

// writePrivate writes a file only its owner reads (0600), in one step:
// whoever reads the path gets the old content or the new one, never a
// part, and never a file that is open to others for a moment.
func writePrivate(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*") // 0600
	if err != nil {
		return err
	}
	_, err = f.WriteString(content)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// pruneLLMSessions removes the tokens of sessions that are gone (ocbox
// killed, machine restarted). Files younger than a minute stay: their
// session may be starting right now.
func pruneLLMSessions(d *Docker, dataDir string) {
	for _, pattern := range []string{filepath.Join(llmSessionDir(dataDir), "*.txt"), filepath.Join(llmTokenDir(dataDir), "*.env"), filepath.Join(llmCountDir(dataDir), "*")} {
		files, _ := filepath.Glob(pattern)
		for _, f := range files {
			fi, err := os.Stat(f)
			if err != nil || time.Since(fi.ModTime()) < time.Minute {
				continue
			}
			name := strings.TrimSuffix(filepath.Base(f), filepath.Ext(f))
			if !d.Exists("container", name) {
				_ = os.Remove(f)
			}
		}
	}
}
