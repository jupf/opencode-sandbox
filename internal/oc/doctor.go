package oc

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Doctor -------------------------------------------------------------------------

const doctorScript = `
bad=0
# the root file system is read-only and OpenCode creates its data directory
# even for --version: it gets a home under /tmp
echo "--- opencode: $(HOME=/tmp/home XDG_DATA_HOME=/tmp/home/data XDG_CONFIG_HOME=/tmp/home/config XDG_STATE_HOME=/tmp/home/state XDG_CACHE_HOME=/tmp/home/cache opencode --version 2>&1 | tail -n 1)"
printf "%-40s" "direct (no proxy) https://example.com:"; if curl -s -o /dev/null -m 5 --noproxy "*" https://example.com; then echo "REACHABLE (bad!)"; bad=1; else echo "blocked (good)"; fi
printf "%-40s" "via proxy https://example.com:"; c=$(curl -s -o /dev/null -w "%{http_code}" -m 10 https://example.com); [ "$c" = 000 ] || [ "$c" = 403 ] && echo "blocked (good, not allowlisted)" || echo "HTTP $c (allowlisted?)"
printf "%-40s" "DNS example.com inside sandbox:"; if getent hosts example.com >/dev/null; then echo "RESOLVES (bad: data can leave in DNS queries)"; bad=1; else echo "no external DNS (good)"; fi
printf "%-40s" "fetcher http://ocbox-fetch:8000:"; for i in 1 2 3 4 5 6 7 8 9 10; do c=$(curl -s -o /dev/null -w "%{http_code}" -m 5 http://ocbox-fetch:8000/mcp); [ "$c" != 000 ] && break; sleep 1; done; [ "$c" != 000 ] && echo "up (HTTP $c)" || echo "DOWN"
# the LLM server, the way OpenCode reaches it: through the LLM gateway, which puts in the key of the env file
# (-m: longer than the 30 seconds the gateway tries to connect, so that its answer arrives)
url=$(sed -n 's/^ *"baseURL": *"\([^"]*\)".*/\1/p' /etc/opencode/opencode.jsonc | head -n 1)
up=${OCBOX_LLM_UPSTREAM:-the LLM server}
printf "%-40s" "LLM server:"
if [ "$url" != "$OCBOX_LLM_URL" ]; then echo "this image does not use the LLM gateway (!) (baseURL '$url') – image too old or not built from this version: $OCBOX_IMAGE_ADVICE"
else
  if grep -q 'anthropic-compatible' /etc/opencode/opencode.jsonc; then
    r=$(curl -s -o /dev/null -w "%{http_code} %header{x-ocbox-llm}" --connect-timeout 10 -m 40 -H "x-api-key: $OCBOX_LLM_API_KEY" -H "anthropic-version: 2023-06-01" "$url/models")
  else
    r=$(curl -s -o /dev/null -w "%{http_code} %header{x-ocbox-llm}" --connect-timeout 10 -m 40 -H "Authorization: Bearer $OCBOX_LLM_API_KEY" "$url/models")
  fi
  c=${r%% *}; gw=${r#* }
  case "$c/$gw" in
    000/*) echo "LLM gateway ocbox-llm NOT reachable (!) – ocbox restart, then: docker logs ocbox-llm" ;;
    */upstream) echo "$up NOT reachable from the LLM gateway (!) (host name, port, certificate or server down? details: docker logs ocbox-llm)" ;;
    */token) echo "the LLM gateway does not accept the token of this session (!) – ocbox restart; if that does not help, ocbox and the gateway image are of different versions: $OCBOX_IMAGE_ADVICE" ;;
    */?*) echo "the LLM gateway refused the request (!) ($gw, HTTP $c)" ;;
    2*/) echo "$up ok (HTTP $c, key accepted)" ;;
    401/) echo "$up reachable, but the key was rejected (!) (HTTP 401) – check OCBOX_LLM_API_KEY in the env file" ;;
    403/) echo "$up HTTP 403 (!) – the key has no access" ;;
    404/|405/) echo "$up reachable (HTTP $c for /models, this server has no model list; key not checked)" ;;
    *) echo "$up HTTP $c (!)" ;;
  esac
fi
# the TLS name check of the proxy: a CONNECT to a host that ocbox allowed for this check alone, with another
# name in the TLS handshake. ocbox reads in the proxy log what became of it (tlsNameVerdict). 403: the proxy
# has not loaded the entry yet
if [ -n "$OCBOX_TLS_ALLOWED" ]; then for i in 1 2 3 4 5 6 7 8 9 10; do c=$(curl -sk -o /dev/null -w "%{http_connect}" -m 10 --connect-to "$OCBOX_TLS_OTHER:443:$OCBOX_TLS_ALLOWED:443" "https://$OCBOX_TLS_OTHER/"); [ "$c" != 403 ] && [ "$c" != 000 ] && break; sleep 1; done; fi
# the host itself: a helper in the host's network listens on OCBOX_PROBE_PORT on all addresses and counts who gets through
for ip in $OCBOX_PROBE_ADDRS; do curl -s -o /dev/null -m 3 --noproxy "*" "http://$ip:$OCBOX_PROBE_PORT/" || true; done
exit $bad
`

