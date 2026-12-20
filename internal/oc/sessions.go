package oc

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Which session did what.
//
// The proxy and the fetcher log the address a request came from, and every
// session has a subnet of its own. ocbox notes which project a subnet
// belonged to and when (docker hands the subnets out again), so that
// `ocbox blocked` can show what the proxy denied for the current project, a
// session can sum up at its end what was blocked or denied in it, and
// `ocbox status` can name the project of every session.

// sessionRecord is one session: its network and its project.
type sessionRecord struct {
	Container string    `json:"container"`
	Subnet    string    `json:"subnet"`
	Key       string    `json:"key"`  // HomeKey of the project
	Root      string    `json:"root"` // the project directory
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"` // zero: still running, or it ended without cleanup
	// What the checks after the session need, for a start that has to
	// catch up on them (catchUp): the mounted directory, the folders ocbox
	// made case-sensitive, the editor folders that were not there.
	Dir           string   `json:"dir,omitempty"`
	CaseDirs      []string `json:"case_dirs,omitempty"`
	EditorMissing []string `json:"editor_missing,omitempty"`
	Checked       bool     `json:"checked,omitempty"` // the checks after the session ran
}

// sessionHistoryKeep: older records are dropped; the logs of proxy and
// fetcher do not reach back that far anyway.
const sessionHistoryKeep = 7 * 24 * time.Hour

func sessionHistoryDir(dataDir string) string { return filepath.Join(dataDir, "session-history") }

// recordSession notes the session (Start is set here). ended notes its end,
// checked that the checks after it ran.
func (a *App) recordSession(rec sessionRecord) (ended, checked func()) {
	rec.Start = time.Now()
	write := func() { writeSessionRecord(a.S.DataDir, rec) }
	write()
	return func() {
			if rec.End.IsZero() {
				rec.End = time.Now()
				write()
			}
		}, func() {
			rec.Checked = true
			write()
		}
}

