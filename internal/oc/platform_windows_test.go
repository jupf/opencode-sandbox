//go:build windows

package oc

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What the user account gives comes from the system, not from the
// environment. On a computer where nothing moved the folders both agree:
// a start there names none of the three variables.
func TestAccountEnvAsksTheSystem(t *testing.T) {
	lookup := accountEnv(env(map[string]string{"USERPROFILE": `X:\elsewhere`, "APPDATA": `X:\elsewhere\a`, "LOCALAPPDATA": `X:\elsewhere\l`,
		"OCBOX_CONFIG_DIR": `X:\elsewhere\c`}))
	for _, key := range []string{"USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		got, _ := lookup(key)
		if want := os.Getenv(key); got == "" || !samePath(filepath.Clean(got), filepath.Clean(want)) {
			t.Errorf("%s of the account = %q, the environment of this test run has %q", key, got, want)
		}
	}
	if v, ok := lookup("OCBOX_CONFIG_DIR"); ok {
		t.Errorf("OCBOX_CONFIG_DIR=%q is no part of the account", v)
	}
}

// The standard folders of ocbox follow APPDATA and LOCALAPPDATA, and the
// system works them out from USERPROFILE. A file of the project can set
// them for the terminals of an editor, like OCBOX_CONFIG_DIR: a start names
// the one that puts a folder somewhere else than the user account has it.
func TestLoadSettingsNamesAMovedStandardFolder(t *testing.T) {
	real := map[string]string{}
	for _, key := range []string{"USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		v, _ := accountEnv(env(nil))(key)
		if v == "" {
			t.Skipf("the system does not say where %s is", key)
		}
		real[key] = v
	}
	config, data := filepath.Join(real["APPDATA"], "opencode-sandbox"), filepath.Join(real["LOCALAPPDATA"], "opencode-sandbox")
	elsewhere := t.TempDir()
	with := func(pairs ...string) map[string]string {
		vars := maps.Clone(real)
		for i := 0; i < len(pairs); i += 2 {
			vars[pairs[i]] = pairs[i+1]
		}
		return vars
	}
	for _, c := range []struct {
		vars         map[string]string
		config, data string
		named        string
	}{
		{with(), config, data, ""},
		{with("APPDATA", elsewhere), filepath.Join(elsewhere, "opencode-sandbox"), data, "APPDATA=" + elsewhere},
		{with("LOCALAPPDATA", elsewhere), config, filepath.Join(elsewhere, "opencode-sandbox"), "LOCALAPPDATA=" + elsewhere},
		{with("USERPROFILE", elsewhere), config, data, "USERPROFILE=" + elsewhere},
		// OCBOX_CONFIG_DIR wins over APPDATA, here back to the place of the account
		{with("APPDATA", elsewhere, "OCBOX_CONFIG_DIR", config), config, data, ""},
		// without the variables: the folders of the account, not folders
		// that count from the start folder
		{with("APPDATA", "", "LOCALAPPDATA", ""), config, data, ""},
		{with("USERPROFILE", ""), config, data, "USERPROFILE="},
	} {
		s, _, err := LoadSettings(env(c.vars))
		if err != nil {
			t.Fatalf("%v: %v", c.vars, err)
		}
		if !samePath(s.ConfigDir, c.config) || !samePath(s.DataDir, c.data) {
			t.Errorf("%v: folders %q and %q, want %q and %q", c.vars, s.ConfigDir, s.DataDir, c.config, c.data)
		}
		if got := strings.Join(s.FromEnv, ", "); got != c.named {
			t.Errorf("%v: named %q, want %q", c.vars, got, c.named)
		}
	}
}

func TestWindowsDefaultDirs(t *testing.T) {
	lookup := env(map[string]string{"APPDATA": `C:\Users\me\AppData\Roaming`, "LOCALAPPDATA": `C:\Users\me\AppData\Local`})
	if got, want := defaultConfigDir(lookup), filepath.Join(`C:\Users\me\AppData\Roaming`, "opencode-sandbox"); got != want {
		t.Errorf("config dir = %q, want %q", got, want)
	}
	if got, want := defaultDataDir(lookup), filepath.Join(`C:\Users\me\AppData\Local`, "opencode-sandbox"); got != want {
		t.Errorf("data dir = %q, want %q", got, want)
	}
}

func TestWindowsContainerPathWired(t *testing.T) {
	if got := ContainerPath(`C:\Users\me\proj`); got != "/c/Users/me/proj" {
		t.Errorf("ContainerPath = %q", got)
	}
}
