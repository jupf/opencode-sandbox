package oc

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Host approval for research_fetch.
//
// The fetcher (fetch/server.py) asks before every fetch. The question reaches
// the host through `docker exec -i ocbox-fetch python -I /app/approve_bridge.py`:
// only the host can start that, the sandbox has no access to the fetcher's
// socket. One JSON object per line:
//
//	fetcher -> host: {"id": 1, "kind": "fetch", "url": "https://...", "host": "docs.example.com", "client": "172.18.0.5"}
//	fetcher -> host: {"id": 2, "kind": "search", "query": "...", "host": "api.tavily.com", "client": "172.18.0.5"}
//	host -> fetcher: {"id": 1, "allow": true}
//	host -> fetcher: {"id": 1, "allow": true, "allow_also": true}   (also the fetches listed under "also")
//	fetcher -> host: {"id": 1, "cancel": true}   (nobody waits any more: close the dialog)
//
// The fetcher asks one question at a time. It stays with one session for up
// to a few questions in a row before it switches to the next session with
// waiting requests (see Approvals in fetch/approval.py); "waiting_same" and
// "waiting_other" count the requests still waiting behind this one.
//
// Fewer questions (see "Fewer questions" in fetch/server.py): a fetch
// question lists other fetches of the same session that wait ("also"), and
// one answer can allow them all; "host_seen" (of the question and of each
// fetch in "also") says how often the session was allowed to read from that
// host before; a search question with
// "results_free" tells the user that the session may then read the pages the
// search returns without another question.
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
	// requests still waiting after this one: from the same session, from others
	WaitingSame  int `json:"waiting_same"`
	WaitingOther int `json:"waiting_other"`
	// Also: other fetches of the same session that wait; AllowAll allows them too.
	Also []AlsoRequest `json:"also"`
	// HostSeen: fetches from this host the session was allowed before
	// (nil: the fetcher did not say).
	HostSeen *int `json:"host_seen"`
	// ResultsFree (search): the session may read the result pages of this
	// search without another question.
	ResultsFree bool `json:"results_free"`
	// Project is filled in on the host from Client (see ProjectForIP).
	Project string `json:"-"`
}

// AlsoRequest is a waiting fetch listed in another fetch's question.
type AlsoRequest struct {
	URL      string `json:"url"`
	Host     string `json:"host"`
	HostSeen *int   `json:"host_seen"` // see ApprovalRequest
}

// Answer is what the human said to a request.
type Answer int

const (
	Deny     Answer = iota
	Allow           // this request
	AllowAll        // this request and the fetches listed in Also
)

// allowIf turns a yes/no into an Answer.
func allowIf(yes bool) Answer {
	if yes {
		return Allow
	}
	return Deny
}

// IsSearch reports whether the request is a web search (research_search).
func (r ApprovalRequest) IsSearch() bool { return r.Kind == "search" }

type approvalAnswer struct {
	ID        int  `json:"id"`
	Allow     bool `json:"allow"`
	AllowAlso bool `json:"allow_also,omitempty"`
}