// probeAddrs are the addresses at which a session could reach the host if
// the bridge of its network had an address there: the gateway docker
// reports and the first address of each subnet.
func probeAddrs(d *Docker, network string) []string {
	out, err := d.Output(false, "network", "inspect", "-f", "{{range .IPAM.Config}}{{.Subnet}} {{.Gateway}} {{end}}", network)
	if err != nil {
		return nil
	}
	var addrs []string
	add := func(ip net.IP) {
		if ip = ip.To4(); ip != nil && !slices.Contains(addrs, ip.String()) {
			addrs = append(addrs, ip.String())
		}
	}
	for _, f := range strings.Fields(out) {
		if ip, ipnet, err := net.ParseCIDR(f); err == nil {
			if first := ip.Mask(ipnet.Mask).To4(); first != nil {
				first[3]++
				add(first)
			}
		} else if ip := net.ParseIP(f); ip != nil {
			add(ip)
		}
	}
	return addrs
}

// Doctor checks the network isolation of the sandbox. It returns an error
// if the sandbox reaches something it must not.
func (a *App) Doctor() error {
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	fmt.Fprintf(a.Stdout, "ocbox %s\n", Version)
	cwd, _ := os.Getwd()
	variant, err := PickVariant(a.S, ProjectRoot(cwd, ExecGit))
	if err != nil {
		return err
	}
	images := append(a.infraImages(), a.S.ImageMain(variant))
	if err := a.checkImages(d, images...); err != nil {
		return err
	}
	if err := a.Up(); err != nil {
		return err
	}
	a.say("variant: %s  image: %s", variant, a.S.ImageMain(variant))
	name := fmt.Sprintf("ocbox-doctor-%d", os.Getpid())
	pool, poolFrom, err := a.networkPool(d)
	if err != nil {
		return err
	}
	network, err := createSessionNet(d, pool, name)
	if err != nil {
		return fmt.Errorf("session network: %w", err)
	}
	defer removeSessionNet(d, network)
	if subnet, err := sessionSubnet(d, network); err == nil {
		// so that what the checks below get denied shows up under no project
		ended, _ := a.recordSession(sessionRecord{Container: name, Subnet: subnet, Root: "(ocbox doctor)"})
		defer ended()
	}
	// Does the proxy check the name in a TLS handshake? The session of this
	// check gets an allowlist of its own with one host that does not exist.
	tlsAllowed, tlsOther, tlsDone, tlsErr := a.doctorTLSEntry(d, name, network)
	defer tlsDone()
	// Can the session reach the host? Without inhibit_ipv4 (older Docker)
	// the bridge of the network has an address on the host, and everything
	// listening on 0.0.0.0 there is reachable. A helper listens where the
	// bridges are and counts (hostProbe).
	probePort, probeHits, probeDone, probeErr := a.hostProbe(d, name+"-probe")
	defer probeDone()
	// the same limits as a session (BuildRunArgs), and the same extra
	// arguments: what they switch off is switched off for the checks too
	args := []string{"run", "--rm", "--name", name, "--network", network}
	args = append(args, UserArgs()...)
	if sandboxEnv, _, err := a.splitEnvFiles(); err == nil {
		args = append(args, "--env-file", sandboxEnv)
	}
	// a token for the LLM gateway, as in a session, for the LLM check
	if subnet, err := sessionSubnet(d, network); err == nil {
		if tokenFile, tokenDone, err := a.llmSession(name, subnet, LLMLimits{}); err == nil {
			defer tokenDone()
			args = append(args, "--env-file", tokenFile)
		}
	}
	args = append(args, "-e", "OCBOX_LLM_URL="+LLMURL, "-e", "OCBOX_LLM_UPSTREAM="+a.llmUpstream(d))
	args = append(args, "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"--read-only", "--tmpfs", "/tmp:mode=1777",
		"-e", "HTTP_PROXY="+ProxyURL, "-e", "HTTPS_PROXY="+ProxyURL, "-e", "NO_PROXY="+NoProxy,
		"-e", "OCBOX_PROBE_ADDRS="+strings.Join(probeAddrs(d, network), " "), "-e", fmt.Sprintf("OCBOX_PROBE_PORT=%d", probePort),
		"-e", "OCBOX_TLS_ALLOWED="+tlsAllowed, "-e", "OCBOX_TLS_OTHER="+tlsOther,
		"-e", "OCBOX_IMAGE_ADVICE="+a.imageAdvice(""))
	args = append(args, a.S.DockerArgs...)
	args = append(args, "--entrypoint", "sh", a.imageIDs[a.S.ImageMain(variant)], "-c", doctorScript)
	// the checks print as they go; a copy tells the summary what they found
	var checks, rest strings.Builder
	shown := d.Stdout
	d.Stdout = io.MultiWriter(shown, &checks)
	runErr := d.Run(args...)
	d.Stdout = shown
	failed := false
	line := func(k, v string) {
		fmt.Fprintf(a.Stdout, "%-40s%s\n", k, v)
		fmt.Fprintln(&rest, v)
	}
	if strings.Contains(checks.String(), llmNotReached) {
		label := "LLM server, cause:"
		for _, l := range a.llmCause(d, pool) {
			line(label, l)
			label = ""
		}
	}
	switch {
	case probeErr != nil:
		line("host via the session network:", "not tested (!) ("+probeErr.Error()+")")
	case probeHits() > 0:
		line("host via the session network:", "REACHABLE (bad! services on this computer are open to the sandbox – Docker too old for inhibit_ipv4?)")
		failed = true
	default:
		line("host via the session network:", "not reachable (good)")
	}
	if pool.IsValid() {
		line("address range of the networks:", pool.String()+" ("+poolFrom+")")
	} else {
		line("address range of the networks:", "chosen by Docker")
	}
	line("IDs of the images:", a.imagesOrigin(images))
	// what changes the sandbox from outside (status.go)
	if len(a.S.DockerArgs) > 0 {
		extra := visible(strings.Join(a.S.DockerArgs, " "))
		if risky := riskyDockerArgs(a.S.DockerArgs); len(risky) > 0 {
			extra += " (!) – " + strings.Join(risky, ", ") + " switch off parts of the sandbox; the checks above ran with them"
		}
		line("extra docker arguments:", extra)
	}
	if len(a.S.FromEnv) > 0 {
		line("settings from the environment:", visible(strings.Join(a.S.FromEnv, ", "))+" – they win over the settings file")
	}
	if startedAsRoot() {
		line("user of the sandbox:", "root (!) – ocbox was started as root; start it as your own user")
	}
	switch verdict, state := a.doctorTLSName(d, tlsAllowed, tlsOther, tlsErr); state {
	case tlsNameBad:
		line("TLS name check of the proxy:", verdict)
		failed = true
	default:
		line("TLS name check of the proxy:", verdict)
	}
	if hint := a.llmKeyHint(); hint != "" {
		line("LLM API key:", hint)
	}
	key := ""
	if root := ProjectRoot(cwd, ExecGit); root != "" {
		key = HomeKey(root)
	}
	if env, ok := a.llmImageEnv(d); ok {
		line("requests to the model:", llmFilterInfo(env))
	}
	if llm, remove := a.llmHostAllowed(key); len(remove) > 0 {
		line("LLM server on the allowlist:", llm+" (!) – the agent reaches every path of it past the LLM gateway: "+strings.Join(remove, "; "))
	}
	if a.S.Registry != "" {
		switch outdated, err := a.outdatedImages(d, variant); {
		case err != nil:
			line("images:", "not compared with the registry ("+err.Error()+")")
		case len(outdated) > 0:
			line("images:", "newer in the registry: "+strings.Join(outdated, ", ")+" – ocbox pull")
		default:
			line("images:", "up to date")
		}
	}
	if a.S.Fetch {
		// also with a fetcher too old for the approval bridge: that one has
		// a route out of its own
		state, routeOut := fetchEgressState(d)
		line("fetcher egress:", state)
		failed = failed || routeOut
		a.doctorApprovals(d, line)
	}
	if hosts := withoutDoctorHosts(a.recentlyBlocked(d, "10m")); len(hosts) > 0 {
		a.say("blocked by the proxy in the last 10 minutes:")
		a.printBlocked(a.Stdout, hosts)
	}
	if failed || runErr != nil {
		return note("a check of the isolation failed").do("see the lines marked bad above")
	}
	// the last line is the answer to "can I start?"
	if n := strings.Count(checks.String()+rest.String(), "(!)"); n > 0 {
		a.report(note("problems found (%d)", n).do("see the lines marked (!) above"))
	} else {
		a.report(note("all good").do("cd <project> && ocbox"))
	}
	return nil
}

