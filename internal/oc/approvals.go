package oc

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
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
//	fetcher -> host: {"id": 1, "kind": "fetch", "url": "https://...", "host": "docs.example.com", "client": "172.18.0.5"}
//	fetcher -> host: {"id": 2, "kind": "search", "query": "...", "host": "api.tavily.com", "client": "172.18.0.5"}
//	host -> fetcher: {"id": 1, "allow": true}            ("auto": true = allowed without asking)
//	fetcher -> host: {"id": 1, "cancel": true}   (nobody waits any more: close the dialog)
//
// Like OpenCode's own permission prompts, a question stays open until it is
// answered; the time limit (and the NO_ANSWER result for the agent) is in the
// fetcher.

// ApprovalRequest is one question from the fetcher.
type ApprovalRequest struct {
	ID     int    `json:"id"`
	Kind   string `json:"kind"` // "fetch" or "search"
	URL    string `json:"url"`
	Query  string `json:"query"`
	Host   string `json:"host"`
	Client string `json:"client"` // IP of the calling sandbox
	Cancel bool   `json:"cancel"`
	// Project is filled in on the host from Client (see ProjectForIP).
	Project string `json:"-"`
}

// IsSearch reports whether the request is a web search (research_search).
func (r ApprovalRequest) IsSearch() bool { return r.Kind == "search" }

type approvalAnswer struct {
	ID    int  `json:"id"`
	Allow bool `json:"allow"`
	Auto  bool `json:"auto,omitempty"`
}

// AskFunc asks the human; anything but an explicit yes is a no. It must
// return soon after ctx is cancelled (the fetcher withdrew the question).
type AskFunc func(ctx context.Context, req ApprovalRequest) bool

// ServeApprovals answers requests read from r on w until r ends. Questions
// are asked one after another; a cancel message withdraws the open one.
// auto (may be nil) allows a request without asking.
func ServeApprovals(ctx context.Context, r io.Reader, w io.Writer, ask AskFunc, auto func(ApprovalRequest) bool) error {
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
			if auto != nil && auto(req) {
				mu.Unlock()
				if err := enc.Encode(approvalAnswer{ID: req.ID, Allow: true, Auto: true}); err != nil {
					done <- err
					return
				}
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
	var auto func(ApprovalRequest) bool
	if a.S != nil && a.S.FetchTrustAllowlist {
		auto = func(req ApprovalRequest) bool { return !req.IsSearch() && a.proxyAllows(d, req.Host) }
	}
	backoff := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := bridgeOnce(ctx, d, ask, auto)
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

func bridgeOnce(ctx context.Context, d *Docker, ask AskFunc, auto func(ApprovalRequest) bool) error {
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
	serr := ServeApprovals(ctx, stdout, stdin, ask, auto)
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
	a.info("waiting for research_fetch / research_search requests – answer y/N, Ctrl-C to stop")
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
		fmt.Fprintf(out, "\n%s %s\nallow? [y/N] ", time.Now().Format("15:04:05"), Describe(req))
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

// ZenityArgs builds the zenity command line for one request. The text uses
// Pango markup for the headline; every value from the sandbox is escaped
// (see dialogText). No timeout: the question stays until answered or
// withdrawn by the fetcher.
func ZenityArgs(req ApprovalRequest) []string {
	// the title is the request type: GTK shows it large and bold in the
	// header bar, and it names the window in the taskbar
	return []string{"--question", "--title", dialogTitle(req),
		"--text", dialogText(req), "--ok-label", "Allow", "--cancel-label", "Deny",
		"--default-cancel", "--width", "720"}
}

// Describe is the question shown in the terminal (`oc approvals`).
func Describe(req ApprovalRequest) string {
	if req.IsSearch() {
		return fmt.Sprintf("SEARCH THE WEB (research_search)\n"+
			"  Project:  %s\n  Search:   %s\n  Sent to:  %s", req.Project, req.Query, req.Host)
	}
	return fmt.Sprintf("READ A WEB PAGE (research_fetch)\n"+
		"  Project:  %s\n  Host:     %s\n  URL:      %s", req.Project, req.Host, req.URL)
}

// dialogTitle is the request type, used as the window title.
func dialogTitle(req ApprovalRequest) string {
	if req.IsSearch() {
		return "Search the web?"
	}
	return "Read a web page?"
}

type dialogField struct{ label, value string }

// dialogFields: the tool name and the labelled values of a request.
func dialogFields(req ApprovalRequest) (string, []dialogField) {
	if req.IsSearch() {
		return "research_search", []dialogField{{"Project", req.Project}, {"Search", req.Query}, {"Sent to", req.Host}}
	}
	return "research_fetch", []dialogField{{"Project", req.Project}, {"Host", req.Host}, {"URL", req.URL}}
}

// dialogText lays the question out for a GUI dialog: every value on its own
// lines below its label, long unbroken values (URLs, paths) hard-wrapped –
// GTK only wraps at spaces and would otherwise widen the window to the
// length of the URL.
// The request type is the window title (see ZenityArgs). Values come from the
// sandbox and are always escaped (pangoEscape): they can never add markup of
// their own.
func dialogText(req ApprovalRequest) string {
	tool, fields := dialogFields(req)
	var b strings.Builder
	b.WriteString(`<span size="small">Requested by the agent via ` + tool + " (oc sandbox).</span>\n")
	for _, f := range fields {
		b.WriteString("\n<b>" + f.label + ":</b>\n")
		for _, l := range hardWrap(stripInvisible(f.value), dialogWrap) {
			b.WriteString("    " + pangoEscape(l) + "\n")
		}
	}
	b.WriteString("\nAllow this one request? The agent waits until you answer.")
	return b.String()
}

// PlainDialogText is dialogText without markup, for dialogs that show plain
// text (the Windows message box with its Yes/No buttons).
func PlainDialogText(req ApprovalRequest) string {
	tool, fields := dialogFields(req)
	var b strings.Builder
	b.WriteString(strings.ToUpper(dialogTitle(req)) + "\n")
	b.WriteString("Requested by the agent via " + tool + " (oc sandbox).\n")
	for _, f := range fields {
		b.WriteString("\n" + f.label + ":\n")
		for _, l := range hardWrap(stripInvisible(f.value), dialogWrap) {
			b.WriteString("    " + l + "\n")
		}
	}
	b.WriteString("\nAllow this one request? The agent waits until you answer.\n\nYes = allow, No = deny")
	return b.String()
}

// stripInvisible removes control characters and Unicode direction overrides
// from sandbox values: a URL must not be able to hide or reorder parts of
// itself in the dialog (e.g. U+202E RIGHT-TO-LEFT OVERRIDE).
func stripInvisible(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n':
			return ' '
		case r < 0x20 || (r >= 0x7f && r < 0xa0):
			return -1
		case r == 0x061c || r == 0x200b || r == 0x200e || r == 0x200f || r == 0xfeff,
			r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
			return -1
		}
		return r
	}, s)
}

