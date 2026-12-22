package oc

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Allow adds hosts to the personal allowlist and reloads the proxy.
func (a *App) Allow(args []string) error {
	path, key, root, hosts, err := a.allowScope(args)
	if err != nil {
		return err
	}
	named := len(hosts) > 0
	if !named {
		if hosts, err = a.pickBlocked(key, root); err != nil || len(hosts) == 0 {
			return err
		}
	}
	norm := make([]string, 0, len(hosts))
	for _, h := range hosts {
		n, err := NormalizeHost(h)
		if err != nil {
			return err
		}
		norm = append(norm, n)
	}
	if llm := a.llmHost(); llm != "" {
		for _, h := range norm {
			if coversHost(h, llm) {
				return note("LLM server not added: it never goes on the allowlist").at(h).why("warnings")
			}
		}
	}
	if err := a.confirmEntries(norm, key, root); err != nil {
		return err
	}
	if key == "" {
		if _, err := AddHosts(path, norm, time.Now()); err != nil {
			return err
		}
	} else if _, err := addProjectHosts(a.S.ConfigDir, key, root, norm, time.Now()); err != nil {
		return err
	}
	// what the proxy saw of a host the user named: the list offered by
	// pickBlocked holds nothing else
	var hits []blockedHit
	seen := false
	if d, err := a.dockerCLI(); named && err == nil && d.Running(ProxyName) {
		if hits, seen = blockedHits(d, "2h"), true; key != "" {
			hits, _ = a.projectHits(hits, key)
		}
	}
	for _, h := range norm {
		m := note("allowed %s: %s", scopeName(key, root), h)
		if seen {
			m.at(blockedBefore(hits, h))
		}
		a.tell(m)
	}
	if key != "" {
		if _, err := ExecGit(root, "rev-parse", "--git-dir"); err != nil {
			a.tell(note("no git repository here: the entry counts for this folder only").at(root).do("for all projects: ocbox allow -g <host>"))
		}
	}
	a.reloadProxy()
	return nil
}

// confirmEntries looks at the entries `ocbox allow` is about to add
// (EntryRisk). One the proxy never connects to is refused: it would look
// allowed and not work. One that opens more than a host on the internet is
// added only after a yes in the terminal that names what it opens: the
// request often comes from the agent ("please run ocbox allow …").
func (a *App) confirmEntries(entries []string, key, root string) error {
	for _, h := range entries {
		if never, _ := EntryRisk(h); never != "" {
			return note("not added: the proxy never connects to %s", never).at(h).do("%s", forwardHint(h))
		}
	}
	for _, h := range entries {
		_, broad := EntryRisk(h)
		if broad == "" {
			continue
		}
		if !a.interactive() {
			return note("broad entry not added without a terminal").at(h+": "+broad).do("run 'ocbox allow %s' in a terminal", h)
		}
		a.tell(note("this entry %s", broad).at(visible(h)))
		fmt.Fprintf(a.Stderr, "Allow it %s? [y/N] ", scopeName(key, root))
		if !isYes(readLine(a.stdin())) {
			return errors.New("nothing allowed")
		}
	}
	return nil
}

// readLine reads one line without reading ahead, so that the next question
// finds the rest of the input.
func readLine(r io.Reader) string {
	var line []byte
	b := make([]byte, 1)
	for {
		n, err := r.Read(b)
		if n == 1 && b[0] == '\n' {
			break
		}
		if n == 1 {
			line = append(line, b[0])
		}
		if err != nil {
			break
		}
	}
	return strings.TrimSpace(string(line))
}