// AskFunc asks the human; anything but an explicit yes is Deny. It must
// return soon after ctx is cancelled (the fetcher withdrew the question).
type AskFunc func(ctx context.Context, req ApprovalRequest) Answer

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
			answer := ask(actx, req)
			mu.Lock()
			delete(cancels, req.ID)
			mu.Unlock()
			cancelled := actx.Err() != nil
			cancel()
			if cancelled {
				continue // withdrawn or shutting down: nobody waits for an answer
			}
			if err := enc.Encode(approvalAnswer{ID: req.ID, Allow: answer != Deny,
				AllowAlso: answer == AllowAll && len(req.Also) > 0}); err != nil {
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
// bellAfter: a request that has waited this long rings the terminal bell.
const bellAfter = 30 * time.Second

// withBell rings the terminal bell once when a request has waited for
// bellAfter. The dialog takes no keyboard focus and can lie on another
// screen or workspace; in OpenCode a waiting request looks like a tool that
// is still running. The bell draws nothing, so the TUI is not disturbed, and
// most terminals mark the tab or the window.
func withBell(ask AskFunc, after time.Duration, w io.Writer) AskFunc {
	return func(ctx context.Context, req ApprovalRequest) Answer {
		t := time.AfterFunc(after, func() { fmt.Fprint(w, "\a") })
		defer t.Stop()
		return ask(ctx, req)
	}
}

func (a *App) approvalBridge(ctx context.Context, d *Docker, ask AskFunc, logf func(string, ...any)) {
	inner := ask
	ask = func(ctx context.Context, req ApprovalRequest) Answer {
		bridgeTrace("request %d from %s: looking up project", req.ID, req.Client)
		req.Project = ProjectForIP(d, req.Client)
		bridgeTrace("request %d: project %q", req.ID, req.Project)
		return inner(ctx, req)
	}
	backoff := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		bridgeTrace("approval bridge to %s: connecting", FetchName)
		err := bridgeOnce(ctx, d, ask)
		bridgeTrace("approval bridge to %s ended: %v", FetchName, err)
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
		return fmt.Errorf("bridge: %s", lastLine(msg))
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

// Approvals answers research_fetch requests in this terminal (`ocbox approvals`).
// While it runs it takes precedence over the dialog of running sessions (the
// fetcher asks the newest bridge).
func (a *App) Approvals() error {
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	if !d.Running(FetchName) {
		return note("fetcher not running").do("ocbox up")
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
	a.info("waiting for requests of the web tools (answer y/N, Ctrl-C stops)")
	a.approvalBridge(ctx, d, TerminalAsk(a.Stdout, lines), a.info)
	return nil
}

// bridgeTrace gets diagnostic lines from the approval bridge (Windows:
// dialog.log, see tdTrace).
var bridgeTrace = func(string, ...any) {}

// dialogTrace, when set, gets diagnostic lines from the dialog code
// (`ocbox approvals test`).
//
//lint:ignore U1000 only the Windows dialog reads it (taskdialog_windows.go)
var dialogTrace func(format string, args ...any)

// ApprovalsTest shows a sample approval dialog without a session, so the
// dialog can be checked on its own. Nothing is fetched.
func (a *App) ApprovalsTest() error {
	dialogTrace = a.info
	defer func() { dialogTrace = nil }()
	ask, why := DialogAsk(a.dialogState())
	if ask == nil {
		return fmt.Errorf("no approval dialog: %s", why)
	}
	cwd, _ := os.Getwd()
	req := ApprovalRequest{ID: 1, Kind: "fetch", URL: "https://example.com/test-page",
		Host: "example.com", Project: cwd, WaitingSame: 1, HostSeen: new(int),
		Also: []AlsoRequest{{URL: "https://example.com/second-page", Host: "example.com", HostSeen: new(int)}}}
	answer := ask(context.Background(), req)
	fmt.Fprintf(a.Stdout, "answer: %s\ndialog: %s\n", [...]string{"deny", "allow", "allow all"}[answer],
		DialogInfo(a.dialogState()))
	return nil
}

// TerminalAsk prompts on out and reads the answer from lines. Lines typed
// while no question is open are dropped, so a stray "y" never approves the
// next request.
func TerminalAsk(out io.Writer, lines <-chan string) AskFunc {
	return func(ctx context.Context, req ApprovalRequest) Answer {
		for drained := false; !drained; {
			select {
			case <-lines:
			default:
				drained = true
			}
		}
		prompt := "allow? [y/N] "
		if len(req.Also) > 0 {
			prompt = fmt.Sprintf("allow? [y/N/a] (a = all %d) ", len(req.Also)+1)
		}
		fmt.Fprintf(out, "\n%s %s\n%s", time.Now().Format("15:04:05"), Describe(req), prompt)
		select {
		case l := <-lines:
			switch {
			case len(req.Also) > 0 && strings.EqualFold(strings.TrimSpace(l), "a"):
				fmt.Fprintf(out, "-> all %d allowed\n", len(req.Also)+1)
				return AllowAll
			case isYes(l):
				fmt.Fprintln(out, "-> allowed")
				return Allow
			}
			fmt.Fprintln(out, "-> denied")
			return Deny
		case <-ctx.Done():
			fmt.Fprintln(out, "\n-> withdrawn (the agent stopped waiting)")
			return Deny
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

// dialogKeyboard: the approval dialog can be answered by keyboard, with
// "Deny" as the default button (OCBOX_DIALOG_KEYBOARD=1). Off by default: the
// dialog takes the focus while the user types in the TUI, and an Enter meant
// for the prompt would deny the request. Set from the settings (dialogState).
var dialogKeyboard atomic.Bool

// ZenityArgs builds the zenity command line for one request. The text uses
// Pango markup; every value from the sandbox is escaped (see dialogText). No
// timeout: the question stays until answered or withdrawn by the fetcher.
func ZenityArgs(req ApprovalRequest) []string {
	// the title names project and request type: it is what the taskbar shows
	args := []string{"--question", "--title", dialogTitle(req),
		"--text", dialogText(req), "--ok-label", "Allow", "--cancel-label", "Deny",
		"--default-cancel", "--width", "720"}
	if len(req.Also) > 0 {
		// zenity prints the label of an extra button and exits with 1
		args = append(args, "--extra-button", allowAllLabel(req))
	}
	return args
}

// allowAllLabel is the button that allows the request and those in Also.
func allowAllLabel(req ApprovalRequest) string {
	return fmt.Sprintf("Allow all %d", len(req.Also)+1)
}

// hostHistory says whether the session read from a host before (seen: see
// ApprovalRequest.HostSeen), "" if the fetcher did not say.
func hostHistory(seen *int) string {
	switch {
	case seen == nil:
		return ""
	case *seen <= 0:
		return "new in this session"
	case *seen == 1:
		return "allowed once before in this session"
	}
	return fmt.Sprintf("allowed %d times before in this session", *seen)
}

// alsoFields are the other waiting fetches of the session, as dialog fields.
// Each says whether its host is new: "Allow all" allows it like the first.
func alsoFields(req ApprovalRequest) []dialogField {
	var fs []dialogField
	for i, a := range req.Also {
		label := fmt.Sprintf("Also waiting (%d of %d)", i+1, len(req.Also))
		if h := hostHistory(a.HostSeen); h != "" {
			label += ", host " + h
		}
		fs = append(fs, dialogField{label, a.URL})
	}
	return fs
}

// ProjectName is the last element of a project path (Linux or Windows).
func ProjectName(project string) string {
	p := strings.TrimRight(project, `/\`)
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		p = p[i+1:]
	}
	if p == "" {
		return project
	}
	return p
}

// kindLabel: what the agent wants, in a few words.
func kindLabel(req ApprovalRequest) string {
	if req.IsSearch() {
		return "Search the web"
	}
	return "Read a web page"
}

// Describe is the question shown in the terminal (`ocbox approvals`).
func Describe(req ApprovalRequest) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s  ·  %s\n", strings.ToUpper(kindLabel(req)), showInvisible(ProjectName(req.Project)))
	_, fields := dialogFields(req)
	for _, f := range fields {
		fmt.Fprintf(&b, "  %-9s %s\n", f.label+":", showInvisible(f.value))
	}
	if w := waitingText(req); w != "" {
		b.WriteString("  (" + w + ")\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// dialogTitle: request type and project, e.g. "Read a web page? · my-app".
func dialogTitle(req ApprovalRequest) string {
	title := kindLabel(req) + "?"
	if name := showInvisible(ProjectName(req.Project)); name != "" {
		title += " · " + name
	}
	return title
}

type dialogField struct{ label, value string }

// dialogFields: the tool name and the labelled values of a request, the
// most important first.
func dialogFields(req ApprovalRequest) (string, []dialogField) {
	if req.IsSearch() {
		fs := []dialogField{{"Search", req.Query}, {"Sent to", req.Host}}
		if req.ResultsFree {
			fs = append(fs, dialogField{"Includes", "reading the pages this search returns, without another question"})
		}
		return "research_search", append(fs, dialogField{"Project", req.Project})
	}
	host := "Host"
	if h := hostHistory(req.HostSeen); h != "" {
		host = "Host (" + h + ")"
	}
	fs := []dialogField{{host, req.Host}, {"URL", req.URL}}
	fs = append(fs, alsoFields(req)...)
	return "research_fetch", append(fs, dialogField{"Project", req.Project})
}

// waitingText tells how many requests wait behind this one.
func waitingText(req ApprovalRequest) string {
	var parts []string
	if req.WaitingSame > 0 {
		parts = append(parts, fmt.Sprintf("%d more from this project", req.WaitingSame))
	}
	if req.WaitingOther > 0 {
		parts = append(parts, fmt.Sprintf("%d from other projects", req.WaitingOther))
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, ", ") + " waiting"
}

// Colours of the headline: fetch and search look different at a glance.
const (
	colorFetch  = "#1c71d8"
	colorSearch = "#9141ac"
	colorMuted  = "#77767b"
)

// dialogText lays the question out for a GUI dialog like the Windows task
// dialog (TaskDialogText): one large headline with request type and project
// (blue for a web page, purple for a search), the values below their labels,
// indented, and a small grey footer with the waiting requests. Long unbroken
// values (URLs, paths) are hard-wrapped – GTK only wraps at spaces and would
// otherwise widen the window to the length of the URL.
// Values come from the sandbox and are always escaped (pangoEscape): they
// can never add markup of their own.
func dialogText(req ApprovalRequest) string {
	tool, fields := dialogFields(req)
	color := colorFetch
	if req.IsSearch() {
		color = colorSearch
	}
	var b strings.Builder
	b.WriteString(`<span size="x-large" foreground="` + color + `">` + pangoEscape(kindLabel(req)) +
		"?  –  " + pangoEscape(showInvisible(ProjectName(req.Project))) + "</span>\n")
	for _, f := range fields {
		b.WriteString("\n<b>" + f.label + ":</b>\n")
		for _, l := range hardWrap(showInvisible(f.value), dialogWrap) {
			b.WriteString("      " + pangoEscape(l) + "\n")
		}
	}
	footer := "Requested by the agent via " + tool + " (ocbox sandbox). It waits until you answer."
	if w := waitingText(req); w != "" {
		footer = w + ".  " + footer
	}
	b.WriteString("\n<span size=\"small\" foreground=\"" + colorMuted + `">` + pangoEscape(footer) + "</span>")
	return b.String()
}

// PlainDialogText is dialogText without markup, for dialogs that show plain
// text (the Windows message box with its Yes/No buttons).
func PlainDialogText(req ApprovalRequest) string {
	tool, fields := dialogFields(req)
	var b strings.Builder
	b.WriteString(strings.ToUpper(kindLabel(req)) + "?\n")
	b.WriteString("from " + showInvisible(ProjectName(req.Project)) + "\n")
	for _, f := range fields {
		b.WriteString("\n" + f.label + ":\n")
		for _, l := range hardWrap(showInvisible(f.value), dialogWrap) {
			b.WriteString("    " + l + "\n")
		}
	}
	if w := waitingText(req); w != "" {
		b.WriteString("\n(" + w + ")\n")
	}
	b.WriteString("\nRequested by the agent via " + tool + " (ocbox sandbox). It waits until you answer.\n\nAllow = Yes / Ja,  Deny = No / Nein")
	return b.String()
}

// TaskDialogText lays the question out for the Windows TaskDialog: the main
// instruction (large, blue) names request type and project, the content the
// values, the footer the waiting requests and where the request comes from.
// Plain text: the TaskDialog shows no markup (hyperlinks are off).
func TaskDialogText(req ApprovalRequest) (instruction, content, footer string) {
	tool, fields := dialogFields(req)
	instruction = kindLabel(req) + "?  –  " + showInvisible(ProjectName(req.Project))
	var b strings.Builder
	for i, f := range fields {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(f.label + ":\n")
		for _, l := range hardWrap(showInvisible(f.value), dialogWrap) {
			b.WriteString("      " + l + "\n")
		}
	}
	content = strings.TrimRight(b.String(), "\n")
	footer = "Requested by the agent via " + tool + " (ocbox sandbox). It waits until you answer."
	if w := waitingText(req); w != "" {
		footer = w + ".  " + footer
	}
	return instruction, content, footer
}

// showInvisible prepares a value from the sandbox for a dialog. Nothing is
// removed: what the user would not see (control characters, direction
// overrides such as U+202E, zero-width and tag characters, see invisibleRune)
// is shown as an escape. A URL must not be able to hide or reorder parts of
// itself, and the dialog must not show less than is sent.
func showInvisible(s string) string {
	return visible(strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' {
			return ' '
		}
		return r
	}, s))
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

// ExitCode is returned by commands that want ocbox to exit with a specific code
// (e.g. the exit code of the sandbox session).
type ExitCode int

func (e ExitCode) Error() string { return fmt.Sprintf("exit code %d", int(e)) }

// ProjectForIP names the project of the sandbox with this IP on its session
// network: the session container's project label, else its name.
func ProjectForIP(d *Docker, ip string) string {
	if ip == "" {
		return "unknown"
	}
	var out strings.Builder
	for net := range sessionNets(d) {
		o, err := d.Output(false, "network", "inspect", net, "-f",
			`{{range .Containers}}{{.Name}} {{.IPv4Address}} {{.IPv6Address}}{{"\n"}}{{end}}`)
		if err == nil {
			out.WriteString(o)
		}
	}
	name := ContainerForIP(out.String(), ip)
	if name == "" || slices.Contains(infraNames, name) {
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
