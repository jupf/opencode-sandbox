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