func writeSessionRecord(dataDir string, rec sessionRecord) {
	dir := sessionHistoryDir(dataDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	if data, err := json.Marshal(rec); err == nil {
		_ = os.WriteFile(filepath.Join(dir, rec.Container+".json"), append(data, '\n'), 0o600)
	}
}

// catchUpGrace: a record this young may be a session that is just starting
// in another terminal, whose container is not there yet.
const catchUpGrace = 30 * time.Second

// catchUp runs the checks of a session end for earlier sessions in this
// directory that never got to them: ocbox was killed, the terminal was
// closed, the computer went down. The container of such a session ran on
// without ocbox, and what the checks would have said (a rebase left open
// with commands of the sandbox in its todo list, folders that lost their
// case-sensitivity, new editor settings) was never said. New git
// repositories are found by the scan of every start anyway. Reports whether
// it warned.
func (a *App) catchUp(d *Docker, dir string) bool {
	warned := false
	for _, rec := range loadSessionRecords(a.S.DataDir) {
		if rec.Dir == "" || rec.Checked || !samePath(rec.Dir, dir) {
			continue
		}
		if rec.End.IsZero() && (time.Since(rec.Start) < catchUpGrace || d.Running(rec.Container)) {
			continue // running, here or in another terminal
		}
		a.tell(note("session ended without its end checks: checking now what it left").
			at("started " + rec.Start.Format("2006-01-02 15:04")).do("what the proxy blocked: ocbox blocked"))
		git := a.warnUnfinishedGit(dir, sessionGitDirs(dir, a.S.GitScan, FindGitDirs))
		lost := a.warnCaseLost(dir, rec.CaseDirs)
		editor := a.warnEditorDirs(dir, rec.EditorMissing)
		warned = warned || git || lost || editor
		rec.Checked = true
		writeSessionRecord(a.S.DataDir, rec)
	}
	return warned
}

// loadSessionRecords reads the records and removes those that are too old.
func loadSessionRecords(dataDir string) []sessionRecord {
	files, _ := filepath.Glob(filepath.Join(sessionHistoryDir(dataDir), "*.json"))
	var recs []sessionRecord
	for _, f := range files {
		if fi, err := os.Stat(f); err == nil && time.Since(fi.ModTime()) > sessionHistoryKeep {
			_ = os.Remove(f)
			continue
		}
		var r sessionRecord
		if data, err := os.ReadFile(f); err == nil && json.Unmarshal(data, &r) == nil && r.Subnet != "" {
			recs = append(recs, r)
		}
	}
	sort.Slice(recs, func(i, j int) bool { return recs[i].Start.Before(recs[j].Start) })
	return recs
}

// inSubnet reports whether ip lies in subnet (CIDR).
func inSubnet(ip, subnet string) bool {
	_, n, err := net.ParseCIDR(subnet)
	addr := net.ParseIP(ip)
	return err == nil && addr != nil && n.Contains(addr)
}

// recordFor finds the session a log line belongs to: the one whose subnet
// holds ip and that ran at t. A zero t (a log line without a time) takes the
// newest session with that subnet.
func recordFor(recs []sessionRecord, ip string, t time.Time) *sessionRecord {
	const slack = 5 * time.Second // clocks of host and container, a request cut off at the end
	for i := len(recs) - 1; i >= 0; i-- {
		r := &recs[i]
		if !inSubnet(ip, r.Subnet) {
			continue
		}
		if t.IsZero() {
			return r
		}
		if t.Before(r.Start.Add(-slack)) {
			continue
		}
		if !r.End.IsZero() && t.After(r.End.Add(slack)) {
			// a later session had this subnet, or nobody: not this one
			return nil
		}
		return r
	}
	return nil
}

// blockedHit is one request the proxy denied, or one TLS name it refused
// inside an allowed CONNECT.
type blockedHit struct {
	Time time.Time // zero: the log line had no docker timestamp
	When string    // for display, local time
	IP   string
	Host string // host:port
}

// parseBlockedHits reads the proxy log (`docker logs`, with or without
// --timestamps) and returns the denied requests in their order.
func parseBlockedHits(logs string) []blockedHit {
	var hits []blockedHit
	sc := bufio.NewScanner(strings.NewReader(logs))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		var hit blockedHit
		if len(f) > 0 {
			// docker logs --timestamps puts its own time (UTC) in front; the
			// time squid writes is the container's local time without a zone
			if t, err := time.Parse(time.RFC3339Nano, f[0]); err == nil {
				hit.Time, hit.When = t, t.Local().Format("2006-01-02T15:04:05")
				f = f[1:]
			}
		}
		if len(f) < 5 {
			continue
		}
		// TCP_DENIED/403: a refused request. TCP_TUNNEL/403: a refused
		// CONNECT (miss_access in squid.conf).
		target := f[4]
		if !strings.Contains(f[2], "DENIED") && f[2] != "TCP_TUNNEL/403" {
			// "... CONNECT host:443 - terminate <name>": the CONNECT was
			// allowed, the name in its TLS handshake was not. That name is
			// what is missing on the list, on the port of the CONNECT.
			_, port, ok := strings.Cut(f[4], ":")
			if len(f) < 8 || f[3] != "CONNECT" || f[6] != "terminate" || !ok || !isHostName(f[7]) {
				continue
			}
			target = strings.ToLower(f[7]) + ":" + port
		}
		if hit.When == "" {
			hit.When = f[0]
		}
		hit.IP = f[1]
		h, port := target, ""
		if i := strings.Index(h, "://"); i >= 0 {
			port = map[string]string{"http": "80", "https": "443"}[h[:i]]
			h = h[i+3:]
		}
		if i := strings.IndexByte(h, '/'); i >= 0 {
			h = h[:i]
		}
		if i := strings.LastIndexByte(h, ':'); i >= 0 {
			h, port = h[:i], h[i+1:]
		}
		if h == "" {
			continue
		}
		if port != "" {
			h += ":" + port
		}
		hit.Host = h
		hits = append(hits, hit)
	}
	return hits
}

// isHostName reports whether s looks like a DNS name. The name of a TLS
// handshake in the proxy log is whatever a program in the sandbox sent.
func isHostName(s string) bool {
	if s == "" || len(s) > 253 || s[0] == '.' || s[0] == '-' {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-') {
			return false
		}
	}
	return true
}

// countHits sums the hits per host, most frequent first.
func countHits(hits []blockedHit) []HostCount {
	byHost := map[string]*HostCount{}
	for _, hit := range hits {
		hc := byHost[hit.Host]
		if hc == nil {
			hc = &HostCount{Host: hit.Host}
			byHost[hit.Host] = hc
		}
		hc.Count++
		hc.Last = hit.When
	}
	res := make([]HostCount, 0, len(byHost))
	for _, hc := range byHost {
		res = append(res, *hc)
	}
	sort.Slice(res, func(i, j int) bool {
		if res[i].Count != res[j].Count {
			return res[i].Count > res[j].Count
		}
		return res[i].Host < res[j].Host
	})
	return res
}