// dialogState is where the dialog keeps its position, "" = position mode off.
func (a *App) dialogState() string {
	dialogKeyboard.Store(a.S.DialogKeyboard)
	if !a.S.DialogPosition {
		return ""
	}
	return filepath.Join(a.S.DataDir, "run")
}

// hostProbe starts the stand-in for a service of the host: a container of
// the LLM gateway image in the mode "probe", in the host's network. That is
// where the bridges of the docker networks are, also when docker runs in a
// virtual machine (Docker Desktop) or on another computer: a listener in
// the process ocbox would sit elsewhere there, and the check would say
// "not reachable" whatever is the case. Returns the port it listens on, how
// to count the connections that got through, and how to remove it.
func (a *App) hostProbe(d *Docker, name string) (port int, hits func() int, done func(), err error) {
	done = func() { _ = d.Quiet("rm", "-f", name) }
	logs := func() string {
		out, _ := d.Output(true, "logs", name)
		return out
	}
	hits = func() int { return strings.Count("\n"+logs(), "\nhit") }
	// The empty OCBOX_LLM_UPSTREAM is for an image from before this mode:
	// it would take "probe" for nothing and start the gateway itself in the
	// host's network. Without an upstream it ends at once.
	if err := d.Quiet("run", "-d", "--rm", "--name", name, "--network", "host",
		"--cap-drop", "ALL", "--read-only", "--security-opt", "no-new-privileges",
		"--memory", "64m", "--pids-limit", "64", "-e", "OCBOX_LLM_UPSTREAM=", a.imageIDs[a.S.ImageLLM()], "probe"); err != nil {
		return 0, hits, done, errors.New("the helper for this check did not start")
	}
	for i := 0; i < 30; i++ {
		for _, l := range strings.Split(logs(), "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(l), "listening "); ok {
				if port, err := strconv.Atoi(v); err == nil && port > 0 {
					return port, hits, done, nil
				}
			}
		}
		if !d.Running(name) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	return 0, hits, done, fmt.Errorf("the LLM gateway image is too old (%s)", a.imageAdvice(""))
}