// pickBlocked is `ocbox allow` without a host: it lists what the proxy denied
// in the last 2 hours (for the project key, or with -g for all projects)
// and asks which of these hosts to allow. The names come from the sandbox,
// so nothing is preselected and Enter allows none.
func (a *App) pickBlocked(key, root string) ([]string, error) {
	d, err := a.dockerCLI()
	if err != nil {
		return nil, err
	}
	if !a.interactive() || !d.Running(ProxyName) {
		return nil, errNoHosts
	}
	hits := blockedHits(d, "2h")
	scope := "for all projects"
	if key != "" {
		hits, _ = a.projectHits(hits, key)
		scope = "for project " + ProjectName(root)
	}
	var hosts []string
	for _, hc := range countHits(hits) {
		n, err := NormalizeHost(allowArg(hc.Host))
		if err != nil || slices.Contains(hosts, n) || len(hosts) >= 20 {
			continue
		}
		// not what `ocbox allow` refuses anyway (loopback, ocbox's own containers)
		if never, _ := EntryRisk(n); never == "" {
			hosts = append(hosts, n)
		}
	}
	if len(hosts) == 0 {
		return nil, note("nothing was blocked %s in the last 2h", scope).do("name the host: ocbox allow [-g] <host>[:port]")
	}
	fmt.Fprintf(a.Stderr, "ocbox: the proxy blocked these hosts %s in the last 2h:\n\n", scope)
	for i, h := range hosts {
		fmt.Fprintf(a.Stderr, "  %2d  %s\n", i+1, visible(h))
	}
	fmt.Fprint(a.Stderr, "\nThe names come from the sandbox: allow only hosts you know and the project needs.\nAllow which? (numbers like 1 3, a = all, Enter = none) ")
	line := readLine(a.stdin())
	var picked []string
	for _, f := range strings.FieldsFunc(line, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' || r == '\r' || r == '\n' }) {
		if f == "a" || f == "all" {
			return hosts, nil
		}
		n, err := strconv.Atoi(f)
		if err != nil || n < 1 || n > len(hosts) {
			return nil, note("nothing allowed: %q is not a number from the list", f)
		}
		if !slices.Contains(picked, hosts[n-1]) {
			picked = append(picked, hosts[n-1])
		}
	}
	if len(picked) == 0 {
		a.info("nothing allowed")
	}
	return picked, nil
}

// Disallow removes hosts from the personal allowlist.
func (a *App) Disallow(args []string) error {
	path, key, root, hosts, err := a.allowScope(args)
	if err != nil {
		return err
	}
	if len(hosts) == 0 {
		return errNoHosts
	}
	norm := make([]string, 0, len(hosts))
	for _, h := range hosts {
		n, err := NormalizeHost(h)
		if err != nil {
			// whatever stands in the file can be taken out of it, also a
			// line from before the entries were checked this strictly
			n = strings.ToLower(strings.TrimSpace(h))
		}
		norm = append(norm, n)
	}
	removed, err := RemoveHosts(path, norm)
	if os.IsNotExist(err) {
		return fmt.Errorf("no allowlist %s yet", scopeName(key, root))
	} else if err != nil {
		return err
	}
	for _, h := range removed {
		a.info("removed %s: %s", scopeName(key, root), h)
	}
	var missing []string
	for _, h := range norm {
		if h = visible(h); !slices.Contains(removed, h) && !slices.Contains(missing, h) {
			missing = append(missing, h)
		}
	}
	if len(missing) > 0 {
		if key == "" {
			a.tell(note("not on your global allowlist (%d)", len(missing)).at(missing...).
				do("an entry of the list in the proxy image changes in the repo only"))
		} else {
			a.tell(note("not on the allowlist of this project (%d)", len(missing)).at(missing...).
				do("a global entry: ocbox disallow --global <host>"))
		}
	}
	a.reloadProxy()
	return nil
}

// scopeName names the list for messages.
func scopeName(key, root string) string {
	if key == "" {
		return "globally"
	}
	return "for project " + ProjectName(root)
}

// Allowlist prints the global allowlist of the running proxy and the
// allowlist of the current project.
func (a *App) Allowlist() error {
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	// an entry `ocbox allow` wrote shows since when it is on the list
	list := func(entries []string, path string) {
		dates := addedDates(path)
		for _, e := range entries {
			if day := dates[e]; day != "" {
				e += "  # added " + day
			}
			fmt.Fprintln(a.Stdout, e)
		}
	}
	user := UserAllowlist(a.S.ConfigDir)
	fmt.Fprintln(a.Stdout, "# global (all projects)")
	if !d.Running(ProxyName) {
		// the proxy merges its built-in list with the user's: show at least that one
		fmt.Fprintln(a.Stdout, "# (proxy not running: only your own entries, without the list built into the proxy image – ocbox up)")
		list(ReadAllowlist(user), user)
	} else {
		out, err := d.Output(false, "exec", ProxyName, "sh", "-c",
			`cat /run/squid/allow-domains.txt; grep -v "^192.0.2.255/32$" /run/squid/allow-ips.txt; cat /run/squid/allow-ports.txt 2>/dev/null; true`)
		if err != nil {
			return err
		}
		list(strings.Fields(out), user)
	}
	_, key, root, _, err := a.allowScope(nil)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.Stdout, "\n# project %s (%s)\n", ProjectName(root), root)
	project := ProjectAllowlist(a.S.ConfigDir, key)
	list(ReadAllowlist(project), project)
	return nil
}