// blockedHits are the requests the proxy denied since `since` (a duration
// like 2h or a time, as docker logs takes it).
func blockedHits(d *Docker, since string) []blockedHit {
	logs, _ := d.Output(true, "logs", "--timestamps", "--since", since, ProxyName)
	return parseBlockedHits(logs)
}

// printBlocked lists hosts the proxy denied.
func (a *App) printBlocked(w io.Writer, hosts []HostCount) {
	for _, hc := range hosts {
		fmt.Fprintf(w, "%7d  %s  (last %s)\n", hc.Count, visible(hc.Host), strings.Replace(hc.Last, "T", " ", 1))
	}
}

// printAllowHints prints the commands that would allow the hosts. The names
// come from the sandbox: allow only what the project needs.
func (a *App) printAllowHints(w io.Writer, hosts []HostCount) {
	fmt.Fprintln(w, "\nTo allow one for this project (-g: for all projects), if you know the host and the project needs it:")
	for i, hc := range hosts {
		if i == 10 {
			break
		}
		n, err := NormalizeHost(allowArg(hc.Host))
		if err != nil {
			continue
		}
		// no line for what `ocbox allow` refuses (loopback, ocbox's own containers)
		if never, _ := EntryRisk(n); never == "" {
			fmt.Fprintf(w, "  ocbox allow %s\n", n)
		}
	}
	fmt.Fprintln(w, "It works at once: repeat the command in the sandbox, no restart needed.")
}

// webOutcomes counts what became of the web requests of one session in the
// fetcher log: denied by the user, and given up without an answer. The
// fetcher names the client address at the end of such a line ("(from ip)").
func webOutcomes(logs, subnet string) (denied, noAnswer int) {
	for _, line := range strings.Split(logs, "\n") {
		i := strings.LastIndex(line, " (from ")
		if i < 0 || !strings.HasSuffix(line, ")") {
			continue
		}
		if !inSubnet(line[i+len(" (from "):len(line)-1], subnet) {
			continue
		}
		switch {
		case strings.Contains(line[:i], " denied: "):
			denied++
		case strings.Contains(line[:i], " no answer: "):
			noAnswer++
		}
	}
	return denied, noAnswer
}

// sessionSummary says at the end of a session what the user may want to act
// on: hosts the proxy denied (with the commands that allow them), web
// requests that were denied or got no answer, and a draft the agent left.
// OpenCode had the screen until now, so this is the first moment ocbox can
// say it. Reports whether it printed anything.
func (a *App) sessionSummary(d *Docker, root, subnet string, start time.Time) bool {
	said := false
	since := start.UTC().Format(time.RFC3339)
	if subnet != "" && d.Running(ProxyName) {
		var mine []blockedHit
		for _, hit := range blockedHits(d, since) {
			if inSubnet(hit.IP, subnet) {
				mine = append(mine, hit)
			}
		}
		if hosts := countHits(mine); len(hosts) > 0 {
			a.info("the proxy blocked these hosts in this session:")
			a.printBlocked(a.Stderr, hosts)
			a.printAllowHints(a.Stderr, hosts)
			said = true
		}
	}
	if subnet != "" && a.S.Fetch && d.Running(FetchName) {
		logs, _ := d.Output(true, "logs", "--since", since, FetchName)
		if denied, noAnswer := webOutcomes(logs, subnet); denied+noAnswer > 0 {
			var parts []string
			if denied > 0 {
				parts = append(parts, fmt.Sprintf("%d denied", denied))
			}
			if noAnswer > 0 {
				parts = append(parts, fmt.Sprintf("%d without an answer", noAnswer))
			}
			a.tell(note("web tools were refused in this session: %s", strings.Join(parts, ", ")).do("details: ocbox fetchlog"))
			said = true
		}
	}
	if draftWaiting(root) {
		a.tell(note("a draft of the agent is waiting").at(DraftDir(root)).
			do("review and apply it with 'ocbox project apply', then continue with 'ocbox -- -c'"))
		said = true
	}
	return said
}

// Status ------------------------------------------------------------------------

// waitingWebRequests asks the fetcher how many web requests of each client
// address wait for an answer (nil: the fetcher does not say, e.g. an older
// image).
func waitingWebRequests(d *Docker) map[string]int {
	out, err := d.Output(false, "exec", FetchName, "cat", "/tmp/approvals-status.json")
	if err != nil {
		return nil
	}
	var m map[string]int
	if json.Unmarshal([]byte(out), &m) != nil {
		return nil
	}
	return m
}

