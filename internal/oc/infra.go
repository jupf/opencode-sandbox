package oc

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Infrastructure ---------------------------------------------------------------

func (a *App) ensureNetworks(d *Docker) error {
	pruneSessionNets(d)
	pruneSessionFiles(d, a.S.DataDir)
	pruneLLMSessions(d, a.S.DataDir)
	pruneGitConfigs(d, a.S.DataDir)
	pruneForwards(d)
	pruneMountHelpers(d)
	pool, _, err := a.networkPool(d)
	if err != nil {
		return err
	}
	infraNets := []infraNet{{NetEgress, []string{"network", "create", "--label", "ocbox-sandbox=1", NetEgress}, d.Desktop}}
	if a.S.Fetch {
		infraNets = append(infraNets, infraNet{NetFetch, FetchNetworkArgs(), false})
	}
	var stale []string
	for _, n := range infraNets {
		old, err := a.ensureInfraNet(d, pool, n)
		if err != nil {
			return err
		}
		if old {
			stale = append(stale, n.name)
		}
	}
	if len(stale) > 0 {
		a.tell(note("networks still in the old address range (%s)", counted(len(stale), "network")).
			at(strings.Join(stale, ", ") + " (sessions are running)").
			do("ocbox restart (a running session keeps its network until it ends)"))
	}
	if !a.S.Fetch {
		return nil
	}
	// A network of this name that ocbox did not create (or an old one) may
	// have a route out: the fetcher would be past its egress container.
	if internal, err := d.Output(false, "network", "inspect", "-f", "{{.Internal}}", NetFetch); err == nil && strings.TrimSpace(internal) == "false" {
		return note("the fetcher's network is not internal: it would have a route out").at(NetFetch).do("ocbox down, then: docker network rm %s", NetFetch)
	}
	return nil
}

// infraConfigLabel holds a hash of what proxy, fetcher or LLM gateway was
// started with: its image, its arguments and (fetcher, gateway) its env file.
const infraConfigLabel = "ocbox-config"

// startInfra starts proxy, fetcher or LLM gateway if it is not running. A
// running one is replaced when its image or its settings changed since it
// started (a new key in the env file, OCBOX_FETCH_SEARCH_RESULTS, a pulled or built
// image) – nobody remembers `ocbox restart` after editing a file. With a
// session running it stays, because a restart cuts that session's
// downloads and waiting web requests; Up says so once.
func (a *App) startInfra(d *Docker, name, image, config string, extra ...string) error {
	return a.startInfraOn(d, NetEgress, nil, name, image, config, extra...)
}

// startInfraOn is startInfra with the first network of the container and
// the command to run instead of the image's own (nil: that one).
func (a *App) startInfraOn(d *Docker, network string, command []string, name, image, config string, extra ...string) error {
	id, err := a.imageID(d, image)
	if err != nil {
		return err
	}
	want := hashOf([]byte(id + "\x00" + strings.Join(extra, "\x00") + "\x00" + config +
		"\x00" + network + "\x00" + strings.Join(command, "\x00")))
	if d.Running(name) {
		out, err := d.Output(false, "inspect", "-f", `{{index .Config.Labels "`+infraConfigLabel+`"}} {{.Image}}`, name)
		if err != nil {
			return err
		}
		have, runs, _ := strings.Cut(strings.TrimSpace(out), " ")
		if have == want && runs == id {
			return nil
		}
		if out, _ := d.Output(false, "ps", "-q", "--filter", "label=ocbox-sandbox-session=1"); strings.TrimSpace(out) != "" {
			// an older image of ocbox may stay for the open sessions, any
			// other one must not get a new session
			if runs != id && !slices.Contains(loadKnownImages(a.S.DataDir)[image].Before, runs) {
				return note("container runs an image that ocbox does not know: %s", name).at("its image: " + shortID(runs)).
					do("ocbox restart").why("warnings")
			}
			a.infraStale = append(a.infraStale, name)
			return nil
		}
		a.info("restarting %s: its image or settings changed", name)
	}
	_ = d.Quiet("rm", "-f", name)
	args := []string{"run", "-d", "--name", name, "--label", "ocbox-sandbox=1", "--label", infraConfigLabel + "=" + want,
		"--restart", "unless-stopped",
		"--network", network, "--security-opt", "no-new-privileges",
		"--memory", "512m", "--pids-limit", "256",
		// bounded logs (docker's default json-file grows forever)
		"--log-driver", "local", "--log-opt", "max-size=10m", "--log-opt", "max-file=3"}
	args = append(args, extra...)
	args = append(args, id)
	args = append(args, command...)
	if out, err := d.Output(true, args...); err != nil {
		return note("container did not start: %s", name).at(most(strings.Split(strings.TrimSpace(out), "\n"), 8)...).at(err.Error())
	}
	if slices.Contains(infraNames, name) {
		connectInfra(d, name) // sessions that kept running across ocbox down / ocbox up
	}
	return nil
}

