package oc

import "testing"

// One `docker info` for both: whether docker runs Linux containers, and
// whether it is Docker Desktop.
func TestAskEngine(t *testing.T) {
	for out, desktop := range map[string]bool{
		"linux|Docker Desktop\n":     true,
		"linux|Ubuntu 24.04.4 LTS\n": false,
		"|\n":                        false,
	} {
		f := newFakeDocker(t).on("info", 0, out)
		if err := f.d.askEngine(); err != nil || f.d.Desktop != desktop {
			t.Errorf("%q: %v, Desktop %v", out, err, f.d.Desktop)
		}
	}
	f := newFakeDocker(t).on("info", 0, "windows|Docker Desktop\n")
	if err := f.d.askEngine(); err == nil || err.Error() != "docker runs windows containers\n  do: switch Docker Desktop to Linux containers" {
		t.Errorf("Windows containers: %v", err)
	}
	f = newFakeDocker(t).on("info", 1, "")
	if err := f.d.askEngine(); err != dockerDown {
		t.Errorf("no daemon: %v", err)
	}
}