// llmUsage asks the LLM gateway how many requests to the model every
// session sent, by container (nil: unknown, e.g. an older gateway image).
// The counts live in the gateway's memory and start at 0 when it restarts.
func llmUsage(d *Docker) map[string]int {
	out, err := d.Output(false, "exec", LLMName, "/ocbox-llm", "usage")
	if err != nil {
		return nil
	}
	var m map[string]int
	if json.Unmarshal([]byte(out), &m) != nil {
		return nil
	}
	return m
}

// usageText: "12 requests to the model", with limits "12 of 500 requests
// to the model, until 21:30".
func usageText(n int, l LLMLimits, now time.Time) string {
	s := fmt.Sprintf("%d requests to the model", n)
	if l.Requests > 0 {
		s = fmt.Sprintf("%d of %d requests to the model", n, l.Requests)
	}
	if !l.Until.IsZero() {
		until := l.Until.Local()
		layout := "15:04"
		if y, m, d := until.Date(); y != now.Local().Year() || m != now.Local().Month() || d != now.Local().Day() {
			layout = "2006-01-02 15:04"
		}
		if now.Before(l.Until) {
			s += ", until " + until.Format(layout)
		} else {
			s += ", time limit ended " + until.Format(layout)
		}
	}
	return s
}

// imageAge describes how old the image of a running container is ("" =
// unknown).
func imageAge(d *Docker, container string) string {
	id, err := d.Output(false, "inspect", "-f", "{{.Image}}", container)
	if err != nil {
		return ""
	}
	created, err := d.Output(false, "image", "inspect", "-f", "{{.Created}}", strings.TrimSpace(id))
	if err != nil {
		return ""
	}
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(created))
	if err != nil {
		return ""
	}
	return "image built " + ago(time.Since(t))
}

// ago: "3 days ago", "5 hours ago", "today".
func ago(d time.Duration) string {
	switch days := int(d.Hours() / 24); {
	case days > 1:
		return fmt.Sprintf("%d days ago", days)
	case days == 1:
		return "yesterday"
	case d >= 2*time.Hour:
		return fmt.Sprintf("%d hours ago", int(d.Hours()))
	}
	return "today"
}

// Status shows proxy, fetcher, LLM gateway and the running sessions with their project.
func (a *App) Status() error {
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	for _, c := range []struct{ label, name string }{{"proxy", ProxyName}, {"fetcher", FetchName}, {"llm", LLMName}} {
		state := "not running – it starts with the next session, or: ocbox up"
		if c.name == FetchName && !a.S.Fetch {
			state = "off (OCBOX_FETCH=0)"
		} else if d.Running(c.name) {
			state = "running"
			if age := imageAge(d, c.name); age != "" {
				state += " (" + age + ")"
			}
			if c.name == FetchName && !d.Running(FetchEgressName) {
				state += ", but its way out (" + FetchEgressName + ") is not – the web tools fail: ocbox restart"
			}
		}
		fmt.Fprintf(a.Stdout, "%-9s%s\n", c.label, state)
	}
	out, err := d.Output(false, "ps", "--filter", "label=ocbox-sandbox-session=1",
		"--format", `{{.Names}}	{{.Label "`+ProjectLabel+`"}}	{{.Image}}	{{.RunningFor}}`)
	if err != nil {
		return err
	}
	var rows [][]string
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if f := strings.Split(l, "\t"); len(f) == 4 {
			rows = append(rows, f)
		}
	}
	if len(rows) == 0 {
		fmt.Fprintln(a.Stdout, "\nno sessions running")
		return nil
	}
	waiting := waitingWebRequests(d)
	usage := llmUsage(d)
	recs := loadSessionRecords(a.S.DataDir)
	fmt.Fprintf(a.Stdout, "\nsessions (%d):\n", len(rows))
	for _, f := range rows {
		name, dir, image, running := f[0], f[1], f[2], f[3]
		line := fmt.Sprintf("  %s  (%s, started %s)", visible(dir), image, running)
		if n, ok := usage[name]; ok {
			line += "  –  " + usageText(n, readLLMLimits(a.S.DataDir, name), time.Now())
		}
		for _, r := range recs {
			if r.Container != name || !r.End.IsZero() {
				continue
			}
			n := 0
			for ip, c := range waiting {
				if inSubnet(ip, r.Subnet) {
					n += c
				}
			}
			if n > 0 {
				line += fmt.Sprintf("  –  web tools waiting for your answer (%d)", n)
			}
		}
		fmt.Fprintln(a.Stdout, line)
	}
	return nil
}