// startFetchEgress starts the fetcher's way out: a container from the
// fetcher image that runs egress.py instead of the fetcher, without its
// env file (no search key) and in no session network. It is the only one
// in both NetEgress and NetFetch.
func (a *App) startFetchEgress(d *Docker) error {
	if err := a.startInfraOn(d, NetEgress, []string{"python", "-I", "/app/egress.py"}, FetchEgressName, a.S.ImageFetch(), "",
		"--cap-drop", "ALL", "--read-only"); err != nil {
		return err
	}
	nets, _ := d.Output(false, "inspect", "-f", "{{range $k, $v := .NetworkSettings.Networks}}{{println $k}}{{end}}", FetchEgressName)
	if slices.Contains(strings.Fields(nets), NetFetch) {
		return nil
	}
	if out, err := d.Output(true, "network", "connect", "--alias", FetchEgressName, NetFetch, FetchEgressName); err != nil {
		return wrapOut(err, out)
	}
	return nil
}

// Up starts the egress proxy, the LLM gateway and the research fetcher (if
// not running).
func (a *App) Up() error {
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	allowDir := filepath.Join(a.S.ConfigDir, "allowlist.d")
	if err := os.MkdirAll(allowDir, 0o755); err != nil {
		return err
	}
	sessDir := sessionDir(a.S.DataDir)
	if err := os.MkdirAll(sessDir, 0o755); err != nil {
		return err
	}
	// first, the networks already need the gateway image (networkPool)
	if err := a.checkImages(d, a.infraImages()...); err != nil {
		return err
	}
	if err := a.ensureNetworks(d); err != nil {
		return err
	}
	a.infraStale = nil
	defer func() {
		// Every time, not only after ocbox started a container again itself:
		// Docker does that too after a crash (restart policy), and the
		// container can come back with another address in the network of a
		// session. The list of the proxy would then keep the old one.
		a.refreshSessionInfra(d)
		if len(a.infraStale) > 0 {
			a.tell(note("old image or settings still running (%s)", counted(len(a.infraStale), "container")).
				at(strings.Join(a.infraStale, ", ") + " (sessions are running)").do("ocbox restart"))
		}
	}()
	if err := a.startInfra(d, ProxyName, a.S.ImageProxy(), "",
		"--cap-drop", "ALL", "--cap-add", "SETUID", "--cap-add", "SETGID", "--cap-add", "CHOWN",
		"--cap-add", "DAC_OVERRIDE", "--cap-add", "KILL",
		"-v", allowDir+":/etc/squid/allowlist.user.d:ro",
		"-v", sessDir+":/etc/squid/sessions:ro"); err != nil {
		return err
	}
	_, fetchEnv, err := a.splitEnvFiles()
	if err != nil {
		return err
	}
	// the LLM gateway: the only one that holds the key of the LLM server.
	// host.docker.internal: an LLM server on this computer (e.g. Ollama) is
	// reachable for the gateway under that name, also on Linux.
	// It reads the tokens of the sessions from a directory that only this
	// user opens, so it runs as this user.
	llmEnv := a.llmEnvFile()
	env, _ := os.ReadFile(llmEnv)
	llmSessions := llmSessionDir(a.S.DataDir)
	llmCounts := llmCountDir(a.S.DataDir)
	for _, dir := range []string{llmSessions, llmCounts} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	llmArgs := append([]string{"--cap-drop", "ALL", "--read-only", "--env-file", llmEnv,
		"--add-host", "host.docker.internal:host-gateway",
		"-v", llmSessions + ":" + LLMSessionsMount + ":ro",
		"-v", llmCounts + ":" + LLMCountsMount}, UserArgs()...)
	if err := a.startInfra(d, LLMName, a.S.ImageLLM(), string(env), llmArgs...); err != nil {
		return err
	}
	if a.S.Fetch {
		if err := a.startFetchEgress(d); err != nil {
			return err
		}
		// OCBOX_FETCH_EGRESS after the env file: a line there cannot point
		// the fetcher somewhere else. OCBOX_LLM_HOST: research_fetch refuses
		// the LLM server, the sandbox reaches it only through the gateway
		// (also set when empty, so the env file cannot name another one).
		// A new gateway image with another server changes these arguments,
		// and startInfraOn starts the fetcher again.
		args := []string{"--cap-drop", "ALL", "--read-only", "--tmpfs", "/tmp", "--env-file", fetchEnv,
			"-e", "OCBOX_FETCH_EGRESS=" + FetchEgressAddr,
			"-e", "OCBOX_LLM_HOST=" + upstreamHostName(a.llmUpstream(d))}
		if !a.S.FetchSearchResults {
			args = append(args, "-e", "APPROVE_SEARCH_RESULTS=0")
		}
		env, _ := os.ReadFile(fetchEnv)
		// no NetEgress: the fetcher's networks are all internal
		return a.startInfraOn(d, NetFetch, nil, FetchName, a.S.ImageFetch(), string(env), args...)
	}
	return nil
}

