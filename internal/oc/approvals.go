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
	"sync"
	"time"
)

// Host approval for research_fetch.
//
// The fetcher (fetch/server.py) asks before every fetch. The question reaches
// the host through `docker exec -i oc-fetch python -I /app/approve_bridge.py`:
// only the host can start that, the sandbox has no access to the fetcher's
// socket. One JSON object per line:
//
//	fetcher -> host: {"id": 1, "url": "https://...", "host": "docs.example.com", "client": "172.18.0.5"}
//	host -> fetcher: {"id": 1, "allow": true}
//	fetcher -> host: {"id": 1, "cancel": true}   (nobody waits any more: close the dialog)
//
// Like OpenCode's own permission prompts, a question stays open until it is
// answered; the time limit (and the NO_ANSWER result for the agent) is in the
// fetcher.

// ApprovalRequest is one question from the fetcher.
type ApprovalRequest struct {
	ID     int    `json:"id"`
	URL    string `json:"url"`
	Host   string `json:"host"`
	Client string `json:"client"` // IP of the calling sandbox
	Cancel bool   `json:"cancel"`
	// Project is filled in on the host from Client (see ProjectForIP).
	Project string `json:"-"`
}

type approvalAnswer struct {
	ID    int  `json:"id"`
	Allow bool `json:"allow"`
}

// AskFunc asks the human; anything but an explicit yes is a no. It must
// return soon after ctx is cancelled (the fetcher withdrew the question).
type AskFunc func(ctx context.Context, req ApprovalRequest) bool

// ServeApprovals answers requests read from r on w until r ends. Questions
// are asked one after another; a cancel message withdraws the open one.
func ServeApprovals(ctx context.Context, r io.Reader, w io.Writer, ask AskFunc) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	queue := make(chan ApprovalRequest, 64)
	var mu sync.Mutex
	cancels := map[int]context.CancelFunc{}
	withdrawn := map[int]bool{}
	done := make(chan error, 1)
	go func() { // asks one question at a time
		enc := json.NewEncoder(w)
		for req := range queue {
			mu.Lock()
			if withdrawn[req.ID] {
				delete(withdrawn, req.ID)
				mu.Unlock()
				continue
			}
			actx, cancel := context.WithCancel(ctx)
			cancels[req.ID] = cancel
			mu.Unlock()
			allow := ask(actx, req)
			mu.Lock()
			delete(cancels, req.ID)
			mu.Unlock()
			cancelled := actx.Err() != nil
			cancel()
			if cancelled {
				continue // withdrawn or shutting down: nobody waits for an answer
			}
			if err := enc.Encode(approvalAnswer{ID: req.ID, Allow: allow}); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 64*1024)
	for sc.Scan() {
		var req ApprovalRequest
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil || req.ID == 0 {
			continue
		}
		if req.Cancel {
			mu.Lock()
			if c, ok := cancels[req.ID]; ok {
				c()
			} else {
				withdrawn[req.ID] = true
			}
			mu.Unlock()
			continue
		}
		select {
		case queue <- req:
		default: // the fetcher sends one at a time; never block reading cancels
		}
	}
	stop() // input ended: close an open dialog
	close(queue)
	if err := <-done; err != nil {
		return err
	}
	return sc.Err()
}

// approvalBridge keeps a bridge to the fetcher open until ctx ends,
// reconnecting when the fetcher restarts. logf may be nil.
func (a *App) approvalBridge(ctx context.Context, d *Docker, ask AskFunc, logf func(string, ...any)) {
	inner := ask
	ask = func(ctx context.Context, req ApprovalRequest) bool {
		req.Project = ProjectForIP(d, req.Client)
		return inner(ctx, req)
	}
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
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			lines <- sc.Text()
		}
		stop() // no more input: stop serving instead of denying everything
	}()
	a.info("waiting for research_fetch requests – answer y/N, Ctrl-C to stop")
	a.approvalBridge(ctx, d, TerminalAsk(a.Stdout, lines), a.info)
	return nil
}

// TerminalAsk prompts on out and reads the answer from lines. Lines typed
// while no question is open are dropped, so a stray "y" never approves the
// next request.
func TerminalAsk(out io.Writer, lines <-chan string) AskFunc {
	return func(ctx context.Context, req ApprovalRequest) bool {
		for drained := false; !drained; {
			select {
			case <-lines:
			default:
				drained = true
			}
		}
		fmt.Fprintf(out, "\n%s research_fetch wants to read:\n  project: %s\n  host:    %s\n  url:     %s\nallow? [y/N] ",
			time.Now().Format("15:04:05"), req.Project, req.Host, req.URL)
		select {
		case l := <-lines:
			allow := isYes(l)
			if allow {
				fmt.Fprintln(out, "-> allowed")
			} else {
				fmt.Fprintln(out, "-> denied")
			}
			return allow
		case <-ctx.Done():
			fmt.Fprintln(out, "\n-> withdrawn (the agent stopped waiting)")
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
// No timeout: the question stays until answered or withdrawn by the fetcher.
func ZenityArgs(req ApprovalRequest) []string {
	text := fmt.Sprintf("The agent wants to read a web page (research_fetch):\n\nProject:  %s\nHost:     %s\nURL:      %s\n\n"+
		"Allow this one request?\nThe agent waits until you answer.", req.Project, req.Host, req.URL)
	return []string{"--question", "--no-markup", "--title", "oc: allow web access?",
		"--text", text, "--ok-label", "Allow", "--cancel-label", "Deny",
		"--default-cancel", "--width", "640"}
}

// ExitCode is returned by commands that want oc to exit with a specific code
// (e.g. the exit code of the sandbox session).
type ExitCode int

func (e ExitCode) Error() string { return fmt.Sprintf("exit code %d", int(e)) }

// ProjectForIP names the project of the sandbox with this IP on the internal
// network: the session container's project label, else its name.
func ProjectForIP(d *Docker, ip string) string {
	if ip == "" {
		return "unknown"
	}
	out, err := d.Output(false, "network", "inspect", NetInternal, "-f",
		`{{range .Containers}}{{.Name}} {{.IPv4Address}} {{.IPv6Address}}{{"\n"}}{{end}}`)
	if err != nil {
		return "unknown (" + ip + ")"
	}
	name := ContainerForIP(out, ip)
	if name == "" {
		return "unknown (" + ip + ")"
	}
	label, err := d.Output(false, "inspect", "-f", `{{index .Config.Labels "`+ProjectLabel+`"}}`, name)
	if label = strings.TrimSpace(label); err == nil && label != "" && label != "<no value>" {
		return label
	}
	return name
}

// ContainerForIP finds the container with this IP in lines of
// "name ipv4/prefix [ipv6/prefix]" (docker network inspect output).
func ContainerForIP(out, ip string) string {
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		for _, addr := range f[min(1, len(f)):] {
			if a, _, _ := strings.Cut(addr, "/"); a == ip {
				return f[0]
			}
		}
	}
	return ""
}