// fetchEgressState says whether the fetcher's only way out is its egress
// container: every network of the fetcher must be internal (no route out,
// no external DNS), and the egress must run. routeOut is the case that
// breaks the isolation: the fetcher is in a network that is not internal.
func fetchEgressState(d *Docker) (state string, routeOut bool) {
	nets, err := d.Output(false, "inspect", "-f", "{{range $k, $v := .NetworkSettings.Networks}}{{println $k}}{{end}}", FetchName)
	if err != nil || len(strings.Fields(nets)) == 0 {
		return "not checked (!) (docker inspect " + FetchName + " failed)", false
	}
	for _, net := range strings.Fields(nets) {
		internal, err := d.Output(false, "network", "inspect", "-f", "{{.Internal}}", net)
		if err != nil || strings.TrimSpace(internal) != "true" {
			return "the fetcher is in the network " + net + ", which HAS A ROUTE OUT (bad! it would reach private addresses on its own): ocbox restart", true
		}
	}
	if !slices.Contains(strings.Fields(nets), NetFetch) || !d.Running(FetchEgressName) {
		return FetchEgressName + " not running or not connected (!) – the web tools cannot connect: ocbox restart", false
	}
	return "ok (the fetcher has no route out, it connects through " + FetchEgressName + ", public addresses only)", false
}

