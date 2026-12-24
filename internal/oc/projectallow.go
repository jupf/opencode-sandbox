package oc

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Project allowlists.
//
// Next to the global allowlist (baked into the proxy image plus the user's
// allowlist.d/*.txt) every project can have hosts of its own:
// ConfigDir/allowlist.d/projects/<key>.txt, written only by ocbox on the host.
// The proxy is connected to every session network, so the client address
// tells it which session (and project) a request comes from: for each
// session ocbox writes DataDir/run/sessions/<container>.txt with
// "<subnet> <project key>", mounted read-only into the proxy, and
// reload-allowlist turns both into src-bound ACLs.
//
// A project may ask for hosts in .sandbox/allowlist.txt. That file is
// writable by the agent, so it is only a request: ocbox shows the hosts that are
// not allowed yet and adds them to the host-side list after a yes in the
// terminal. Each version of the request is asked once.

// projectRequestName is the request file in ProjectDir.
const projectRequestName = "allowlist.txt"

// ProjectAllowlist is the host-side allowlist of a project.
func ProjectAllowlist(configDir, key string) string {
	return filepath.Join(configDir, "allowlist.d", "projects", key+".txt")
}

// sessionDir holds the session -> project files for the proxy.
func sessionDir(dataDir string) string {
	return filepath.Join(dataDir, "run", "sessions")
}

// ReadAllowlist returns the entries of an allowlist file (nil if missing).
func ReadAllowlist(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var entries []string
	for _, l := range strings.Split(string(data), "\n") {
		if e := entryOf(l); e != "" {
			entries = append(entries, e)
		}
	}
	return entries
}

// addProjectHosts adds hosts to the project's list; a new file starts with
// the project path (for people reading the folder).
func addProjectHosts(configDir, key, project string, hosts []string, now time.Time) ([]string, error) {
	p := ProjectAllowlist(configDir, key)
	if !fileExists(p) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(p, []byte("# project: "+visible(project)+"\n"), 0o644); err != nil {
			return nil, err
		}
	}
	return AddHosts(p, hosts, now)
}

// SessionEntry is the line of a session file: "<subnet> <key>".
//
// infra are the addresses that proxy, fetcher and LLM gateway have in that
// network: the proxy serves the sandbox of a session, not the containers
// next to it. A fetcher that was taken over would otherwise use the
// allowlist of every running session.
func SessionEntry(subnet, key string, infra []string) string {
	if len(infra) == 0 {
		return subnet + " " + key + "\n"
	}
	return subnet + " " + key + " " + strings.Join(infra, ",") + "\n"
}

var subnetRe = regexp.MustCompile(`^[0-9]{1,3}(\.[0-9]{1,3}){3}/[0-9]{1,2}$`)

// sessionSubnet is the IPv4 subnet of a session network.
func sessionSubnet(d *Docker, net string) (string, error) {
	out, err := d.Output(false, "network", "inspect", "-f", "{{range .IPAM.Config}}{{.Subnet}} {{end}}", net)
	if err != nil {
		return "", err
	}
	for _, s := range strings.Fields(out) {
		if subnetRe.MatchString(s) {
			return s, nil
		}
	}
	return "", fmt.Errorf("network %s has no IPv4 subnet", net)
}

