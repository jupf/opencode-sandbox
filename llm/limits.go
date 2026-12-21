package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"sync"
	"time"
)

// Limits of a session: how many requests to the model, and until when.
//
// The limits are in the file of the session (sessions.go), the counts here,
// in memory: the gateway runs with a read-only root and gets the session
// files read-only. After a restart of the gateway the counts start at 0
// again; the time limit is in the file and stays.
//
// A session over its limit gets 402 with reasonHeader "limit". OpenCode
// takes a 402 for a used-up quota: it stops the run with an error at once
// and does not retry (429 and 5xx it retries for minutes, a 403 it reports
// as a problem with the key).

// counter counts the requests to the model of every session, with a limit
// or without: `ocbox status` shows the counts.
type counter struct {
	mu   sync.Mutex
	used map[string]*use // by token
}

type use struct {
	name string
	n    int
}

func newCounter() *counter { return &counter{used: map[string]*use{}} }

// take says why a request of s must not go to the LLM server ("": it may)
// and counts it when it is one to the model and may go.
func (c *counter) take(s *session, now time.Time, toModel bool) string {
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
	u := c.used[s.token]
	if u == nil {
		u = &use{name: s.name}
		c.used[s.token] = u
	}
	if s.requests > 0 && u.n >= s.requests {
		return fmt.Sprintf("the %d requests to the model that this session may send are used up", s.requests)
	}
	u.n++
	return ""
}

// counts returns the requests to the model per session, by the name of its
// file (its container), for the sessions in dir. Counts of sessions whose
// file is gone are dropped.
func (c *counter) counts(dir string) map[string]int {
	live := map[string]bool{}
	files, _ := filepath.Glob(filepath.Join(dir, "*.txt"))
	for _, f := range files {
		if s := readSession(f); s != nil {
			live[s.token] = true
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]int{}
	for token, u := range c.used {
		if !live[token] {
			delete(c.used, token)
			continue
		}
		out[u.name] += u.n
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
