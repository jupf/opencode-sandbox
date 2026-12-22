package oc

import (
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
)

func TestLLMFailure(t *testing.T) {
	logs := "2026/12/22 12:00:01 upstream llm.example:4000: dial tcp 10.1.1.1:4000: i/o timeout\n" +
		"2026/12/22 12:00:02 upstream other.example: dial tcp 10.1.1.2:443: connect: connection refused\n" +
		"2026/12/22 12:00:03 upstream llm.example:4000: dial tcp 172.18.5.20:4000: connect: no route to host\n" +
		"2026/12/22 12:00:04 GET /v1/models 502\n"
	if got := llmFailure(logs, "http://llm.example:4000/v1"); got != "dial tcp 172.18.5.20:4000: connect: no route to host" {
		t.Errorf("%q", got)
	}
	if got := llmFailure(logs, "http://llm.example/v1"); got != "" {
		t.Errorf("another server: %q", got)
	}
	if llmFailure(logs, "") != "" {
		t.Error("no server")
	}
	if !strings.Contains(doctorScript, "$up "+llmNotReached) {
		t.Error("the script of doctor does not print what llmCause waits for")
	}
}

func TestLLMCause(t *testing.T) {
	const noRoute = "dial tcp 172.18.5.20:4000: connect: no route to host"
	const nets = "bridge|172.17.0.0/16||\nocbox-egress|10.213.0.0/28|10.213.0.1|1\n"
	for name, c := range map[string]struct {
		host, failure, nets, pool string
		want                      []string // one per line behind the error
	}{
		"own network": {"llm.example", noRoute, nets + "ocbox-app-1-net|172.18.0.0/16|172.18.0.1|1\n", "",
			[]string{"172.18.5.20 lies in the docker network ocbox-app-1-net (172.18.0.0/16)", "do: set OCBOX_NETWORK_POOL"}},
		"own network in the pool": {"llm.example", noRoute, "ocbox-egress|172.18.5.16/28|172.18.5.17|1\n", "172.18.0.0/16",
			[]string{"ocbox-egress (172.18.5.16/28)", "do: set OCBOX_NETWORK_POOL"}},
		"own network from before the pool": {"llm.example", noRoute, "ocbox-egress|172.18.0.0/16|172.18.0.1|1\n", "10.213.0.0/16",
			[]string{"ocbox-egress (172.18.0.0/16)", "do: end the running sessions"}},
		"network of another project": {"llm.example", noRoute, nets + "shop_default|172.18.0.0/16|172.18.0.1|\n", "",
			[]string{"shop_default (172.18.0.0/16)", `"default-address-pools"`}},
		"bridge": {"llm.example", "dial tcp 172.17.5.20:4000: i/o timeout", nets, "",
			[]string{"network bridge (172.17.0.0/16)", `"bip"`}},
		"two networks": {"llm.example", noRoute, "a|172.18.0.0/16|172.18.0.1|\nb|172.18.5.0/24|172.18.5.1|1\n", "",
			[]string{"network a ", "do:", "network b ", "do:"}},
		"none":    {"llm.example", noRoute, nets, "", []string{"no docker network covers 172.18.5.20"}},
		"refused": {"llm.example", "dial tcp 10.1.1.1:4000: connect: connection refused", nets, "", nil},
		"no name": {"llm.example", "dial tcp: lookup llm.example on 127.0.0.11:53: no such host", nets, "", nil},
		"certificate": {"llm.example", "tls: failed to verify certificate: x509: certificate signed by unknown authority",
			nets, "", nil},
		// the computer itself is no server covered by a network
		"host name":       {"host.docker.internal", "dial tcp 172.17.0.1:4000: connect: connection refused", nets, "", []string{"that address is this computer"}},
		"gateway address": {"10.213.0.1", "dial tcp 10.213.0.1:4000: connect: connection refused", nets, "", []string{"that address is this computer"}},
	} {
		f := newFakeDocker(t).
			on("image inspect", 0, "OCBOX_LLM_UPSTREAM=http://"+c.host+":4000/v1\n").
			on("logs --tail 500 "+LLMName, 0, "2026/12/22 12:00:03 upstream "+c.host+":4000: "+c.failure+"\n").
			on("network ls -q", 0, "n1\n").
			on("network inspect -f "+dockerNetsFormat, 0, c.nets)
		a, _ := f.app()
		var pool netip.Prefix
		if c.pool != "" {
			pool = netip.MustParsePrefix(c.pool)
		}
		got := a.llmCause(f.d, pool)
		if len(got) != len(c.want)+1 || got[0] != c.failure {
			t.Errorf("%s: %q", name, got)
			continue
		}
		for i, w := range c.want {
			if !strings.Contains(got[i+1], w) {
				t.Errorf("%s: %q lacks %q", name, got[i+1], w)
			}
		}
	}
}

func TestDoctorNamesLLMCause(t *testing.T) {
	run := func(check string) string {
		f := newFakeDocker(t).
			on("run --rm --name ocbox-doctor-", 0, "LLM server:   http://llm.example:4000/v1 "+check+"\n").
			on("image inspect", 0, "OCBOX_LLM_UPSTREAM=http://llm.example:4000/v1\n").
			on("logs --tail 500 "+LLMName, 0, "2026/12/22 12:00:03 upstream llm.example:4000: dial tcp 172.18.5.20:4000: connect: no route to host\n").
			on("network ls -q", 0, "n1\n").
			on("network inspect -f "+dockerNetsFormat, 0, "ocbox-egress|172.18.0.0/16|172.18.0.1|1\n")
		doctorTLSGood(f)
		a, out := f.app()
		a.S.Fetch = false
		writeFile(t, filepath.Join(a.S.ConfigDir, "env"), "OCBOX_LLM_API_KEY=sk-1\n")
		t.Chdir(t.TempDir())
		if err := a.Doctor(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return out.String()
	}
	out := run(llmNotReached + " (!)")
	if !strings.Contains(out, "LLM server, cause:                      dial tcp 172.18.5.20:4000: connect: no route to host\n") ||
		!strings.Contains(out, "\n                                        172.18.5.20 lies in the docker network ocbox-egress") {
		t.Errorf("no cause:\n%s", out)
	}
	if out := run("ok (HTTP 200, key accepted)"); strings.Contains(out, "cause:") {
		t.Errorf("a cause although the server answers:\n%s", out)
	}
}