// Blocked shows which hosts the proxy denied for the current project (-a:
// for all projects), and the commands that would allow them.
func (a *App) Blocked(args []string) error {
	since, all := "2h", false
	for _, x := range args {
		switch x {
		case "-a", "--all":
			all = true
		default:
			if strings.HasPrefix(x, "-") {
				return usageError("blocked", "unknown option %q", x)
			}
			since = x
		}
	}
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	if !d.Running(ProxyName) {
		return note("proxy not running").do("ocbox up")
	}
	hits := blockedHits(d, since)
	if all {
		hosts := a.printBlockedByProject(hits)
		if hosts == 0 {
			a.say("nothing blocked in the last %s", since)
		}
		return nil
	}
	_, key, root, _, err := a.allowScope(nil)
	if err != nil {
		return err
	}
	mine, others := a.projectHits(hits, key)
	hosts := countHits(mine)
	a.printBlocked(a.Stdout, hosts)
	if len(hosts) == 0 {
		a.say("nothing blocked for project %s in the last %s", ProjectName(root), since)
	} else {
		a.printAllowHints(a.Stdout, hosts)
	}
	if others > 0 {
		a.report(note("more requests were blocked for other projects (%d)", others).do("all of them: ocbox blocked -a"))
	}
	return nil
}

// projectHits splits the hits: those of the project key, and the number of
// the others. A hit ocbox cannot place (no record of its session) counts
// for the project when no session of another project had that address, so
// that nothing gets lost.
func (a *App) projectHits(hits []blockedHit, key string) (mine []blockedHit, others int) {
	recs := loadSessionRecords(a.S.DataDir)
	for _, hit := range hits {
		if r := recordFor(recs, hit.IP, hit.Time); r == nil || r.Key == key {
			mine = append(mine, hit)
		} else {
			others++
		}
	}
	return mine, others
}

// printBlockedByProject lists the hits of every project under its name and
// returns the number of lines.
func (a *App) printBlockedByProject(hits []blockedHit) int {
	recs := loadSessionRecords(a.S.DataDir)
	byProject := map[string][]blockedHit{}
	var order []string
	for _, hit := range hits {
		name := "(unknown session)"
		if r := recordFor(recs, hit.IP, hit.Time); r != nil {
			name = r.Root
		}
		if _, ok := byProject[name]; !ok {
			order = append(order, name)
		}
		byProject[name] = append(byProject[name], hit)
	}
	slices.Sort(order)
	n := 0
	for _, name := range order {
		fmt.Fprintf(a.Stdout, "# %s\n", visible(name))
		hosts := countHits(byProject[name])
		a.printBlocked(a.Stdout, hosts)
		n += len(hosts)
	}
	if n > 0 {
		fmt.Fprintln(a.Stdout, "\nTo allow a host, run 'ocbox allow <host>' in the folder of its project (ocbox blocked there shows the lines to copy).")
	}
	return n
}

// recentlyBlocked are the hosts the proxy denied lately, for all projects
// (ocbox doctor).
func (a *App) recentlyBlocked(d *Docker, since string) []HostCount {
	if !d.Running(ProxyName) {
		return nil
	}
	return countHits(blockedHits(d, since))
}

// allowArg turns a blocked host:port into the argument for `ocbox allow`: an
// entry without port covers 80 and 443.
func allowArg(hostPort string) string {
	for _, p := range []string{":443", ":80"} {
		if h, ok := strings.CutSuffix(hostPort, p); ok {
			return h
		}
	}
	return hostPort
}
