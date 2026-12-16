package oc

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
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

// llmSessionDir holds "<container>.txt" with "<token> <subnet>" per session.
func llmSessionDir(dataDir string) string { return filepath.Join(dataDir, "run", "llm-sessions") }

// llmTokenDir holds "<container>.env", the token as an env file for the
// session's container.
func llmTokenDir(dataDir string) string { return filepath.Join(dataDir, "run", "llm-tokens") }

// LLMSessionsMount is where the gateway finds llmSessionDir (llm/main.go).
const LLMSessionsMount = "/run/ocbox-llm/sessions"

// llmSession makes up the token of a session in subnet and returns the env
// file that gives it to the container. done ends it.
func (a *App) llmSession(container, subnet string) (tokenFile string, done func(), err error) {
	if !subnetRe.MatchString(subnet) {
		return "", nil, errors.New("the session network has no subnet to bind the token of the LLM gateway to")
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", nil, err
	}
	token := "ocbox-" + hex.EncodeToString(buf)
	session := filepath.Join(llmSessionDir(a.S.DataDir), container+".txt")
	tokenFile = filepath.Join(llmTokenDir(a.S.DataDir), container+".env")
	done = func() {
		_ = os.Remove(session)
		_ = os.Remove(tokenFile)
	}
	for p, content := range map[string]string{
		session:   token + " " + subnet + "\n",
		tokenFile: "OCBOX_LLM_API_KEY=" + token + "\n",
	} {
		if err := writePrivate(p, content); err != nil {
			done()
			return "", nil, err
		}
	}
	return tokenFile, done, nil
}

// writePrivate writes a file only its owner reads, in a directory only its
// owner opens. Never over a file that is there: nobody else placed it.
func writePrivate(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	_ = os.Remove(path)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(content); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// pruneLLMSessions removes the tokens of sessions that are gone (ocbox
// killed, machine restarted). Files younger than a minute stay: their
// session may be starting right now.
func pruneLLMSessions(d *Docker, dataDir string) {
	for _, pattern := range []string{filepath.Join(llmSessionDir(dataDir), "*.txt"), filepath.Join(llmTokenDir(dataDir), "*.env")} {
		files, _ := filepath.Glob(pattern)
		for _, f := range files {
			fi, err := os.Stat(f)
			if err != nil || time.Since(fi.ModTime()) < time.Minute {
				continue
			}
			name := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(f), ".txt"), ".env")
			if !d.Exists("container", name) {
				_ = os.Remove(f)
			}
		}
	}
}
