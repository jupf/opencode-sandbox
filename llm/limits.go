package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Limits of a session: how many requests to the model, and until when.
//
// The limits are in the file of the session (sessions.go), which the gateway
// only reads. The counts it keeps in a directory of its own, one file per
// session, "<hash of the token> <n>": a gateway that starts again goes on
// where the last one was. A session with a limit whose count cannot be
// written sends nothing more, or a restart would give it the limit again.
//
// A session over its limit gets 402 with reasonHeader "limit". OpenCode
// takes a 402 for a used-up quota: it stops the run with an error at once
// and does not retry (429 and 5xx it retries for minutes, a 403 it reports
// as a problem with the key).

// counter counts the requests to the model of every session, with a limit
// or without: `ocbox status` shows the counts.
type counter struct {
	dir  string // of the files ("": only in memory)
	mu   sync.Mutex
	used map[string]*use // by token
}

type use struct {
	name string
	n    int
}

func newCounter(dir string) *counter { return &counter{dir: dir, used: map[string]*use{}} }

// check says why a request of s must not go to the LLM server ("": it
// may), and counts nothing. toModel: it is one to the model.
func (c *counter) check(s *session, now time.Time, toModel bool) string {
	if s.unknown != "" {
		return fmt.Sprintf("the file of this session names a limit that this LLM gateway does not know (%s). The images are older than ocbox: ocbox pull", s.unknown)
	}
	if !s.until.IsZero() && !now.Before(s.until) {
		return "the time limit of this session ended at " + s.until.UTC().Format(time.RFC3339)
	}
	if !toModel {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.usedUp(s, c.of(s))
}

// take is check for a request that goes to the server now: one to the
// model is counted.
func (c *counter) take(s *session, now time.Time, toModel bool) string {
	if why := c.check(s, now, toModel); why != "" || !toModel {
		return why
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	u := c.of(s)
	// again: others may have been counted since
	if why := c.usedUp(s, u); why != "" {
		return why
	}
	u.n++
	if err := c.save(s.token, u); err != nil {
		log.Printf("count of %s not saved: %v", s.name, err)
		if s.requests > 0 {
			return "the LLM gateway cannot save how many it has sent"
		}
	}
	return ""
}

func (c *counter) usedUp(s *session, u *use) string {
	if s.requests > 0 && u.n >= s.requests {
		return fmt.Sprintf("the %d requests to the model that this session may send are used up", s.requests)
	}
	return ""
}

// of is the count of a session, from its file when this gateway has not
// seen it yet. The hash tells it from an earlier session of the same name.
func (c *counter) of(s *session) *use {
	u := c.used[s.token]
	if u == nil {
		u = &use{name: s.name}
		if c.dir != "" {
			data, _ := os.ReadFile(c.file(u))
			if f := strings.Fields(string(data)); len(f) == 2 && f[0] == tokenHash(s.token) {
				u.n, _ = strconv.Atoi(f[1])
			}
		}
		c.used[s.token] = u
	}
	return u
}

func (c *counter) file(u *use) string { return filepath.Join(c.dir, u.name+".txt") }

// save writes the count in one step: a gateway that ends in the middle
// leaves the old file.
func (c *counter) save(token string, u *use) error {
	if c.dir == "" {
		return nil
	}
	tmp := filepath.Join(c.dir, u.name+".new")
	if err := os.WriteFile(tmp, fmt.Appendf(nil, "%s %d\n", tokenHash(token), u.n), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.file(u))
}

func tokenHash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:8])
}

// counts returns the requests to the model per session, by the name of its
// file (its container), for the sessions in dir. Counts of sessions whose
// file is gone are dropped.
func (c *counter) counts(dir string) map[string]int {
	live := map[string]*session{}
	files, _ := filepath.Glob(filepath.Join(dir, "*.txt"))
	for _, f := range files {
		if s := readSession(f); s != nil {
			live[s.token] = s
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for token := range c.used {
		if live[token] == nil {
			delete(c.used, token)
		}
	}
	out := map[string]int{}
	for _, s := range live {
		if u := c.of(s); u.n > 0 {
			out[u.name] += u.n
		}
	}
	return out
}

// usageAddr is where the gateway tells the counts, on its own loopback: the
// sessions cannot reach it, `docker exec ocbox-llm /ocbox-llm usage` can.
const usageAddr = "127.0.0.1:8081"

// serveUsage answers GET /usage with the counts as JSON.
func serveUsage(c *counter, dir string) error {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /usage", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(c.counts(dir))
	})
	srv := &http.Server{Addr: usageAddr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	return srv.ListenAndServe()
}

// runUsage is the mode "usage": it prints the counts of the running gateway.
func runUsage(out io.Writer) error {
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Get("http://" + usageAddr + "/usage")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("usage: HTTP %d", resp.StatusCode)
	}
	_, err = io.Copy(out, io.LimitReader(resp.Body, 1<<20))
	return err
}