// Restart stops proxy, fetcher and LLM gateway and starts them again. Open
// sessions are connected again (connectInfra).
func (a *App) Restart() error {
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	// before anything stops: a no leaves everything as it runs
	if err := a.checkImages(d, a.infraImages()...); err != nil {
		return err
	}
	_ = d.Quiet(append([]string{"rm", "-f"}, allInfra...)...)
	if err := a.Up(); err != nil {
		return err
	}
	a.info("proxy, fetcher and LLM gateway restarted")
	return nil
}

// Down stops proxy, fetcher and LLM gateway.
func (a *App) Down() error {
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	// sessions that still run are not stopped, but they are cut off: say so,
	// OpenCode in them only shows connection errors
	sessions := runningSessions(d)
	_ = d.Quiet(append([]string{"rm", "-f"}, allInfra...)...)
	a.info("proxy, fetcher and LLM gateway stopped")
	if len(sessions) > 0 {
		a.tell(note("running sessions are without network and model now (%d)", len(sessions)).do("'ocbox up' connects them again"))
	}
	return nil
}

// runningSessions are the names of the session containers that run.
func runningSessions(d *Docker) []string {
	out, err := d.Output(false, "ps", "--filter", "label=ocbox-sandbox-session=1", "--format", "{{.Names}}")
	if err != nil {
		return nil
	}
	return strings.Fields(out)
}

// Allowlist ---------------------------------------------------------------------

func (a *App) reloadProxy() { a.reloadProxyOut(true) }

// reloadProxyQuiet reloads without the summary line (session start/end).
func (a *App) reloadProxyQuiet() { a.reloadProxyOut(false) }

func (a *App) reloadProxyOut(verbose bool) {
	out, err := a.reloadProxyErr()
	if err != nil {
		a.caution(messageOf(err).do("ocbox restart"))
	} else if verbose {
		for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
			if strings.HasPrefix(l, "allowlist:") {
				a.info("%s", l)
			}
		}
	}
}

// reloadProxyErr makes the proxy read the allowlists and session files
// again and returns what it printed. A proxy that is not running is no
// error: there is nothing to reload, and a session has no way out.
func (a *App) reloadProxyErr() (string, error) {
	d, err := a.dockerCLI()
	if err != nil || !d.Running(ProxyName) {
		return "", nil
	}
	out, err := d.Output(true, "exec", ProxyName, "reload-allowlist")
	if err != nil {
		return "", note("proxy did not load the allowlists").at(most(strings.Split(strings.TrimSpace(out), "\n"), 8)...).at(err.Error())
	}
	return out, nil
}

// Logs follows the log of an infra container. The lines hold what the
// sandbox sent (URLs, also refused ones), so they are not passed to the
// terminal as they are: control and invisible characters are shown as
// escapes (visible).
func (a *App) Logs(name, since string) error {
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	return runFiltered(d.Path, []string{"logs", "-f", "--since", since, name}, a.Stdout, a.Stderr)
}