// doctorApprovals reports how research_fetch requests get approved.
func (a *App) doctorApprovals(d *Docker, line func(k, v string)) {
	if line == nil {
		line = func(k, v string) { fmt.Fprintf(a.Stdout, "%-40s%s\n", k, v) }
	}
	if d.Quiet("exec", FetchName, "test", "-f", "/app/approve_bridge.py") != nil {
		line("fetch approval bridge:", "MISSING (!) – fetcher image too old, the web tools are always denied ("+a.imageAdvice("")+")")
		return
	}
	line("fetch approval bridge:", "ok")
	_, fetchEnv, _ := a.splitEnvFiles()
	data, _ := os.ReadFile(fetchEnv)
	hostKey, provider := false, ""
	for _, l := range strings.Split(string(data), "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(l), "=")
		switch v = strings.TrimSpace(v); {
		case k == "OCBOX_SEARCH_API_KEY" && v != "":
			hostKey = true
		case k == "OCBOX_SEARCH_PROVIDER" && v != "":
			provider = strings.ToLower(v)
		}
	}
	fetcherKey := d.Quiet("exec", FetchName, "sh", "-c", `test -n "$OCBOX_SEARCH_API_KEY"`) == nil
	switch {
	case provider == "" && hostKey:
		line("research_search:", "off, tool not offered (no OCBOX_SEARCH_PROVIDER in the env file: "+strings.Join(SearchProviders, ", ")+")")
	case provider == "":
		line("research_search:", "off, tool not offered (no search set up: ocbox setup)")
	case !slices.Contains(SearchProviders, provider):
		line("research_search:", "off, tool not offered (unknown OCBOX_SEARCH_PROVIDER "+provider+": "+strings.Join(SearchProviders, ", ")+")")
	case fetcherKey:
		line("research_search:", "ok (provider "+provider+", OCBOX_SEARCH_API_KEY in the fetcher)")
	case hostKey:
		line("research_search:", "key in env file, but not in the running fetcher (!) – restart: ocbox restart")
	default:
		line("research_search:", "off, tool not offered (no OCBOX_SEARCH_API_KEY in the env file)")
	}
	line("fetch approval dialog:", DialogInfo(a.dialogState()))
}
