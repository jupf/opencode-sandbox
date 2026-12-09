package oc

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Host approval for research_fetch.
//
// The fetcher (fetch/server.py) asks before every fetch. The question reaches
// the host through `docker exec -i oc-fetch python -I /app/approve_bridge.py`:
// only the host can start that, the sandbox has no access to the fetcher's
// socket. One JSON object per line:
//
//	fetcher -> host: {"id": 1, "url": "https://...", "host": "docs.example.com"}
//	host -> fetcher: {"id": 1, "allow": true}

// ApproveTimeout is how long the host waits for the human (the fetcher waits a
// little longer and then denies on its own).
const ApproveTimeout = 60 * time.Second

// ApprovalRequest is one question from the fetcher.
type ApprovalRequest struct {
	ID   int    `json:"id"`
	URL  string `json:"url"`
	Host string `json:"host"`
}

type approvalAnswer struct {
	ID    int  `json:"id"`
	Allow bool `json:"allow"`
}

// AskFunc asks the human; anything but an explicit yes is a no.
type AskFunc func(ctx context.Context, req ApprovalRequest) bool

// ServeApprovals answers requests read from r on w until r ends.
func ServeApprovals(ctx context.Context, r io.Reader, w io.Writer, ask AskFunc) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 64*1024)
	enc := json.NewEncoder(w)
	for sc.Scan() {
		var req ApprovalRequest
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil || req.ID == 0 {
			continue
		}
		actx, cancel := context.WithTimeout(ctx, ApproveTimeout)
		allow := ask(actx, req)
		cancel()
		if err := enc.Encode(approvalAnswer{ID: req.ID, Allow: allow}); err != nil {
			return err
		}
	}
	return sc.Err()
}

// approvalBridge keeps a bridge to the fetcher open until ctx ends,
// reconnecting when the fetcher restarts. logf may be nil.
func (a *App) approvalBridge(ctx context.Context, d *Docker, ask AskFunc, logf func(string, ...any)) {
	backoff := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := bridgeOnce(ctx, d, ask)
		if ctx.Err() != nil {
			return
		}
		if logf != nil {
			logf("approval bridge to %s ended (%v), reconnecting", FetchName, err)
		}
		if time.Since(start) > time.Minute {
			backoff = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func bridgeOnce(ctx context.Context, d *Docker, ask AskFunc) error {
	cmd := exec.CommandContext(ctx, d.Path, "exec", "-i", FetchName, "python", "-I", "/app/approve_bridge.py")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	serr := ServeApprovals(ctx, stdout, stdin, ask)
	_ = stdin.Close()
	werr := cmd.Wait()
	if msg := strings.TrimSpace(stderr.String()); msg != "" {
		return fmt.Errorf("%s", lastLine(msg))
	}
	if serr != nil {
		return serr
	}
	return werr
}

func lastLine(s string) string {
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}

// Approvals answers research_fetch requests in this terminal (`oc approvals`).
// While it runs it takes precedence over the dialog of running sessions (the
// fetcher asks the newest bridge).
func (a *App) Approvals() error {
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	if !d.Running(FetchName) {
		return fmt.Errorf("%s not running (oc up)", FetchName)
	}
	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	a.info("waiting for research_fetch requests – answer y/N, Ctrl-C to stop")
	a.approvalBridge(context.Background(), d, TerminalAsk(a.Stdout, lines), a.info)
	return nil
}

// TerminalAsk prompts on out and reads the answer from lines. Lines typed
// while no question is open are dropped, so a stray "y" never approves the
// next request.
func TerminalAsk(out io.Writer, lines <-chan string) AskFunc {
	return func(ctx context.Context, req ApprovalRequest) bool {
		for drained := false; !drained; {
			select {
			case _, ok := <-lines:
				if !ok {
					return false
				}
			default:
				drained = true
			}
		}
		fmt.Fprintf(out, "\n%s research_fetch wants to read:\n  host: %s\n  url:  %s\nallow? [y/N] (%s) ",
			time.Now().Format("15:04:05"), req.Host, req.URL, ApproveTimeout)
		select {
		case l, ok := <-lines:
			allow := ok && isYes(l)
			if allow {
				fmt.Fprintln(out, "-> allowed")
			} else {
				fmt.Fprintln(out, "-> denied")
			}
			return allow
		case <-ctx.Done():
			fmt.Fprintln(out, "\n-> no answer, denied")
			return false
		}
	}
}

func isYes(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "y", "yes", "j", "ja":
		return true
	}
	return false
}

// ZenityArgs builds the zenity command line for one request. --no-markup:
// the URL comes from the sandbox and must not be interpreted as Pango markup.
func ZenityArgs(req ApprovalRequest, timeout time.Duration) []string {
	text := fmt.Sprintf("The agent wants to read a web page (research_fetch):\n\nHost:  %s\nURL:   %s\n\n"+
		"Allow this one request?\nWithout an answer it is denied after %d seconds.",
		req.Host, req.URL, int(timeout.Seconds()))
	return []string{"--question", "--no-markup", "--title", "oc: allow web access?",
		"--text", text, "--ok-label", "Allow", "--cancel-label", "Deny",
		"--default-cancel", "--width", "640", "--timeout", fmt.Sprint(int(timeout.Seconds()))}
}

// ExitCode is returned by commands that want oc to exit with a specific code
// (e.g. the exit code of the sandbox session).
type ExitCode int

func (e ExitCode) Error() string { return fmt.Sprintf("exit code %d", int(e)) }
