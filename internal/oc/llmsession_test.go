package oc

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestWritePrivateReplacesInOneStep(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "run", "x.env")
	for _, content := range []string{"A=1\n", "A=2\n"} {
		if err := writePrivate(path, content); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(path); string(got) != content {
			t.Errorf("content %q", got)
		}
	}
	if left, _ := os.ReadDir(filepath.Dir(path)); len(left) != 1 {
		t.Errorf("files left beside it: %v", left)
	}
	if info, _ := os.Stat(path); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode())
	}
}

// The limits of a session go into the file the gateway reads, in the form
// of llm/sessions.go, and come back out for `ocbox status`.
func TestLLMLimitsInSessionFile(t *testing.T) {
	a, _ := newFakeDocker(t).app()
	until := time.Date(2026, 12, 20, 21, 30, 0, 0, time.UTC)
	limits := LLMLimits{Requests: 500, Until: until, NoServerTools: true}
	_, done, err := a.llmSession("ocbox-job-1", "172.31.0.0/16", limits)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	data, _ := os.ReadFile(filepath.Join(llmSessionDir(a.S.DataDir), "ocbox-job-1.txt"))
	fields := strings.Fields(string(data))
	if len(fields) != 5 || fields[1] != "172.31.0.0/16" ||
		strings.Join(fields[2:], " ") != "requests=500 until=2026-12-20T21:30:00Z server-tools=0" ||
		!strings.HasSuffix(string(data), "server-tools=0\n") {
		t.Errorf("session file = %q", data)
	}
	if got := readLLMLimits(a.S.DataDir, "ocbox-job-1"); got.Requests != 500 || !got.Until.Equal(until) || !got.NoServerTools {
		t.Errorf("read back %+v", got)
	}
	if got := readLLMLimits(a.S.DataDir, "ocbox-gone"); got != (LLMLimits{}) {
		t.Errorf("limits of a session without file: %+v", got)
	}
	if (LLMLimits{}).fields() != "" {
		t.Error("an interactive session got limits")
	}
}

func TestUsageText(t *testing.T) {
	now := time.Date(2026, 12, 20, 18, 0, 0, 0, time.Local)
	for _, c := range []struct {
		l    LLMLimits
		want string
	}{
		{LLMLimits{}, "12 requests to the model"},
		{LLMLimits{Requests: 500}, "12 of 500 requests to the model"},
		{LLMLimits{Requests: 500, Until: now.Add(3 * time.Hour)}, "12 of 500 requests to the model, until 21:00"},
		{LLMLimits{Until: now.Add(30 * time.Hour)}, "12 requests to the model, until 2026-12-22 00:00"},
		{LLMLimits{Requests: 500, Until: now.Add(-time.Hour)}, "12 of 500 requests to the model, time limit ended 17:00"},
	} {
		if got := usageText(12, c.l, now); got != c.want {
			t.Errorf("usageText(%+v) = %q, want %q", c.l, got, c.want)
		}
	}
}

// Every session gets a token of its own for the LLM gateway, bound to its
// network, and it is gone when the session ends.
func TestLLMSession(t *testing.T) {
	f := newFakeDocker(t)
	a, _ := f.app()
	tokenFile, done, err := a.llmSession("ocbox-app-1", "172.31.0.0/16", LLMLimits{})
	if err != nil {
		t.Fatal(err)
	}
	env, _ := os.ReadFile(tokenFile)
	token, ok := strings.CutPrefix(strings.TrimSpace(string(env)), "OCBOX_LLM_API_KEY=")
	if !ok || !strings.HasPrefix(token, "ocbox-") || len(token) != 70 {
		t.Fatalf("token file %q", env)
	}
	session := filepath.Join(llmSessionDir(a.S.DataDir), "ocbox-app-1.txt")
	if data, _ := os.ReadFile(session); string(data) != token+" 172.31.0.0/16\n" {
		t.Errorf("session file of the gateway = %q", data)
	}
	for _, p := range []string{tokenFile, session} {
		if fi, err := os.Stat(p); err != nil || (fi.Mode().Perm()&0o077 != 0 && !pathsFoldCase) {
			t.Errorf("%s: %v, %v", p, fi, err)
		}
	}
	_, done2, err := a.llmSession("ocbox-app-2", "172.32.0.0/16", LLMLimits{})
	if err != nil {
		t.Fatal(err)
	}
	other, _ := os.ReadFile(filepath.Join(llmSessionDir(a.S.DataDir), "ocbox-app-2.txt"))
	if strings.HasPrefix(string(other), token) {
		t.Error("two sessions share a token")
	}
	count := filepath.Join(llmCountDir(a.S.DataDir), "ocbox-app-1.txt") // written by the gateway
	writeFile(t, count, "0123456789abcdef 7\n")
	done()
	done2()
	if fileExists(tokenFile) || fileExists(session) || fileExists(count) {
		t.Error("the token outlived the session")
	}
	// no network to bind it to: no token
	if _, _, err := a.llmSession("ocbox-app-3", "", LLMLimits{}); err == nil {
		t.Error("a token without a network")
	}

	// tokens of sessions that are gone are removed, young ones stay
	f.on("container inspect ocbox-gone-1", 1, "").on("container inspect ocbox-new-2", 1, "")
	for _, n := range []string{"ocbox-gone-1", "ocbox-new-2", "ocbox-live-3"} {
		if _, _, err := a.llmSession(n, "172.33.0.0/16", LLMLimits{}); err != nil {
			t.Fatal(err)
		}
	}
	hourAgo := time.Now().Add(-time.Hour)
	for _, n := range []string{"ocbox-gone-1", "ocbox-live-3"} {
		os.Chtimes(filepath.Join(llmSessionDir(a.S.DataDir), n+".txt"), hourAgo, hourAgo)
		os.Chtimes(filepath.Join(llmTokenDir(a.S.DataDir), n+".env"), hourAgo, hourAgo)
		writeFile(t, filepath.Join(llmCountDir(a.S.DataDir), n+".txt"), "0123456789abcdef 7\n")
		os.Chtimes(filepath.Join(llmCountDir(a.S.DataDir), n+".txt"), hourAgo, hourAgo)
	}
	pruneLLMSessions(f.d, a.S.DataDir)
	for n, want := range map[string]bool{"ocbox-gone-1": false, "ocbox-new-2": true, "ocbox-live-3": true} {
		if got := fileExists(filepath.Join(llmSessionDir(a.S.DataDir), n+".txt")); got != want {
			t.Errorf("%s kept = %v, want %v", n, got, want)
		}
		if got := fileExists(filepath.Join(llmTokenDir(a.S.DataDir), n+".env")); got != want {
			t.Errorf("token of %s kept = %v, want %v", n, got, want)
		}
		if got := fileExists(filepath.Join(llmCountDir(a.S.DataDir), n+".txt")); n != "ocbox-new-2" && got != want {
			t.Errorf("count of %s kept = %v, want %v", n, got, want)
		}
	}
}