// registerSession tells the proxy which project the session network
// belongs to. The returned func removes the entry again.
func (a *App) registerSession(d *Docker, container, net, key string) (func(), error) {
	subnet, err := sessionSubnet(d, net)
	if err != nil {
		return nil, err
	}
	dir := sessionDir(a.S.DataDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	infra, err := infraAddrs(d, net)
	if err != nil {
		return nil, err
	}
	p := filepath.Join(dir, container+".txt")
	if err := os.WriteFile(p, []byte(SessionEntry(subnet, key, infra)), 0o644); err != nil {
		return nil, err
	}
	hasList := len(ReadAllowlist(ProjectAllowlist(a.S.ConfigDir, key))) > 0
	if hasList || len(infra) > 0 {
		// a proxy that did not load this file knows neither the session's
		// project nor the addresses it must not serve in this network
		// (infra): no session then
		if _, err := a.reloadProxyErr(); err != nil {
			_ = os.Remove(p)
			return nil, messageOf(err).do("'ocbox restart' starts the proxy again")
		}
	}
	return func() {
		_ = os.Remove(p)
		if hasList || len(ReadAllowlist(ProjectAllowlist(a.S.ConfigDir, key))) > 0 {
			a.reloadProxyQuiet()
		}
	}, nil
}

// pruneSessionFiles removes the entries of sessions that are gone. Files
// younger than a minute stay: their session may be starting right now.
func pruneSessionFiles(d *Docker, dataDir string) {
	files, _ := filepath.Glob(filepath.Join(sessionDir(dataDir), "*.txt"))
	for _, f := range files {
		fi, err := os.Stat(f)
		if err != nil || time.Since(fi.ModTime()) < time.Minute {
			continue
		}
		if !d.Exists("container", strings.TrimSuffix(filepath.Base(f), ".txt")) {
			_ = os.Remove(f)
		}
	}
}

// Requests ------------------------------------------------------------------------

// ProjectRequest reads .sandbox/allowlist.txt: the hosts it may ask for
// and the lines that are not taken. raw is nil without the file.
func ProjectRequest(root string) (hosts []string, skipped []skippedEntry, raw []byte, err error) {
	raw, err = readProjectSetting(filepath.Join(root, ProjectDir, projectRequestName))
	if err != nil || raw == nil {
		return nil, nil, nil, err
	}
	hosts, skipped = parseRequest(raw)
	return hosts, skipped, raw, nil
}

// skippedEntry is a line of a request that is not taken, and why.
type skippedEntry struct{ Entry, Why string }

// parseRequest splits an allowlist.txt into the hosts it may ask for and
// the lines that are not taken: those that are no host, and entries that a
// file of the project must not bring (EntryRisk). The agent can write that
// file, and between ten registries one line that opens a whole top-level
// domain or the computer itself is easily overlooked in a yes/no question.
// Who needs such an entry adds it with `ocbox allow`.
func parseRequest(raw []byte) (hosts []string, skipped []skippedEntry) {
	seen := map[string]bool{}
	for _, l := range strings.Split(string(raw), "\n") {
		e := entryOf(l)
		if e == "" {
			continue
		}
		h, err := NormalizeHost(e)
		if err != nil {
			skipped = append(skipped, skippedEntry{e, "not a host"})
			continue
		}
		if seen[h] {
			continue
		}
		seen[h] = true
		switch never, broad := EntryRisk(h); {
		case never != "":
			skipped = append(skipped, skippedEntry{h, "the proxy never connects to " + never})
		case broad != "":
			skipped = append(skipped, skippedEntry{h, broad + " (if the project needs it: ocbox allow " + h + ")"})
		default:
			hosts = append(hosts, h)
		}
	}
	return hosts, skipped
}

// reportSkipped names the lines of a request that were not taken.
func (a *App) reportSkipped(file string, skipped []skippedEntry) {
	if len(skipped) == 0 {
		return
	}
	m := note("entries of the project file not taken (%d)", len(skipped)).at("file: " + file)
	for _, s := range skipped {
		m.at(visible(s.Entry) + ": " + s.Why)
	}
	a.caution(m)
}

// missingHosts are the requested hosts that the list does not have yet.
func missingHosts(requested, have []string) []string {
	h := map[string]bool{}
	for _, e := range have {
		h[e] = true
	}
	var miss []string
	for _, r := range requested {
		if !h[r] {
			miss = append(miss, r)
		}
	}
	return miss
}

func requestStatePath(dataDir, key string) string {
	return filepath.Join(dataDir, "project-allowlist", key+".answered")
}

func hashOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// pendingProjectHosts are the hosts .sandbox/allowlist.txt asks for that
// the project list does not have and that were not asked about yet (once
// per version of the file), with the content of the file for the record.
func (a *App) pendingProjectHosts(root, key string) (miss []string, raw []byte, err error) {
	hosts, skipped, raw, err := ProjectRequest(root)
	if err != nil || raw == nil {
		return nil, nil, err
	}
	state := requestStatePath(a.S.DataDir, key)
	if old, err := os.ReadFile(state); err == nil && strings.TrimSpace(string(old)) == hashOf(raw) {
		return nil, raw, nil
	}
	file := filepath.Join(root, ProjectDir, projectRequestName)
	a.reportSkipped(file, skipped)
	hosts = a.dropLLMHost(hosts, file)
	return missingHosts(hosts, ReadAllowlist(ProjectAllowlist(a.S.ConfigDir, key))), raw, nil
}

// answerProjectRequest records the answer for this version of the file and,
// on a yes, adds the hosts to the project's allowlist.
func (a *App) answerProjectRequest(root, key string, miss []string, raw []byte, allow bool) error {
	file := filepath.Join(root, ProjectDir, projectRequestName)
	if allow {
		added, err := addProjectHosts(a.S.ConfigDir, key, root, miss, time.Now())
		if err != nil {
			return err
		}
		for _, h := range added {
			a.info("allowed for this project: %s", h)
		}
	} else if len(miss) > 0 {
		a.tell(note("hosts not allowed: asked again when the project file changes").at(file).do("any time: ocbox allow <host>"))
	}
	return writeState(requestStatePath(a.S.DataDir, key), raw)
}

// askProjectRequest asks once per version of .sandbox/allowlist.txt for
// the hosts the project list does not have yet.
func (a *App) askProjectRequest(root, key string) error {
	miss, raw, err := a.pendingProjectHosts(root, key)
	if err != nil || raw == nil {
		return err
	}
	file := filepath.Join(root, ProjectDir, projectRequestName)
	if len(miss) == 0 {
		return writeState(requestStatePath(a.S.DataDir, key), raw)
	}
	if !a.interactive() {
		a.tell(note("project file asks for hosts: not allowed without a terminal").at("file: "+file, strings.Join(miss, ", ")).
			do("run 'ocbox allow <host>' in the project"))
		return nil
	}
	a.tell(note("the project file asks for network access (%s)", counted(len(miss), "host")).at("file: " + file).at(miss...))
	fmt.Fprint(a.Stderr, "Allow these hosts for this project? [y/N] ")
	line, _ := bufio.NewReader(a.stdin()).ReadString('\n')
	return a.answerProjectRequest(root, key, miss, raw, isYes(strings.TrimSpace(line)))
}

func writeState(path string, raw []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(hashOf(raw)+"\n"), 0o600)
}

// Commands ------------------------------------------------------------------------

// allowScope splits -g/--global off the arguments and names the target
// list: the user's global list, or the list of the current project.
func (a *App) allowScope(args []string) (path, key, root string, hosts []string, err error) {
	global := false
	for _, x := range args {
		switch x {
		case "-g", "--global":
			global = true
		default:
			hosts = append(hosts, x)
		}
	}
	if global {
		return UserAllowlist(a.S.ConfigDir), "", "", hosts, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", "", "", nil, err
	}
	root = ProjectRoot(cwd, ExecGit)
	key = HomeKey(root)
	return ProjectAllowlist(a.S.ConfigDir, key), key, root, hosts, nil
}

// errNoHosts is the usage error of allow/disallow.
var errNoHosts = note("no host given").at("usage: ocbox allow|disallow [-g|--global] <host|.domain|ip[/cidr]>[:port]...")