// pangoEscape makes text safe inside Pango markup.
func pangoEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;").Replace(s)
}

const dialogWrap = 72

// hardWrap breaks s into lines of at most n runes, at spaces where possible
// and inside overlong words (URLs, paths) where not – there preferably after
// a separator such as "/".
func hardWrap(s string, n int) []string {
	var lines []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			lines = append(lines, string(cur))
			cur = cur[:0]
		}
	}
	for _, w := range strings.Fields(s) {
		r := []rune(w)
		if len(cur) > 0 && len(cur)+1+len(r) > n {
			flush()
		}
		if len(cur) > 0 {
			cur = append(cur, ' ')
		}
		for len(cur)+len(r) > n {
			k := n - len(cur)
			// prefer breaking after a separator (paths, query strings)
			for j := k; j > k/2; j-- {
				if strings.ContainsRune("/-?&=._", r[j-1]) {
					k = j
					break
				}
			}
			cur = append(cur, r[:k]...)
			r = r[k:]
			flush()
		}
		cur = append(cur, r...)
	}
	flush()
	if len(lines) == 0 {
		lines = []string{"-"}
	}
	return lines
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

// proxyAllows reports whether host is on the proxy's effective allowlist
// (cached for 30 s). The sandbox reaches those hosts with curl anyway, so a
// dialog for them adds clicks, not safety (OC_FETCH_TRUST_ALLOWLIST=0 turns
// this off).
func (a *App) proxyAllows(d *Docker, host string) bool {
	a.allowMu.Lock()
	defer a.allowMu.Unlock()
	if time.Since(a.allowAt) > 30*time.Second {
		a.allowDomains, a.allowIPs = nil, nil
		out, err := d.Output(false, "exec", ProxyName, "sh", "-c",
			"cat /run/squid/allow-domains.txt; echo --; cat /run/squid/allow-ips.txt")
		if err != nil {
			return false // proxy not reachable: ask the human
		}
		domains, ips, _ := strings.Cut(out, "--")
		a.allowDomains, a.allowIPs = strings.Fields(domains), strings.Fields(ips)
		a.allowAt = time.Now()
	}
	return AllowlistMatch(host, a.allowDomains, a.allowIPs)
}

// AllowlistMatch applies Squid's rules: "example.com" matches only that
// host, ".example.com" the domain and all subdomains; IP literals match IP
// and CIDR entries.
func AllowlistMatch(host string, domains, ips []string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	if host == "" {
		return false
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		for _, e := range ips {
			if p, err := netip.ParsePrefix(e); err == nil && p.Contains(ip) {
				return true
			}
			if a, err := netip.ParseAddr(e); err == nil && a == ip {
				return true
			}
		}
		return false
	}
	for _, d := range domains {
		d = strings.ToLower(d)
		if strings.HasPrefix(d, ".") {
			if host == d[1:] || strings.HasSuffix(host, d) {
				return true
			}
		} else if host == d {
			return true
		}
	}
	return false
}

// ParseGeometry reads X and Y from `xdotool getwindowgeometry --shell`.
func ParseGeometry(out string) (x, y int, ok bool) {
	var hx, hy bool
	for _, line := range strings.Split(out, "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
		n, err := strconv.Atoi(v)
		if err != nil {
			continue
		}
		switch k {
		case "X":
			x, hx = n, true
		case "Y":
			y, hy = n, true
		}
	}
	return x, y, hx && hy
}
